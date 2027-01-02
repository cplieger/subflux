package statedb

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/textfold"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/subtitlefile"
	"github.com/cplieger/subflux/internal/titlenorm"
)

// titleFacts and entryFacts are what no query asks for, as JSON. Form is the
// number of their form.
type titleFacts struct {
	Form     int
	Language string            `json:",omitempty"`
	Link     string            `json:",omitempty"`
	Titles   []string          `json:",omitempty"`
	Order    mediasource.Order `json:",omitzero"`
	Labels   []string          `json:",omitempty"` // of its tags
	// Preserved is the mediasource.Cause for which the last report could not be
	// read whole, so the record is an older one.
	Preserved uint8 `json:",omitempty"`
	// PreservedBy is the media.Scheme whose catalogue could not answer.
	PreservedBy uint8 `json:",omitempty"`
}

type entryFacts struct {
	Form     int
	Tags     []mediasource.TagRef `json:",omitempty"`
	External media.ExternalIDs    `json:",omitzero"`
	// Release is the name the file was imported under.
	Release string `json:",omitempty"`
}

const form = 1

// titleRow and entryRow are a report as its rows.
type titleRow struct {
	Kind, Year, Reason, Scheme int
	Native, Name, Title, Shown string
	TVDB, TMDB, IMDb           int64
	Spoken                     string
	Excluded                   bool
	Facts                      titleFacts
	Entries                    []entryRow
}

type entryRow struct {
	Native, File, Path    string
	Season, Episode       int
	LastSeason            int `json:"-"`
	LastEpisode           int `json:"-"`
	OwnSeason, OwnEpisode int
	Absolute, Reason      int
	OwnID                 int64
	Name, Aired           string
	Original, Spoken      string
	Excluded              bool
	Facts                 entryFacts
}

// rowsOf is a report as its rows. A film's one entry stands at no season and no
// episode.
func rowsOf(root *mediasource.Root, items []mediasource.Item) titleRow {
	t := titleRow{
		Kind: int(root.Native.Kind), Native: idText(root.Native.ID), Title: root.Title, Year: root.Year,
		Shown:  cmp.Or(root.FirstShown, fmt.Sprintf("%04d", root.Year)),
		Reason: int(root.Unidentified), Scheme: int(root.Scheme),
		TVDB: whole(root.External.TVDB), TMDB: whole(root.External.TMDB), IMDb: whole(root.External.IMDb),
		Facts: titleFacts{Form: form, Language: root.Language.String(), Link: root.Link, Titles: root.AltTitles, Order: root.Order, Labels: root.Labels},
	}
	if k, ok := media.Choose(root.Native.Kind, root.External, media.Numbering{Scheme: root.Scheme}); ok {
		t.Name = k.Root().String()
	}
	for i := range items {
		it := &items[i]
		if t.Spoken == "" {
			t.Spoken = it.OriginalLang.String()
		}
		e := entryRow{
			Native: idText(it.Native), File: idText(it.Variant), Path: it.VideoPath, Season: noPlace, Episode: noPlace,
			OwnSeason: noPlace, OwnEpisode: noPlace, Absolute: it.Absolute, Reason: int(it.Unidentified), OwnID: whole(it.SchemeEpisodeID),
			Name: it.Title, Aired: it.AirDate, Original: it.OriginalLang.String(), Spoken: tagList(it.AudioLangs), Excluded: it.Excluded,
			Facts: entryFacts{Form: form, Tags: it.Tags, External: it.External, Release: it.ReleaseName},
		}
		if root.Native.Kind == media.Episode {
			if !it.Unplaced {
				e.OwnSeason, e.OwnEpisode = it.SeriesNumbering.Season, it.SeriesNumbering.Episode
			}
			if k, ok := media.Choose(media.Episode, root.External, it.Numbering); ok {
				e.Season, e.Episode = k.Place()
			}
		}
		t.Entries = append(t.Entries, e)
	}
	slices.SortFunc(t.Entries, func(a, b entryRow) int { return strings.Compare(a.Native+"\x00"+a.File, b.Native+"\x00"+b.File) })
	t.Excluded = len(items) > 0 && !slices.ContainsFunc(items, func(it mediasource.Item) bool { return !it.Excluded })
	return t
}

