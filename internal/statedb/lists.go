package statedb

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/enumtext"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// CoverageCount is one wanted pair over a title's files that no tag leaves out:
// Exact, Substitute and Missing make up Items, Unknown are those of Missing
// nobody has looked at yet, and Locked counts locks whatever is there.
type CoverageCount struct {
	Target     language.Tag
	Items      int
	Exact      int
	Substitute int
	Missing    int
	Unknown    int
	Locked     int
	Variant    language.Variant
}

// RootRow is one title of the list, whatever number of sources lists it. Its
// facts are those of the first of them.
type RootRow struct {
	Source media.SourceID
	// Own are the languages a person wants for this title alone, nil while the rules
	// decide.
	Own        []language.Wanted
	Labels     []string // of its tags, in every source
	Counts     []CoverageCount
	Root       mediasource.Root
	Key        media.RootKey
	Original   language.Tag // the language it was made in, zero when no source says
	HasHistory bool
	Excluded   bool // by a tag of its source
}

// CoverageRow is how a video has one wanted pair, whether a person has locked it,
// and why the last search took nothing while the pair is Missing.
type CoverageRow struct {
	LastRefusal string
	Target      language.Tag
	Variant     language.Variant
	Coverage    Coverage
	Locked      bool
}

// ItemRow is one episode or film in one file, or in none (Inst 0). One in several
// files stands there once for each.
type ItemRow struct {
	Coverage   []CoverageRow
	Item       mediasource.Item
	Key        media.Key
	Inst       InstanceID
	HasHistory bool
}

// UnidentifiedRow is an entry nobody can place, with its title. Others are the
// titles that contradict it: of the same source for ReasonConflict, and of other
// sources for ReasonSourcesDisagree.
type UnidentifiedRow struct {
	Source media.SourceID
	Root   mediasource.Root
	Others []Claimant
	Item   mediasource.Item
}

// Claimant is a title that has a number or a file another has too.
type Claimant struct {
	Source media.SourceID
	Native mediasource.NativeID
	Title  string
}

// Instance is one video file; Source is the first source that lists it. It has no
// Items while the sources leave it in doubt which it is.
type Instance struct {
	Source      media.SourceID
	VideoPath   string
	ReleaseName string
	Items       []media.Key
	ID          InstanceID
}

// RootTarget is one source's title with the paths of its videos.
type RootTarget struct {
	Root       mediasource.NativeRef
	Source     media.SourceID
	VideoPaths []string
}

const rootColumns = "t.source, t.kind, t.native, t.title, t.year, t.scheme, t.reason, t.tvdb, t.tmdb, t.imdb, t.spoken, t.excluded, t.facts"

// rootScan are the places of rootColumns, and root what they say.
type rootScan struct {
	source, native, title, spoken, facts string
	kind, year, scheme, reason           int
	tvdb, tmdb, imdb                     int64
	excluded                             bool
}

func (r *rootScan) to() []any {
	return []any{&r.source, &r.kind, &r.native, &r.title, &r.year, &r.scheme, &r.reason, &r.tvdb, &r.tmdb, &r.imdb, &r.spoken, &r.excluded, &r.facts}
}

func (r *rootScan) root() (mediasource.Root, error) {
	var f titleFacts
	if err := json.Unmarshal([]byte(r.facts), &f); err != nil {
		return mediasource.Root{}, corrupt("a title's facts", err)
	}
	root := mediasource.Root{
		Native: mediasource.NativeRef{ID: mediasource.NativeID(r.native), Kind: media.Kind(r.kind)}, Title: r.title, Year: r.year, //nolint:gosec // G115: written from a Kind
		Scheme: media.Scheme(r.scheme), Unidentified: mediasource.Reason(r.reason), External: ids(r.tvdb, r.tmdb, r.imdb), //nolint:gosec // G115: written from their types
		Language: tagOf(f.Language), Link: f.Link, AltTitles: f.Titles, Order: f.Order,
	}
	return root, nil
}

