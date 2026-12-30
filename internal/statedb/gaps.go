package statedb

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"

	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/enumtext"
	"github.com/cplieger/subflux/internal/language"
)

// Coverage is how well a video has one wanted pair.
type Coverage uint8

// The coverages, worst first.
const (
	Missing Coverage = iota + 1
	Substitute
	Exact
)

const wordMissing = "missing"

var coverageNames = []string{Missing: wordMissing, Substitute: "substitute", Exact: "exact"}

// MarshalText is missing, substitute or exact.
func (c Coverage) MarshalText() ([]byte, error) {
	return enumtext.Marshal(coverageNames, "coverage", c)
}

// UnmarshalText reads MarshalText's words and refuses every other text.
func (c *Coverage) UnmarshalText(b []byte) error {
	return enumtext.Unmarshal(coverageNames, "coverage", b, c)
}

// Values lists the words MarshalText writes.
func (Coverage) Values() []string { return enumtext.Values(coverageNames) }

// wish is one pair the rules want for a video.
type wish struct {
	tag     language.Tag
	variant language.Variant
	// hiCounts is Target.HICounts for a Standard pair.
	hiCounts bool
}

func (w wish) pair() pair { return pair{w.tag, w.variant} }

type pair struct {
	tag     language.Tag
	variant language.Variant
}

// held is one subtitle a video has: inside it, beside it or ours.
type held struct {
	tag   language.Tag
	flags language.Flags
}

// judge is how have covers w, and whether some of it serves w at all, if only
// by a person's choice, so that a lock on w protects something. Where hiCounts,
// a full subtitle for the deaf serves Standard too, in the exact language alone.
func (w wish) judge(policy language.Policy, have []held) (c Coverage, serves bool) {
	c = Missing
	for _, h := range have {
		class := policy.Grade(w.tag, h.tag).Class
		asPlain := w.hiCounts && h.flags == language.Flags{HI: true} && class == language.Exact
		if !h.flags.Serves(w.variant) && !asPlain {
			continue
		}
		switch class {
		case language.Exact:
			c, serves = Exact, true
		case language.Substitute:
			c, serves = max(c, Substitute), true
		case language.ManualOnly:
			serves = true
		case language.ClassUnrelated:
		}
	}
	return c, serves
}

// rules are what the user wants, as of one generation.
type rules struct {
	policy     language.Policy
	codecs     []string // ignored, sorted
	digest     [32]byte // of both, and of subflux's version
	generation int64
}

// wishes are what a video wants of a title for which a person wants own, nil for
// nothing of its own.
func (r *rules) wishes(own []language.Wanted, original language.Tag, spoken []language.Tag) []wish {
	targets := language.TargetsOf(own)
	if own == nil {
		targets = r.policy.TargetsFor(original, spoken)
	}
	var out []wish
	for _, target := range targets {
		for _, v := range target.Variants {
			out = append(out, wish{tag: target.Tag, variant: v, hiCounts: v == language.Standard && target.HICounts()})
		}
	}
	return out
}

func (s *Store) newRules(policy language.Policy, ignored []string) *rules {
	r := &rules{policy: policy, codecs: slices.Compact(slices.Sorted(slices.Values(ignored)))}
	d := policy.Digest()
	r.digest = sha256.Sum256([]byte(s.version + "\x00" + string(d[:]) + strings.Join(r.codecs, "\x00")))
	return r
}

// put stores r as the rules in force. Under other ones than before, and under
// another version of subflux, which may judge otherwise, every title has to be
// counted anew: see Recount.
func (r *rules) put(ctx context.Context, tx *sqlitestore.Tx) (err error) {
	r.generation, _, err = sqlitestore.One(ctx, tx, scanInt, `insert into rules (only, digest, generation) values (1, ?, 1)
		on conflict (only) do update set digest = excluded.digest, generation = generation + (digest <> excluded.digest),
		counted = case when digest = excluded.digest then counted else min(counted, 0) - 1 end returning generation`, r.digest[:])
	return err
}

// countStep is how many entries one save of Recount covers at least.
const countStep = 2000

// Policy answers the languages in force, none before the first Activate.
func (s *Store) Policy() language.Policy {
	if r := s.rules.Load(); r != nil {
		return r.policy
	}
	return language.Policy{}
}