// idText is a source's own id as SQLite keeps it. No message holds one.
func idText(id mediasource.NativeID) string { return string(id) }

// whole is an id as SQLite keeps it, 0 for one no catalogue gives.
func whole(id uint64) int64 {
	if id > math.MaxInt64 || !media.ValidExternalID(id) {
		return 0
	}
	return int64(id)
}

func tagList(ts []language.Tag) string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.String()
	}
	return strings.Join(out, ",")
}

func (t *titleRow) digest() ([]byte, error) {
	b, err := json.Marshal(t)
	if err != nil {
		return nil, errtext.Errorf("a report does not encode: %w", err)
	}
	sum := sha256.Sum256(b)
	return sum[:], nil
}

// handle is a video's name in the calls: a digest of its path, so that it
// outlives a library read anew.
func handle(path string) string {
	sum := sha256.Sum256([]byte(path))
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:15]))
}

// reporting is one title's save.
type reporting struct {
	tx *sqlitestore.Tx
	// there says of old files whether they still are, and ask are those it lacks.
	there map[string]bool
	ask   []string
	src   string
	now   int64
	// of is the read it belongs to, and lined the new files it has put in line.
	of    *Read
	lined []string
	// id is the title's row, 0 while it has none.
	id int64
	// other says that old was read from another install of the source.
	other bool
	// beside are the public names of other titles whose files this report renames.
	beside []string
	// old is the title as stored, its places under the last name it had.
	old    []listed
	digest []byte
	facts  titleFacts
	name   string // the public name now, "" for none
	since  int64  // when it got last
	last   string // the last one it had
	// relabelled says that its tags are others now, which counts for its copies in
	// other sources too.
	relabelled bool
}

// report stores what src lists for one title, in one save: moves of what people
// made come from the whole old record against the whole new one. It answers
// whether anything changed. A title whose order could not be read keeps its
// record. New files wait to be searched, and with a cause all of the title's do.
func (s *Store) report(ctx context.Context, src media.SourceID, number int64, root *mediasource.Root, items []mediasource.Item, cause WorkCause, of *Read) (changed bool, err error) {
	if cerr := checkReport(root, items); cerr != nil {
		return false, cerr
	}
	// Whether an old file is still there is looked up between two tries, since a
	// save waits for no disk.
	there := map[string]bool{}
	for {
		var ask []string
		changed, ask, err = s.storeTitle(ctx, src, number, root, rowsOf(root, items), cause, of, there)
		if len(ask) == 0 {
			break
		}
		wait, cancel := context.WithTimeout(ctx, lookWait)
		for _, path := range ask {
			there[path] = s.there(wait, path)
		}
		cancel()
	}
	if err == nil && changed {
		s.wake()
	}
	return changed, err
}

// errAsk ends a save that needs to know whether files are there.
var errAsk = errtext.New("a report has to know which files are there")

// storeTitle is one try of report. With paths to ask for it has stored nothing.
func (s *Store) storeTitle(ctx context.Context, src media.SourceID, number int64, root *mediasource.Root, next titleRow, cause WorkCause, of *Read, there map[string]bool) (changed bool, ask []string, err error) {
	kept := root.Outcome.Preserved || root.Outcome.Excluded
	var lined []string
	err = s.saveOf(ctx, src, number, "store a title", func(ctx context.Context, tx *sqlitestore.Tx) (serr error) {
		r := &reporting{tx: tx, there: there, src: string(src), now: s.now().UnixMilli(), of: of}
		changed, serr = r.take(ctx, root, &next, kept)
		lined = r.lined
		if ask = r.ask; len(ask) > 0 {
			return errAsk
		}
		if serr == nil && changed {
			serr = s.countAll(ctx, tx, append(r.beside, r.name, next.Name)...)
		}
		if serr != nil || kept && !changed { // it is read again every few minutes, with nothing new to search
			return serr
		}
		return r.enqueue(ctx, cause)
	})
	if err == nil && of != nil {
		of.lined = append(of.lined, lined...)
	}
	return changed, ask, err
}