func ids(tvdb, tmdb, imdb int64) media.ExternalIDs {
	return media.ExternalIDs{TVDB: uint64(tvdb), TMDB: uint64(tmdb), IMDb: uint64(imdb)} //nolint:gosec // G115: stored by whole
}

// itemColumns are an entry as an item. It waits while any entry of its video does,
// which is when a save of a subtitle for that video is refused.
const itemColumns = `e.native, e.file, e.season, e.episode, e.own_season, e.own_episode, e.absolute, e.own_id, e.reason, e.name, e.aired, e.original, e.spoken, e.excluded,
	exists(select 1 from entries w where w.video = e.video and w.waits = 1),
	e.facts, coalesce(v.id, 0), coalesce(v.path, '')`

type itemScan struct {
	native, file, name, aired     string
	original, spoken, facts, path string
	season, episode               int
	ownSeason, ownEpisode         int
	absolute, reason              int
	ownID                         int64
	video                         InstanceID
	excluded, waits               bool
}

func (i *itemScan) to() []any {
	return []any{
		&i.native, &i.file, &i.season, &i.episode, &i.ownSeason, &i.ownEpisode, &i.absolute, &i.ownID, &i.reason, &i.name, &i.aired, &i.original, &i.spoken, &i.excluded, &i.waits,
		&i.facts, &i.video, &i.path,
	}
}

func (i *itemScan) item(root *mediasource.Root) (mediasource.Item, error) {
	var f entryFacts
	if err := json.Unmarshal([]byte(i.facts), &f); err != nil {
		return mediasource.Item{}, corrupt("an entry's facts", err)
	}
	it := mediasource.Item{
		Native: mediasource.NativeID(i.native), Variant: mediasource.NativeID(i.file), Title: i.name, AirDate: i.aired, VideoPath: i.path, ReleaseName: f.Release,
		OriginalLang: tagOf(i.original), AudioLangs: tagsOf(i.spoken), Tags: f.Tags, External: f.External, SchemeEpisodeID: uint64(i.ownID), //nolint:gosec // G115: stored by whole
		Absolute: i.absolute, Unidentified: mediasource.Reason(i.reason), Excluded: i.excluded, Waits: i.waits, //nolint:gosec // G115: written from a Reason
	}
	if root.Native.Kind == media.Episode {
		it.Unplaced = i.ownSeason == noPlace
		if !it.Unplaced {
			it.SeriesNumbering = media.Numbering{Scheme: root.Scheme, Season: i.ownSeason, Episode: i.ownEpisode}
		}
		if i.season != noPlace && root.Scheme != media.None {
			it.Numbering = media.Numbering{Scheme: root.Scheme, Season: i.season, Episode: i.episode}
		}
	}
	return it, nil
}

// Standing is how a title stands with what the rules want for its videos.
type Standing uint8

// The standings: some video lacks a subtitle, some has only a close one, a
// person has locked some. A title can have several.
const (
	StandsMissing Standing = iota + 1
	StandsSubstitute
	StandsLocked
)

var standingNames = []string{StandsMissing: wordMissing, StandsSubstitute: "substitute", StandsLocked: "locked"}

// MarshalText is missing, substitute or locked.
func (s Standing) MarshalText() ([]byte, error) {
	return enumtext.Marshal(standingNames, "standing", s)
}

// UnmarshalText reads MarshalText's words and refuses every other text.
func (s *Standing) UnmarshalText(b []byte) error {
	return enumtext.Unmarshal(standingNames, "standing", b, s)
}

// Values lists the words MarshalText writes.
func (Standing) Values() []string { return enumtext.Values(standingNames) }

// RootOrder is what titles are sorted by, 0 for the title.
type RootOrder uint8

// The other orders: by how many subtitles a title lacks, and by the day a series was
// first shown or a film came out, by its year where nobody knows the day.
const (
	ByMissing RootOrder = iota + 1
	ByFirstShown
)