// Recount counts every title under the rules in force, a few to a save so that
// others get their turn. It begins anew when a source is dropped meanwhile, and
// ends early when other rules come into force.
func (s *Store) Recount(ctx context.Context) error {
	for last, asked, more := "", int64(1), true; more; {
		err := s.save(ctx, "count the gaps", func(ctx context.Context, tx *sqlitestore.Tx) error {
			now, found, e := sqlitestore.One(ctx, tx, scanInt, "select counted from rules where generation = ?", s.rules.Load().generation)
			if e != nil || !found || now > 0 {
				more = false
				return e
			}
			if now != asked {
				last, asked = "", now
			}
			last, more, e = s.countFrom(ctx, tx, last)
			return e
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// countFrom counts titles after last, about [countStep] lines, and says where it
// stopped. more is false when there were none.
func (s *Store) countFrom(ctx context.Context, tx *sqlitestore.Tx, last string) (stopped string, more bool, err error) {
	names, err := sqlitestore.All(ctx, tx, scanText, "select distinct name from titles where name > ? order by name limit 200", last)
	if err != nil {
		return "", false, err
	}
	if len(names) == 0 {
		return "", false, exec(ctx, tx, "update rules set counted = 1")
	}
	for done := 0; len(names) > 0 && done < countStep; names = names[1:] {
		n, e := s.count(ctx, tx, names[0])
		if e != nil {
			return "", false, e
		}
		done, last = done+n+1, names[0]
	}
	return last, true, nil
}

// seat is one video at one place of a title.
type seat struct {
	place
	own              []language.Wanted // of its title
	video            InstanceID
	original, spoken string
	looked           bool
	tracks           string
}

// seats are the videos of the titles named name that count: no tag leaves them
// out, and somebody speaks in them. One two sources list stands there once.
func seats(ctx context.Context, tx *sqlitestore.Tx, name string) ([]seat, error) {
	own, err := ownLanguages(ctx, tx, name)
	if err != nil {
		return nil, err
	}
	all, err := sqlitestore.All(ctx, tx, func(rs *sql.Rows) (seat, error) {
		f := seat{name: name, own: own}
		err := rs.Scan(&f.season, &f.episode, &f.video, &f.original, &f.spoken, &f.looked, &f.tracks)
		return f, err
	}, `select e.season, e.episode, e.video, e.original, e.spoken, l.folder_at is not null and l.probed_at is not null and l.failed = 0, coalesce(l.tracks, '')
		from titles t join entries e on e.title = t.id left join looks l on l.video = e.video
		where t.name = ? and (e.season >= 0 or t.kind = 2) and e.excluded = 0 and coalesce(l.speechless, 0) = 0 and e.video is not null order by e.season, e.episode, e.video, t.id`, name)
	return slices.CompactFunc(all, func(a, b seat) bool { return a.place == b.place && a.video == b.video }), err
}

// holding is what each video of name has.
func holding(ctx context.Context, tx *sqlitestore.Tx, name string, fs []seat, codecs []string) (map[InstanceID][]held, error) {
	out, err := embeddedIn(fs, codecs)
	if err != nil {
		return nil, err
	}
	for _, q := range []string{
		`select distinct e.video, b.language, b.flags, b.name from titles t join entries e on e.title = t.id join beside b on b.video = e.video where t.name = ?`,
		`select distinct e.video, s.language, s.flags, s.folder || '/' || s.name from titles t join entries e on e.title = t.id join videos v on v.id = e.video
		 join subtitles s on s.video = v.path where t.name = ?`,
	} {
		err = sqlitestore.Each(ctx, tx, func(rs *sql.Rows) error {
			var video InstanceID
			var tag, file string
			var flags uint8
			if e := rs.Scan(&video, &tag, &flags, &file); e != nil {
				return e
			}
			if t, ok := language.Parse(tag); ok {
				out[video] = append(out[video], held{t, flagsOf(flags)})
			}
			return nil
		}, q, name)
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// embeddedIn is what each video holds inside itself, without the ignored codecs.
func embeddedIn(fs []seat, codecs []string) (map[InstanceID][]held, error) {
	out := map[InstanceID][]held{}
	for _, f := range fs {
		if _, done := out[f.video]; done || f.tracks == "" {
			continue
		}
		var tracks []EmbeddedTrack
		if err := json.Unmarshal([]byte(f.tracks), &tracks); err != nil {
			return nil, corrupt("a video's tracks", err)
		}
		out[f.video] = nil
		for _, t := range tracks {
			if _, ignored := slices.BinarySearch(codecs, t.Codec); !ignored && t.Tag != (language.Tag{}) {
				out[f.video] = append(out[f.video], held{t.Tag, t.Flags})
			}
		}
	}
	return out, nil
}

// countAll counts each of names once.
func (s *Store) countAll(ctx context.Context, tx *sqlitestore.Tx, names ...string) error {
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		if _, err := s.count(ctx, tx, name); err != nil {
			return err
		}
	}
	return nil
}

type tally struct{ counted, exact, close, lacking, unknown, locked int }

// count writes the gaps of the titles named name under the rules in force and
// answers how many files it judged. It runs in the save that changed them.
func (s *Store) count(ctx context.Context, tx *sqlitestore.Tx, name string) (int, error) {
	r := s.rules.Load()
	if r == nil || name == "" {
		return 0, nil
	}
	fs, err := seats(ctx, tx, name)
	if err != nil {
		return 0, err
	}
	have, err := holding(ctx, tx, name, fs, r.codecs)
	if err != nil {
		return 0, err
	}
	locks, err := locksOf(ctx, tx, name)
	if err != nil {
		return 0, err
	}
	sums := map[pair]*tally{}
	for i := range fs {
		f := &fs[i]
		for _, w := range r.wishes(f.own, tagOf(f.original), tagsOf(f.spoken)) {
			sum := sums[w.pair()]
			if sum == nil {
				sum = &tally{}
				sums[w.pair()] = sum
			}
			c, _ := w.judge(r.policy, have[f.video])
			sum.add(c, f.looked, locks[lock{f.place, w.pair()}])
		}
	}
	return len(fs), writeMissing(ctx, tx, name, r.generation, sums)
}

func (t *tally) add(c Coverage, looked, locked bool) {
	t.counted++
	switch c {
	case Exact:
		t.exact++
	case Substitute:
		t.close++
	case Missing:
		t.lacking++
		if !looked {
			t.unknown++
		}
	}
	if locked {
		t.locked++
	}
}

func writeMissing(ctx context.Context, tx *sqlitestore.Tx, name string, generation int64, sums map[pair]*tally) error {
	if err := exec(ctx, tx, "delete from missing where name = ?", name); err != nil {
		return err
	}
	for p, t := range sums {
		if err := exec(ctx, tx, `insert into missing (name, target, variant, counted, exact, close, lacking, unknown, locked, rules) values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			name, p.tag.String(), int(p.variant), t.counted, t.exact, t.close, t.lacking, t.unknown, t.locked, generation); err != nil {
			return err
		}
	}
	return nil
}

// lock is one "leave this alone".
type lock struct {
	at place
	pair
}

func locksOf(ctx context.Context, tx *sqlitestore.Tx, name string) (map[lock]bool, error) {
	out := map[lock]bool{}
	err := sqlitestore.Each(ctx, tx, func(rs *sql.Rows) error {
		l := lock{at: place{name: name}}
		var tag string
		if err := rs.Scan(&l.at.season, &l.at.episode, &tag, &l.variant); err != nil {
			return err
		}
		l.tag = tagOf(tag)
		out[l] = true
		return nil
	}, "select season, episode, target, variant from locks where name = ?", name)
	return out, err
}

// tagOf is a stored tag; every one was written by Tag.String.
func tagOf(s string) language.Tag {
	t, _ := language.Parse(s)
	return t
}

func tagsOf(s string) []language.Tag {
	if s == "" {
		return nil
	}
	var out []language.Tag
	for t := range strings.SplitSeq(s, ",") {
		out = append(out, tagOf(t))
	}
	return out
}

// The bits a subtitle's flags are stored in.
const (
	flagHI uint8 = 1 << iota
	flagForced
)

func flagsOf(b uint8) language.Flags {
	return language.Flags{HI: b&flagHI != 0, Forced: b&flagForced != 0}
}

func flagBits(f language.Flags) uint8 {
	var b uint8
	if f.HI {
		b |= flagHI
	}
	if f.Forced {
		b |= flagForced
	}
	return b
}