// take stores t, or for kept only what a title without a readable order can say.
func (r *reporting) take(ctx context.Context, root *mediasource.Root, t *titleRow, kept bool) (changed bool, err error) {
	if kept {
		return r.preserve(ctx, root, t)
	}
	if changed, err = r.replace(ctx, t); err != nil || r.id == 0 {
		return changed, err
	}
	return changed, r.putOrders(ctx, root)
}

// hold marks which of the stored entries wait: those the source does not show as it
// did when they were placed, or when nobody could place them.
func (r *reporting) hold(ctx context.Context, t *titleRow) (changed bool, err error) {
	type shown struct {
		native, file, path         string
		ownSeason, ownEpisode, own int64
	}
	now := map[shown]bool{}
	if t.Name == r.name && r.facts.Order == t.Facts.Order {
		for i := range t.Entries {
			e := &t.Entries[i]
			now[shown{e.Native, e.File, e.Path, int64(e.OwnSeason), int64(e.OwnEpisode), e.OwnID}] = true
		}
	}
	type entry struct {
		shown
		id    int64
		waits bool
	}
	stored, err := sqlitestore.All(ctx, r.tx, func(rs *sql.Rows) (e entry, err error) {
		return e, rs.Scan(&e.id, &e.native, &e.file, &e.path, &e.ownSeason, &e.ownEpisode, &e.own, &e.waits)
	}, `select e.id, e.native, e.file, coalesce(v.path, ''), e.own_season, e.own_episode, e.own_id, e.waits
		from entries e left join videos v on v.id = e.video where e.title = ?`, r.id)
	if err != nil {
		return false, err
	}
	for _, e := range stored {
		if waits := !now[e.shown]; waits != e.waits {
			changed = true
			if err := exec(ctx, r.tx, "update entries set waits = ? where id = ?", waits, e.id); err != nil {
				return false, err
			}
		}
	}
	return changed, nil
}

// enqueue puts the title's videos in line, with new tags those of its copies in other
// sources as well; cause 0 asks for nothing.
func (r *reporting) enqueue(ctx context.Context, cause WorkCause) error {
	if cause == 0 {
		return nil
	}
	return exec(ctx, r.tx, `insert into queue (video, cause, place, not_before) select distinct video, ?1, ?2, ?5 from entries where video is not null
				and (title = ?3 or ?4 and title in (select c.id from titles c join titles t on t.name = c.name where t.id = ?3))
			on conflict (video) do update set cause = max(cause, excluded.cause), not_before = min(not_before, excluded.not_before), put_off = null, turn = turn + 1`, int(cause), r.now, r.id, r.relabelled, r.notBefore())
}

// notBefore is from when on what r brings is searched, 0 for at once.
func (r *reporting) notBefore() int64 {
	if r.of == nil {
		return 0
	}
	return r.of.scope.notBefore()
}

func checkReport(root *mediasource.Root, items []mediasource.Item) error {
	if root.Native.ID == "" || (root.Native.Kind != media.Episode && root.Native.Kind != media.Movie) {
		return errtext.Errorf("a root reference of kind %d names no series or movie", root.Native.Kind)
	}
	type file struct{ item, variant mediasource.NativeID }
	seen := make(map[file]bool, len(items))
	for i := range items {
		it := &items[i]
		switch {
		case it.Native == "":
			return errtext.New("a root reports an item with no native id")
		case seen[file{it.Native, it.Variant}]:
			return errtext.New("a root reports an item twice")
		case it.VideoPath != "" && (!filepath.IsAbs(it.VideoPath) || filepath.Clean(it.VideoPath) != it.VideoPath):
			return errtext.New("an item has a video path that is not absolute and clean")
		}
		seen[file{it.Native, it.Variant}] = true
	}
	return nil
}