// RootFilter chooses titles; its zero value chooses all.
type RootFilter struct {
	Find     []string // each is a part of one of its names, as textfold writes them
	Target   language.Tag
	Kind     media.Kind
	Standing Standing // for Target when that is set, else for any
	By       RootOrder
	Down     bool // from the other end
}

// RootCounts are the titles a filter would leave with another Kind or Standing in
// place of its own, and the subtitles that lack in those it leaves.
type RootCounts struct{ Series, Movies, Missing, Substitute, Locked, Subtitles int64 }

const (
	oneRoot  = "titles t where t.name is not null and t.id = (select o.id from titles o where o.name = t.name order by o.source, o.id limit 1)"
	standing = " and exists (select 1 from missing m where m.name = t.name and m.rules = ? and m."
)

// list is the query f makes of the titles under the rules of generation.
func (f *RootFilter) list(generation int64) *list {
	l := &list{from: oneRoot, order: []string{"t.sorted", "t.name"}}
	for _, piece := range f.Find {
		l.from += " and instr(t.search, ?) > 0"
		l.args = append(l.args, piece)
	}
	if f.Kind != 0 {
		l.from += " and t.kind = ?"
		l.args = append(l.args, int(f.Kind))
	}
	if n := map[Standing]string{StandsMissing: "lacking", StandsSubstitute: "close", StandsLocked: "locked"}[f.Standing]; n != "" {
		l.from += standing + n + " > 0"
		l.args = append(l.args, generation)
		if f.Target != (language.Tag{}) {
			l.from += " and m.target = ?"
			l.args = append(l.args, f.Target.String())
		}
		l.from += ")"
	}
	return l
}

// Roots answers up to limit of the titles f chooses.
func (s *Store) Roots(ctx context.Context, f RootFilter, from From, limit int) (Page[RootRow], error) {
	generation := s.generation()
	l := f.list(generation)
	l.desc = f.Down
	switch f.By {
	case ByMissing:
		sign := ""
		if f.Down {
			sign, l.desc = "-", false // titles that lack as many stand by title
		}
		l.order = append([]string{fmt.Sprintf(sign+"coalesce((select sum(m.lacking) from missing m where m.name = t.name and m.rules = %d), 0)", generation)}, l.order...)
	case ByFirstShown:
		l.order = append([]string{"t.shown"}, l.order...)
	}
	return pageOf(ctx, s, l, from, limit, func(ctx context.Context, tx *sqlitestore.Tx, places []string) ([]RootRow, error) {
		out := make([]RootRow, 0, len(places))
		for _, place := range places {
			at, err := cells[[]any](place)
			if err != nil {
				return nil, err
			}
			name, _ := at[len(at)-1].(string)
			row, _, err := s.rootRow(ctx, tx, name)
			if err != nil {
				return nil, err
			}
			out = append(out, row)
		}
		return out, nil
	})
}

// CountRoots counts the titles f would choose for each kind and each standing.
func (s *Store) CountRoots(ctx context.Context, f RootFilter) (c RootCounts, err error) {
	generation := s.generation()
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error {
		for _, one := range []struct {
			to       *int64
			kind     media.Kind
			standing Standing
		}{
			{&c.Series, media.Episode, f.Standing},
			{&c.Movies, media.Movie, f.Standing},
			{&c.Missing, f.Kind, StandsMissing},
			{&c.Substitute, f.Kind, StandsSubstitute},
			{&c.Locked, f.Kind, StandsLocked},
		} {
			with := f
			with.Kind, with.Standing = one.kind, one.standing
			n, e := with.list(generation).count(ctx, tx, "", "")
			if e != nil {
				return e
			}
			*one.to = int64(n)
		}
		l := f.list(generation)
		lacking, args := "select coalesce(sum(m.lacking), 0) from missing m where m.rules = ?", []any{generation}
		if f.Target != (language.Tag{}) {
			lacking += " and m.target = ?"
			args = append(args, f.Target.String())
		}
		n, _, e := sqlitestore.One(ctx, tx, scanInt, lacking+" and m.name in (select t.name from "+l.from+")", append(args, l.args...)...)
		c.Subtitles = n
		return e
	})
	return c, err
}