func (r *reporting) load(ctx context.Context, t *titleRow) error {
	var name, last sql.Null[string]
	var since sql.Null[int64]
	var facts string
	_, found, terr := sqlitestore.One(ctx, r.tx, func(rs *sql.Rows) (struct{}, error) {
		return struct{}{}, rs.Scan(&r.id, &name, &since, &last, &r.other, &r.digest, &facts)
	}, "select id, name, name_since, name_last, other_install, digest, facts from titles where source = ? and kind = ? and native = ?", r.src, t.Kind, t.Native)
	if terr != nil || !found {
		return terr
	}
	r.name, r.since, r.last = name.V, since.V, last.V
	if err := json.Unmarshal([]byte(facts), &r.facts); err != nil {
		return corrupt("a title's facts", err)
	}
	old, eerr := sqlitestore.All(ctx, r.tx, func(rs *sql.Rows) (listed, error) {
		var l listed
		var path sql.Null[string]
		var own int64
		err := rs.Scan(&l.native, &l.file, &l.at.season, &l.at.episode, &own, &path)
		l.path, l.ownID = path.V, uint64(own) //nolint:gosec // G115: stored by whole
		if l.at.season != noPlace || t.Kind == int(media.Movie) {
			l.at.name = r.last
		}
		return l, err
	}, "select e.native, e.file, e.last_season, e.last_episode, e.own_id, v.path from entries e left join videos v on v.id = e.video where e.title = ?", r.id)
	r.old = old
	return eerr
}

// replace puts t in the place of what is stored.
func (r *reporting) replace(ctx context.Context, t *titleRow) (bool, error) {
	digest, derr := t.digest()
	if derr != nil {
		return false, derr
	}
	if err := r.load(ctx, t); err != nil || !r.other && bytes.Equal(r.digest, digest) {
		return false, err
	}
	if err := r.idle(ctx); err != nil {
		return false, err
	}
	r.relabelled = !slices.Equal(r.facts.Labels, t.Facts.Labels)
	now := t.listed()
	of := paired(r.old, now, !r.other && (t.Name == r.last || t.Name == "" && r.name == ""))
	asleep(r.old, now, of, cmp.Or(t.Name, r.last))
	if err := r.carry(ctx, movesOf(r.old, now, of)); err != nil {
		return false, err
	}
	if err := r.follow(ctx, renamesOf(r.old, now, of)); err != nil {
		return false, err
	}
	for i := range now {
		t.Entries[i].LastSeason, t.Entries[i].LastEpisode = now[i].at.season, now[i].at.episode
	}
	if err := r.write(ctx, t, digest); err != nil {
		return false, err
	}
	if slices.ContainsFunc(of, func(i int) bool { return i >= 0 }) { // a file shows that it is the same title
		if err := r.renameLanguages(ctx, r.last, t.Name); err != nil {
			return false, err
		}
	}
	_, err := r.tx.Changed(ctx, changedLibrary, cmp.Or(t.Name, r.last))
	return true, err
}

// ErrWriting says that a subtitle of the title is being written this moment, so its report
// has to come again.
var ErrWriting = errtext.New("a subtitle of the title is being written")

// writeTakes is how long a write may be at work. One that is older waits for a
// folder that is away, and goes along with its video.
const writeTakes = 10 * time.Minute

// idle refuses a title one of whose videos a write is at work on.
func (r *reporting) idle(ctx context.Context) error {
	busy, err := exists(ctx, r.tx, "select 1 from plans p join videos v on v.path = p.video join entries e on e.video = v.id where e.title = ? and p.made_at > ?", r.id, r.now-writeTakes.Milliseconds())
	if err == nil && busy {
		return ErrWriting
	}
	return err
}

// listed are t's entries as paired reads them.
func (t *titleRow) listed() []listed {
	out := make([]listed, len(t.Entries))
	for i := range t.Entries {
		e := &t.Entries[i]
		out[i] = listed{native: e.Native, file: e.File, path: e.Path, ownID: uint64(e.OwnID), at: place{season: e.Season, episode: e.Episode}} //nolint:gosec // G115: from whole
		if e.Season != noPlace || t.Kind == int(media.Movie) {
			out[i].at.name = t.Name
		}
	}
	return out
}

// carry takes what people made and what was tried along with moves, all at once:
// aside first, so that numbers trading places land as the report says. What is
// at a place another title had before stays with that title.
func (r *reporting) carry(ctx context.Context, moves []move) error {
	var mine []move
	for _, m := range moves {
		others, err := exists(ctx, r.tx, `select 1 from titles t join entries e on e.title = t.id where t.name_last = ? and e.last_season = ? and e.last_episode = ?
			 and t.id <> ? and (t.source <> ? or t.name_since <= ?)`, m.from.name, m.from.season, m.from.episode, r.id, r.src, r.since)
		if err != nil {
			return err
		}
		if !others {
			mine = append(mine, m)
		}
	}
	mine, err := allowed(mine, func(p place) (bool, error) {
		return exists(ctx, r.tx, `select 1 from locks where name = ?1 and season = ?2 and episode = ?3
			 union all select 1 from history_episodes where name = ?1 and season = ?2 and episode = ?3
			 union all select 1 from never_again where name = ?1 and season = ?2 and episode = ?3 limit 1`, p.name, p.season, p.episode)
	})
	if err != nil {
		return err
	}
	return inTurn(mine, func(i int, m move) error { return r.relabel(ctx, m.from, place{name: aside, season: i}) },
		func(i int, m move) error {
			// A site's answer for whoever stood there before says nothing of this one,
			// and a write for both episodes names the one place once.
			err := cmp.Or(exec(ctx, r.tx, "delete from waits where name = ? and season = ? and episode = ?", m.to.name, m.to.season, m.to.episode),
				exec(ctx, r.tx, "delete from plan_episodes where name = ? and season = ? and episode = ? and plan in (select plan from plan_episodes where name = ? and season = ?)", m.to.name, m.to.season, m.to.episode, aside, i))
			if err != nil {
				return err
			}
			return r.relabel(ctx, place{name: aside, season: i}, m.to)
		})
}

// aside is the name of what is between two places inside one save.
const aside = "~"