// generation is that of the rules in force, 0 for none.
func (s *Store) generation() int64 {
	if r := s.rules.Load(); r != nil {
		return r.generation
	}
	return 0
}

// Root answers root as Roots lists it; false when no source does.
func (s *Store) Root(ctx context.Context, root media.RootKey) (row RootRow, found bool, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (rerr error) {
		row, found, rerr = s.rootRow(ctx, tx, root.String())
		return rerr
	})
	return row, found, err
}

func (s *Store) rootRow(ctx context.Context, tx *sqlitestore.Tx, name string) (row RootRow, found bool, err error) {
	var r rootScan
	_, found, err = sqlitestore.One(ctx, tx, func(rs *sql.Rows) (struct{}, error) { return struct{}{}, rs.Scan(r.to()...) },
		"select "+rootColumns+" from titles t where t.name = ? order by t.source, t.id limit 1", name)
	if err != nil || !found {
		return row, false, err
	}
	row.Source, row.Original, row.Excluded = media.SourceID(r.source), tagOf(r.spoken), r.excluded
	if row.Key, err = media.ParseRootKey(name); err != nil {
		return row, false, err
	}
	if row.Root, err = r.root(); err != nil {
		return row, false, err
	}
	if row.HasHistory, err = exists(ctx, tx, "select 1 from history_episodes e join history h on h.id = e.try where e.name = ? and h.state <> ?", name, stateLockEnded); err != nil {
		return row, false, err
	}
	said, err := askedOf(ctx, tx, name)
	if err != nil {
		return row, false, err
	}
	row.Own, row.Labels = said.own, said.labels
	row.Counts, err = s.counts(ctx, tx, name, row.Own)
	return row, err == nil, err
}

// counts are name's gaps in the order the pairs stand in own, then in the rules.
func (s *Store) counts(ctx context.Context, tx *sqlitestore.Tx, name string, own []language.Wanted) ([]CoverageCount, error) {
	r := s.rules.Load()
	if r == nil {
		return nil, nil
	}
	out, err := sqlitestore.All(ctx, tx, func(rs *sql.Rows) (CoverageCount, error) {
		var c CoverageCount
		var target string
		err := rs.Scan(&target, &c.Variant, &c.Items, &c.Exact, &c.Substitute, &c.Missing, &c.Unknown, &c.Locked)
		c.Target = tagOf(target)
		return c, err
	}, "select target, variant, counted, exact, close, lacking, unknown, locked from missing where name = ? and rules = ? order by target, variant", name, r.generation)
	rank := map[pair]int{}
	for _, t := range append(language.TargetsOf(own), r.policy.Targets()...) {
		for _, v := range t.Variants {
			if p := (pair{t.Tag, v}); rank[p] == 0 {
				rank[p] = len(rank) + 1
			}
		}
	}
	slices.SortStableFunc(out, func(a, b CoverageCount) int { return rank[pair{a.Target, a.Variant}] - rank[pair{b.Target, b.Variant}] })
	return out, err
}

// Items answers up to limit of root's episodes in order.
func (s *Store) Items(ctx context.Context, root media.RootKey, from From, limit int) (Page[ItemRow], error) {
	return s.SeasonItems(ctx, root, nil, from, limit)
}

// SeasonItems is Items for season alone when that is not nil.
func (s *Store) SeasonItems(ctx context.Context, root media.RootKey, season *int, from From, limit int) (Page[ItemRow], error) {
	l := list{from: itemsFrom, args: []any{root.String()}, order: []string{"e.season", "e.episode", "coalesce(e.video, 0)"}}
	if season != nil {
		l.from += " and " + inSeason
		l.args = append(l.args, seasonArgs(*season)...)
	}
	return pageOf(ctx, s, &l, from, limit, func(ctx context.Context, tx *sqlitestore.Tx, places []string) ([]ItemRow, error) {
		first, err := cells[[3]int64](places[0])
		if err != nil {
			return nil, err
		}
		last, err := cells[[3]int64](places[len(places)-1])
		if err != nil {
			return nil, err
		}
		where, args := "and (e.season, e.episode, coalesce(e.video, 0)) between (?, ?, ?) and (?, ?, ?)", []any{first[0], first[1], first[2], last[0], last[1], last[2]}
		if season != nil {
			where, args = where+" and "+inSeason, append(args, seasonArgs(*season)...)
		}
		return s.itemRows(ctx, tx, root.String(), where, len(places), args...)
	})
}

// inSeason holds an entry kept by its own id to the season its source shows.
const inSeason = "(e.season = ? or e.season >= ? and e.own_season = ?)"

func seasonArgs(season int) []any { return []any{season, media.ForeignSeason, season} }

// Lacking are the videos of root, of season alone when that is not nil, in which a
// subtitle is missing that no person has locked.
func (s *Store) Lacking(ctx context.Context, root media.RootKey, season *int) (out []InstanceID, err error) {
	where, args := "", []any(nil)
	if season != nil {
		where, args = "and "+inSeason, seasonArgs(*season)
	}
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error {
		rows, e := s.itemRows(ctx, tx, root.String(), where, -1, args...)
		out = nil
		for i := range rows {
			r := &rows[i]
			lacks := func(c CoverageRow) bool { return c.Coverage == Missing && !c.Locked }
			if r.Inst != 0 && !r.Item.Excluded && slices.ContainsFunc(r.Coverage, lacks) && !slices.Contains(out, r.Inst) {
				out = append(out, r.Inst)
			}
		}
		return e
	})
	return out, err
}

// Copies answers k as Items lists it, once for each of its files; none when no
// source has it.
func (s *Store) Copies(ctx context.Context, k media.Key) (rows []ItemRow, err error) {
	p := placeOf(k)
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (rerr error) {
		rows, rerr = s.itemRows(ctx, tx, p.name, "and e.season = ? and e.episode = ?", maxListLimit, p.season, p.episode)
		return rerr
	})
	return rows, err
}

// itemsFrom are the entries of the title ? names, one for each file, and those with
// no file where no other entry has one.
const itemsFrom = `titles t join entries e on e.title = t.id left join videos v on v.id = e.video
	where t.name = ? and (e.season >= 0 or t.kind = 2) and e.id = (select o.id from titles ot join entries o on o.title = ot.id
		where ot.name = t.name and o.season = e.season and o.episode = e.episode and o.video is e.video order by ot.source, ot.id, o.id limit 1)
	and (e.video is not null or not exists (select 1 from titles ot join entries o on o.title = ot.id
		where ot.name = t.name and o.season = e.season and o.episode = e.episode and o.video is not null))`