func inTurn[T any](all []T, out, in func(int, T) error) error {
	for _, step := range []func(int, T) error{out, in} {
		for i, v := range all {
			if err := step(i, v); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *reporting) relabel(ctx context.Context, from, to place) error {
	for _, q := range []string{
		"update locks set name = ?, season = ?, episode = ? where name = ? and season = ? and episode = ?",
		"update never_again set name = ?, season = ?, episode = ? where name = ? and season = ? and episode = ?",
		"update history_episodes set name = ?, season = ?, episode = ? where name = ? and season = ? and episode = ?",
		"update plan_episodes set name = ?, season = ?, episode = ? where name = ? and season = ? and episode = ?",
		"update waits set name = ?, season = ?, episode = ? where name = ? and season = ? and episode = ?",
	} {
		if err := exec(ctx, r.tx, q, to.name, to.season, to.episode, from.name, from.season, from.episode); err != nil {
			return err
		}
	}
	return nil
}

// renamesOf are the files the source calls otherwise now.
func renamesOf(old, now []listed, of []int) []rename {
	var out []rename
	for i, j := range of {
		if j < 0 || old[j].path == "" || now[i].path == "" || old[j].path == now[i].path {
			continue
		}
		if n := (rename{from: old[j].path, to: now[i].path}); !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// spot is where a file lies.
type spot struct{ folder, name string }

// ourFile is a subtitle of ours whose video is renamed.
type ourFile struct {
	shift[spot]
	video string
	id    int64
}

// follow takes a video's row, so what is known of it, the records of our subtitles
// and an unfinished write along with renames. A file another title still names
// stays, and so does one that has not moved.
func (r *reporting) follow(ctx context.Context, renames []rename) error {
	var mine []rename
	for _, n := range renames {
		stays, err := r.stays(ctx, n)
		if err != nil {
			return err
		}
		if !stays {
			mine = append(mine, n)
		}
	}
	var ours []ourFile
	for _, n := range mine {
		found, err := r.renamed(ctx, n)
		if err != nil {
			return err
		}
		ours = append(ours, found...)
	}
	if err := r.readdress(ctx, mine); err != nil {
		return err
	}
	for _, n := range mine {
		names, err := sqlitestore.All(ctx, r.tx, scanText, "select distinct t.name from videos v join entries e on e.video = v.id join titles t on t.id = e.title where v.path = ? and t.id <> ? and t.name is not null", n.to, r.id)
		if err != nil {
			return err
		}
		r.beside = append(r.beside, names...)
	}
	err := inTurn(mine, func(_ int, n rename) error { return r.replan(ctx, n.from, aside+n.to) },
		func(_ int, n rename) error { return r.replan(ctx, aside+n.to, n.to) })
	if err != nil {
		return err
	}
	return r.rename(ctx, ours)
}

// stays reports whether what belongs to the old file of n stays with it: another
// title still names it, or n is no rename at all. Then the new path is a video of
// another title and the old file is still there, so the source names another copy
// now, as after an edit of its path mappings.
func (r *reporting) stays(ctx context.Context, n rename) (bool, error) {
	others, err := exists(ctx, r.tx, "select 1 from videos v join entries e on e.video = v.id where v.path = ? and e.title <> ?", n.from, r.id)
	if err != nil || others {
		return others, err
	}
	known, err := exists(ctx, r.tx, "select 1 from videos v join entries e on e.video = v.id where v.path = ? and e.title <> ?", n.to, r.id)
	if err != nil || !known {
		return false, err
	}
	there, looked := r.there[n.from]
	if !looked {
		r.ask = append(r.ask, n.from)
	}
	return there, nil
}

// rename gives our subtitles their new names and videos. One whose name is taken
// stays as it is, of a video that is gone.
func (r *reporting) rename(ctx context.Context, ours []ourFile) error {
	steps := make([]shift[spot], len(ours))
	for i := range ours {
		steps[i] = ours[i].shift
	}
	free, err := allowed(steps, func(s spot) (bool, error) {
		return exists(ctx, r.tx, "select 1 from subtitles where folder = ? and name = ?", s.folder, s.name)
	})
	if err != nil {
		return err
	}
	ours = slices.DeleteFunc(ours, func(f ourFile) bool { return !slices.Contains(free, f.shift) })
	return inTurn(ours, func(_ int, f ourFile) error {
		return exec(ctx, r.tx, "update subtitles set folder = ? where id = ?", aside+f.from.folder, f.id)
	}, func(_ int, f ourFile) error {
		return exec(ctx, r.tx, "update subtitles set folder = ?, name = ?, video = ? where id = ?", f.to.folder, f.to.name, f.video, f.id)
	})
}

// renamed are our subtitles beside n's video under the names the app gives them
// with it: the video's stem is exchanged.
func (r *reporting) renamed(ctx context.Context, n rename) ([]ourFile, error) {
	stem := subtitlefile.Stem(filepath.Base(n.from)) + "."
	return sqlitestore.All(ctx, r.tx, func(rs *sql.Rows) (ourFile, error) {
		f := ourFile{video: n.to}
		err := rs.Scan(&f.id, &f.from.folder, &f.from.name)
		f.to = f.from
		if rest, ok := strings.CutPrefix(f.from.name, stem); ok && f.from.folder == filepath.Dir(n.from) {
			f.to = spot{filepath.Dir(n.to), subtitlefile.Stem(filepath.Base(n.to)) + "." + rest}
		}
		return f, err
	}, "select id, folder, name from subtitles where video = ? order by id", n.from)
}

// readdress gives the videos' rows their new paths, where no other video has them.
func (r *reporting) readdress(ctx context.Context, renames []rename) error {
	free, err := allowed(renames, func(path string) (bool, error) {
		return exists(ctx, r.tx, "select 1 from videos where path = ?", path)
	})
	if err != nil {
		return err
	}
	const q = "update videos set path = ?, handle = ? where path = ?"
	return inTurn(free, func(_ int, n rename) error { return exec(ctx, r.tx, q, aside+n.to, aside+n.to, n.from) },
		func(_ int, n rename) error { return exec(ctx, r.tx, q, n.to, handle(n.to), aside+n.to) })
}

// replan hangs an unfinished write for the video at from on the one at to, but
// where another waits already.
func (r *reporting) replan(ctx context.Context, from, to string) error {
	return exec(ctx, r.tx, "update plans set video = ?1, moved = 1 where video = ?2 and not exists (select 1 from plans p where p.video = ?1 and p.name = plans.name)", to, from)
}

// search is what a person may call t.
func (t *titleRow) search() string {
	return textfold.Fold(strings.Join(append([]string{t.Title}, t.Facts.Titles...), "\n"))
}

// write stores t's rows and drops what it no longer lists.
func (r *reporting) write(ctx context.Context, t *titleRow, digest []byte) error {
	facts, err := json.Marshal(t.Facts)
	if err != nil {
		return errtext.Errorf("a title's facts do not encode: %w", err)
	}
	last := cmp.Or(t.Name, r.last)
	if last != r.last {
		r.since = r.now
	}
	id, _, err := sqlitestore.One(ctx, r.tx, scanInt, `insert into titles
		(source, kind, native, name, name_since, name_last, reason, title, sorted, search, year, shown, scheme, tvdb, tmdb, imdb, spoken, excluded, facts, digest, read_at)
		values (?, ?, ?, nullif(?, ''), ?, nullif(?, ''), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		on conflict (source, kind, native) do update set name = excluded.name, name_since = excluded.name_since, name_last = excluded.name_last,
		reason = excluded.reason, title = excluded.title, sorted = excluded.sorted, search = excluded.search, year = excluded.year, shown = excluded.shown, scheme = excluded.scheme,
		tvdb = excluded.tvdb, tmdb = excluded.tmdb, imdb = excluded.imdb, spoken = excluded.spoken, excluded = excluded.excluded,
		facts = excluded.facts, digest = excluded.digest, read_at = excluded.read_at, other_install = 0 returning id`,
		r.src, t.Kind, t.Native, t.Name, r.since, last, t.Reason, t.Title, titlenorm.Normalize(t.Title), t.search(), t.Year, t.Shown, t.Scheme, t.TVDB, t.TMDB, t.IMDb,
		t.Spoken, t.Excluded, string(facts), digest, r.now)
	if err != nil {
		return err
	}
	r.id = id
	listed := make(map[[2]string]bool, len(t.Entries))
	for i := range t.Entries {
		e := &t.Entries[i]
		listed[[2]string{e.Native, e.File}] = true
		if err := r.writeEntry(ctx, e); err != nil {
			return err
		}
	}
	for i := range r.old {
		if o := &r.old[i]; !listed[[2]string{o.native, o.file}] {
			if err := exec(ctx, r.tx, "delete from entries where title = ? and native = ? and file = ?", r.id, o.native, o.file); err != nil {
				return err
			}
		}
	}
	for i := range r.old {
		if err := dropVideo(ctx, r.tx, r.old[i].path); err != nil {
			return err
		}
	}
	return nil
}

// dropVideo deletes the video at path once no entry names it.
func dropVideo(ctx context.Context, tx *sqlitestore.Tx, path string) error {
	if path == "" {
		return nil
	}
	return exec(ctx, tx, "delete from videos where path = ? and not exists (select 1 from entries where video = videos.id)", path)
}

func (r *reporting) writeEntry(ctx context.Context, e *entryRow) error {
	facts, err := json.Marshal(e.Facts)
	if err != nil {
		return errtext.Errorf("an entry's facts do not encode: %w", err)
	}
	if e.Path != "" {
		if err := exec(ctx, r.tx, `insert into videos (path, handle, release) values (?, ?, ?)
			on conflict (path) do update set release = excluded.release where release <> excluded.release`, e.Path, handle(e.Path), e.Facts.Release); err != nil {
			return err
		}
		if !slices.ContainsFunc(r.old, func(o listed) bool { return o.path == e.Path }) {
			round, open, err := roundOf(ctx, r.tx, r.of)
			if err != nil {
				return err
			}
			r.lined = append(r.lined, e.Path)
			if err := exec(ctx, r.tx, `insert into queue (video, cause, place, round, not_before) select id, ?, ?, ?, ? from videos where path = ? and ?
				on conflict (video) do nothing`, int(Scan), r.now, round, r.notBefore(), e.Path, open); err != nil {
				return err
			}
		}
	}
	return exec(ctx, r.tx, `insert into entries
		(title, native, file, season, episode, last_season, last_episode, own_season, own_episode, absolute, own_id, reason, name, aired, original, spoken, excluded, video, facts)
		values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, (select id from videos where path = ?), ?)
		on conflict (title, native, file) do update set season = excluded.season, episode = excluded.episode,
		last_season = excluded.last_season, last_episode = excluded.last_episode, own_season = excluded.own_season,
		own_episode = excluded.own_episode, absolute = excluded.absolute, own_id = excluded.own_id, reason = excluded.reason, name = excluded.name,
		aired = excluded.aired, original = excluded.original, spoken = excluded.spoken, excluded = excluded.excluded, waits = 0, video = excluded.video, facts = excluded.facts`,
		r.id, e.Native, e.File, e.Season, e.Episode, e.LastSeason, e.LastEpisode, e.OwnSeason, e.OwnEpisode, e.Absolute, e.OwnID, e.Reason, e.Name, e.Aired, e.Original, e.Spoken, e.Excluded, e.Path, string(facts))
}

// preserve keeps what is stored of a title whose order cannot be read now, with
// the reason. An entry the source still shows as it did stands where it stood, and
// every other one waits. The tags and what they leave out need no order and follow
// the report. The digest goes, so the next whole report is stored.
func (r *reporting) preserve(ctx context.Context, root *mediasource.Root, t *titleRow) (bool, error) {
	if err := r.load(ctx, t); err != nil || r.id == 0 {
		return false, err
	}
	before := r.facts.Preserved
	r.relabelled, r.facts.Labels = !slices.Equal(r.facts.Labels, t.Facts.Labels), t.Facts.Labels
	r.facts.Preserved, r.facts.PreservedBy = 0, 0
	if root.Outcome.Preserved {
		r.facts.Preserved, r.facts.PreservedBy = uint8(mediasource.Unreachable), uint8(root.Scheme)
		if c := root.Outcome.Cause; c != nil && c.Cause != 0 {
			r.facts.Preserved = uint8(c.Cause)
		}
	}
	facts, jerr := json.Marshal(r.facts)
	if jerr != nil {
		return false, errtext.Errorf("a title's facts do not encode: %w", jerr)
	}
	if err := exec(ctx, r.tx, "update titles set facts = ?, digest = x'', excluded = ? where id = ?", string(facts), t.Excluded, r.id); err != nil {
		return false, err
	}
	changed, herr := r.hold(ctx, t)
	if herr != nil {
		return false, herr
	}
	tagged, terr := r.exclude(ctx, t)
	if terr != nil || !changed && !tagged && !r.relabelled && before == r.facts.Preserved {
		return false, terr
	}
	_, err := r.tx.Changed(ctx, changedLibrary, r.last)
	return true, err
}

// exclude has the stored entries follow what t's tags leave out.
func (r *reporting) exclude(ctx context.Context, t *titleRow) (bool, error) {
	changed := false
	for i := range t.Entries {
		e := &t.Entries[i]
		res, err := r.tx.ExecContext(ctx, "update entries set excluded = ? where title = ? and native = ? and excluded <> ?", e.Excluded, r.id, e.Native, e.Excluded)
		if err != nil {
			return false, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return false, err
		}
		changed = changed || n > 0
	}
	return changed, nil
}