// itemRows are name's entries that where holds for, one for each file, and those
// with no file where no other entry has one.
func (s *Store) itemRows(ctx context.Context, tx *sqlitestore.Tx, name, where string, limit int, args ...any) ([]ItemRow, error) {
	type listed struct {
		itemScan
		root rootScan
	}
	all, err := sqlitestore.All(ctx, tx, func(rs *sql.Rows) (listed, error) {
		var l listed
		err := rs.Scan(append(l.root.to(), l.to()...)...)
		return l, err
	}, "select "+rootColumns+", "+itemColumns+" from "+itemsFrom+" "+where+`
		order by e.season, e.episode, coalesce(e.video, 0) limit ?`, append(append([]any{name}, args...), limit)...)
	if err != nil || len(all) == 0 {
		return nil, err
	}
	cover, err := s.covering(ctx, tx, name)
	if err != nil {
		return nil, err
	}
	out := make([]ItemRow, 0, len(all))
	for i := range all {
		l := &all[i]
		root, err := l.root.root()
		if err != nil {
			return nil, err
		}
		it, err := l.item(&root)
		if err != nil {
			return nil, err
		}
		at := place{name, l.season, l.episode}
		k, ok := keyOf(at)
		if !ok {
			return nil, errtext.New("an entry stands at no place a key names")
		}
		row := ItemRow{Item: it, Key: k, Inst: l.video}
		if row.Coverage, err = cover.of(ctx, tx, at, l.video, it.OriginalLang, it.AudioLangs); err != nil {
			return nil, err
		}
		if row.HasHistory, err = exists(ctx, tx, "select 1 from history_episodes e join history h on h.id = e.try where e.name = ? and e.season = ? and e.episode = ? and h.state <> ?",
			at.name, at.season, at.episode, stateLockEnded); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, nil
}

// cover judges single files of one title.
type cover struct {
	rules *rules
	asked asked
	have  map[InstanceID][]held
	locks map[lock]bool
}

func (s *Store) covering(ctx context.Context, tx *sqlitestore.Tx, name string) (*cover, error) {
	c := &cover{rules: s.rules.Load()}
	if c.rules == nil {
		return c, nil
	}
	fs, err := seats(ctx, tx, name)
	if err != nil {
		return nil, err
	}
	if c.have, err = holding(ctx, tx, name, fs, c.rules.codecs); err != nil {
		return nil, err
	}
	if c.locks, err = locksOf(ctx, tx, name); err != nil {
		return nil, err
	}
	c.asked, err = askedOf(ctx, tx, name)
	return c, err
}

func (c *cover) of(ctx context.Context, tx *sqlitestore.Tx, at place, inst InstanceID, original language.Tag, spoken []language.Tag) ([]CoverageRow, error) {
	if c.rules == nil {
		return nil, nil
	}
	var out []CoverageRow
	for _, w := range c.rules.wishes(c.asked, original, spoken) {
		row := CoverageRow{Target: w.tag, Variant: w.variant, Locked: c.locks[lock{at, w.pair()}]}
		row.Coverage, _ = w.judge(c.rules.policy, c.have[inst])
		if row.Coverage == Missing {
			var err error
			if row.LastRefusal, _, err = sqlitestore.One(ctx, tx, scanText, "select refusal from refusals where video = ? and target = ? and variant = ?", inst, w.tag.String(), int(w.variant)); err != nil {
				return nil, err
			}
		}
		out = append(out, row)
	}
	return out, nil
}

// Coverage answers the pairs wanted for k in the file inst, in the order the rules
// list them.
func (s *Store) Coverage(ctx context.Context, inst InstanceID, k media.Key) (out []CoverageRow, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error {
		row, _, e := s.copyOf(ctx, tx, inst, k)
		out = row.Coverage
		return e
	})
	return out, err
}

// Item answers what the first source that lists inst as k says of it, and that
// source's title.
func (s *Store) Item(ctx context.Context, inst InstanceID, k media.Key) (it mediasource.Item, root mediasource.Root, found bool, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error {
		row, ok, e := s.copyOf(ctx, tx, inst, k)
		if e != nil || !ok {
			return e
		}
		it, found = row.Item, true
		var r rootScan
		if _, _, e = sqlitestore.One(ctx, tx, func(rs *sql.Rows) (struct{}, error) { return struct{}{}, rs.Scan(r.to()...) },
			"select "+rootColumns+" from titles t join entries e on e.title = t.id where t.name = ? and e.video = ? order by t.source, t.id limit 1", k.Root().String(), inst); e != nil {
			return e
		}
		root, e = r.root()
		return e
	})
	return it, root, found && err == nil, err
}

// copyOf is k in the file inst.
func (s *Store) copyOf(ctx context.Context, tx *sqlitestore.Tx, inst InstanceID, k media.Key) (row ItemRow, found bool, err error) {
	p := placeOf(k)
	rows, err := s.itemRows(ctx, tx, p.name, "and e.season = ? and e.episode = ? and e.video = ?", 1, p.season, p.episode, inst)
	if len(rows) == 0 {
		return row, false, err
	}
	return rows[0], true, err
}

// Unidentified answers up to limit entries nobody can place: their title has no
// number, or one another title of the source has too, or the entry has none, or
// another file of the title stands at its place, or another source calls its file
// something else.
func (s *Store) Unidentified(ctx context.Context, from From, limit int) (Page[UnidentifiedRow], error) {
	l := list{from: unplacedFrom, order: []string{"e.id"}}
	return pageOf(ctx, s, &l, from, limit, func(ctx context.Context, tx *sqlitestore.Tx, places []string) ([]UnidentifiedRow, error) {
		return eachPlace(places, func(id [1]int64) (UnidentifiedRow, error) {
			f, _, err := sqlitestore.One(ctx, tx, func(rs *sql.Rows) (unplaced, error) {
				var f unplaced
				err := rs.Scan(append(append([]any{&f.name, &f.clash, &f.twice, &f.disagree}, f.root.to()...), f.to()...)...)
				return f, err
			}, "select coalesce(t.name, ''), "+clashing+", "+doubled+", "+disagreeing+", "+rootColumns+", "+itemColumns+" from "+unplacedFrom+" and e.id = ?", id[0])
			if err != nil {
				return UnidentifiedRow{}, err
			}
			return f.row(ctx, tx)
		})
	})
}

type unplaced struct {
	itemScan
	root                   rootScan
	name                   string
	clash, twice, disagree bool
}

func (f *unplaced) row(ctx context.Context, tx *sqlitestore.Tx) (UnidentifiedRow, error) {
	root, err := f.root.root()
	if err != nil {
		return UnidentifiedRow{}, err
	}
	it, err := f.item(&root)
	if err != nil {
		return UnidentifiedRow{}, err
	}
	row := UnidentifiedRow{Source: media.SourceID(f.root.source), Root: root, Item: it}
	switch {
	case f.clash:
		row.Item.Unidentified = mediasource.ReasonConflict
		row.Others, err = others(ctx, tx, "t.name = ? and t.source = ? and t.native <> ?", f.name, f.root.source, f.root.native)
	case f.twice:
		row.Item.Unidentified = mediasource.ReasonDuplicate
	case f.disagree:
		row.Item.Unidentified = mediasource.ReasonSourcesDisagree
		row.Others, err = others(ctx, tx, "t.name is not null and t.source <> ? and exists (select 1 from entries e join videos v on v.id = e.video where e.title = t.id and v.path = ?)", f.root.source, it.VideoPath)
	}
	return row, err
}

const (
	// clashing: another title of the source has the number of t.
	clashing = "exists (select 1 from titles o where o.name = t.name and o.source = t.source and o.id <> t.id)"
	// doubled: another episode of the title stands at the place of e. Two files of
	// one episode are its copies.
	doubled = "e.season >= 0 and exists (select 1 from entries o where o.title = e.title and o.native <> e.native and o.season = e.season and o.episode = e.episode and o.id <> e.id and o.video <> e.video)"
	// disagreeing: another source gives the file of e a number or a place that no
	// entry of t has with that file. One that knows no number or place contradicts
	// nobody, nor does an episode only the order of its source has (media.ForeignSeason).
	disagreeing = `t.name is not null and (e.season between 0 and 32767 or t.kind = 2) and exists (select 1 from entries o join titles ot on ot.id = o.title
		where o.video = e.video and ot.source <> t.source and ot.name is not null and (o.season between 0 and 32767 or ot.kind = 2)
		and not exists (select 1 from entries m where m.title = t.id and m.video = e.video and ot.name = t.name and m.season = o.season and m.episode = o.episode))`
	unplacedFrom = "entries e join titles t on t.id = e.title left join videos v on v.id = e.video where t.excluded = 0 and (t.name is null or t.kind = 1 and e.season < 0 or " +
		clashing + " or (" + doubled + ") or (" + disagreeing + "))"
)

// others are the titles t that which picks.
func others(ctx context.Context, tx *sqlitestore.Tx, which string, args ...any) ([]Claimant, error) {
	return sqlitestore.All(ctx, tx, func(rs *sql.Rows) (Claimant, error) {
		var c Claimant
		err := rs.Scan(&c.Source, &c.Native, &c.Title)
		return c, err
	}, "select t.source, t.native, t.title from titles t where "+which+" order by t.source, t.native", args...)
}

// Instance answers what the library has at id; false when it is gone.
func (s *Store) Instance(ctx context.Context, id InstanceID) (i Instance, found bool, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error {
		var ferr error
		i, found, ferr = sqlitestore.One(ctx, tx, func(rs *sql.Rows) (Instance, error) {
			i2 := Instance{ID: id}
			e := rs.Scan(&i2.VideoPath, &i2.ReleaseName, &i2.Source)
			return i2, e
		}, "select v.path, v.release, (select t.source from entries e join titles t on t.id = e.title where e.video = v.id order by t.source, t.id limit 1) from videos v where v.id = ?", id)
		if ferr != nil || !found {
			return ferr
		}
		if ok, e := sure(ctx, tx, id); e != nil || !ok {
			return e
		}
		i.Items, ferr = keysAt(ctx, tx, `select distinct t.name, e.season, e.episode from entries e join titles t on t.id = e.title
			where e.video = ? and t.name is not null and (e.season >= 0 or t.kind = 2) order by 1, 2, 3`, id)
		return ferr
	})
	return i, found, err
}

// SourceTitle is one title as its source numbers it.
type SourceTitle struct {
	Native mediasource.NativeRef
	Source media.SourceID
	// Install tells the source's install from every other that stood behind it.
	Install string
	// Doubtful says that the number may be another install's, which has another
	// title under it.
	Doubtful bool
}

// SourceTitles are the titles with root's number, by source.
func (s *Store) SourceTitles(ctx context.Context, root media.RootKey) (out []SourceTitle, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (rerr error) {
		out, rerr = sqlitestore.All(ctx, tx, func(rs *sql.Rows) (SourceTitle, error) {
			var t SourceTitle
			e := rs.Scan(&t.Source, &t.Native.Kind, &t.Native.ID, &t.Install, &t.Doubtful)
			return t, e
		}, `select t.source, t.kind, t.native, coalesce(s.proof, s.number), t.other_install or s.pending
			from titles t join sources s on s.id = t.source where t.name = ? order by t.source, t.id`, root.String())
		return rerr
	})
	return out, err
}

// RootTargets answers each source's title with root's number and the paths of its
// videos. A source nobody knows to be the same install is none: its numbers may
// mean other titles.
func (s *Store) RootTargets(ctx context.Context, root media.RootKey) (out []RootTarget, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error {
		return sqlitestore.Each(ctx, tx, func(rs *sql.Rows) error {
			var t RootTarget
			var path string
			if e := rs.Scan(&t.Source, &t.Root.Kind, &t.Root.ID, &path); e != nil {
				return e
			}
			if n := len(out); n > 0 && out[n-1].Source == t.Source && out[n-1].Root == t.Root {
				out[n-1].VideoPaths = append(out[n-1].VideoPaths, path)
				return nil
			}
			t.VideoPaths = []string{path}
			out = append(out, t)
			return nil
		}, `select distinct t.source, t.kind, t.native, v.path from titles t join sources s on s.id = t.source join entries e on e.title = t.id join videos v on v.id = e.video
			where t.name = ? and t.other_install = 0 and s.pending = 0 and s.read_whole is not null order by t.source, t.native, v.path`, root.String())
	})
	return out, err
}

// VideosBelow reports whether a source lists a video below folder.
func (s *Store) VideosBelow(ctx context.Context, folder string) (found bool, err error) {
	below := strings.TrimSuffix(folder, "/")
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (rerr error) {
		found, rerr = exists(ctx, tx, "select 1 from videos where path > ? and path < ?", below+"/", below+"0") // "0" comes after "/"
		return rerr
	})
	return found, err
}
