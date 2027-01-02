package statedb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// library is a store the test reports titles to.
type library struct {
	*Store
	t *testing.T
}

func newLibrary(t *testing.T, sources ...string) library {
	t.Helper()
	l := library{newStore(t), t}
	now := time.Date(2026, 12, 27, 16, 0, 0, 0, time.UTC)
	l.now = func() time.Time { now = now.Add(time.Second); return now }
	for _, s := range sources {
		l.add(s)
	}
	return l
}

func (l library) exec(q string, args ...any) {
	l.t.Helper()
	if err := l.db.Save(l.t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, err := tx.ExecContext(ctx, q, args...)
		return err
	}); err != nil {
		l.t.Fatal(err)
	}
}

func (l library) texts(q string, args ...any) []string {
	l.t.Helper()
	var out []string
	if err := l.db.Read(l.t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) (err error) {
		out, err = sqlitestore.All(ctx, tx, func(r *sql.Rows) (string, error) { var s string; return s, r.Scan(&s) }, q, args...)
		return err
	}); err != nil {
		l.t.Fatal(err)
	}
	return out
}

func series(native string, tvdb uint64) mediasource.Root {
	r := mediasource.Root{Native: mediasource.NativeRef{ID: mediasource.NativeID(native), Kind: media.Episode}, Title: "Series " + native, External: media.ExternalIDs{TVDB: tvdb}, Scheme: media.TVDB}
	if tvdb == 0 {
		r.Scheme, r.Unidentified = media.None, mediasource.ReasonNoID
	}
	return r
}

func film(native string, tmdb uint64) mediasource.Root {
	return mediasource.Root{Native: mediasource.NativeRef{ID: mediasource.NativeID(native), Kind: media.Movie}, Title: "Film " + native, External: media.ExternalIDs{TMDB: tmdb}, Scheme: media.TMDB}
}

// ep is the source's entry native, episode e of season 1, in the file of the
// same number at path.
func ep(native string, e int, path string) mediasource.Item {
	n := media.Numbering{Scheme: media.TVDB, Season: 1, Episode: e}
	it := mediasource.Item{Native: mediasource.NativeID(native), Title: "Episode " + native, VideoPath: path, Numbering: n, SeriesNumbering: n}
	if path != "" {
		it.Variant, it.ReleaseName = mediasource.NativeID("f"+native), filepath.Base(path)
	}
	return it
}

func (l library) report(src string, root mediasource.Root, items ...mediasource.Item) bool {
	l.t.Helper()
	if root.Scheme == media.None {
		for i := range items {
			items[i].Numbering = media.Numbering{}
		}
	}
	changed, err := l.Store.report(l.t.Context(), media.SourceID(src), 0, &root, items, 0, nil)
	if err != nil {
		l.t.Fatalf("report %s of %s: %v", root.Native.ID, src, err)
	}
	return changed
}

// made puts a lock, a try, a wait and a subtitle of ours on the episode at
// path, all named by what they were made for.
func (l library) made(name string, e int, path string) {
	l.t.Helper()
	mark := fmt.Sprintf("%s-%d", name, e)
	l.exec("insert into locks values(?, 1, ?, ?, 0, 0, '')", name, e, mark)
	l.exec("insert into history(at, kind, site, target, variant, state, facts, release) values(0, 1, 's', 'en', 0, 3, '{}', ?)", mark)
	l.exec("insert into history_episodes select ?, 1, ?, max(id) from history", name, e)
	l.exec("insert into waits values(?, 1, ?, ?, 'en', 1, 0)", name, e, mark)
	if path != "" {
		l.exec("insert into subtitles(folder, name, video, language, flags, target, variant, sum, size, modified, choice, timing, saved_at, turn, release) values(?, ?, ?, 'en', 0, 'en', 0, x'', 0, 0, '{}', x'', 0, 1, ?)",
			filepath.Dir(path), stemOf(path)+".en.srt", path, mark)
	}
}

func stemOf(path string) string { b := filepath.Base(path); return b[:len(b)-len(filepath.Ext(b))] }

// where are the places of what made made, by its name.
func (l library) where() map[string]string {
	l.t.Helper()
	out := map[string]string{}
	const place = " || ' ' || name || ' ' || season || 'x' || episode"
	for what, q := range map[string]string{
		"lock":  "select target" + place + " from locks",
		"try":   "select h.release || ' ' || e.name || ' ' || e.season || 'x' || e.episode from history_episodes e join history h on h.id = e.try",
		"wait":  "select site" + place + " from waits",
		"ours":  "select release || ' ' || folder || '/' || name || ' of ' || video from subtitles",
		"entry": "select e.native || ' ' || coalesce(t.name, 'none') || ' ' || e.season || 'x' || e.episode || ' ' || coalesce(v.path, '') from entries e join titles t on t.id = e.title left join videos v on v.id = e.video",
	} {
		for _, s := range l.texts(q) {
			var mark, rest string
			for i := range s {
				if s[i] == ' ' {
					mark, rest = s[:i], s[i+1:]
					break
				}
			}
			out[what+" "+mark] = rest
		}
	}
	return out
}

func (l library) want(what map[string]string) {
	l.t.Helper()
	got := l.where()
	for _, k := range slices.Sorted(maps.Keys(what)) {
		if got[k] != what[k] {
			l.t.Errorf("%s is at %q, want %q", k, got[k], what[k])
		}
	}
	if left := l.texts("select name from locks where name like '~%' union all select name from history_episodes where name like '~%' union all select name from waits where name like '~%' union all select video from subtitles where video like '~%' or folder like '~%' union all select name from plan_episodes where name like '~%'"); len(left) > 0 {
		l.t.Errorf("left aside: %q", left)
	}
}

// moved is what follows an episode from its old place to a new one.
func moved(mark, place string) map[string]string {
	return map[string]string{"lock " + mark: place, "try " + mark: place, "wait " + mark: place}
}

func together(ms ...map[string]string) map[string]string {
	out := map[string]string{}
	for _, m := range ms {
		maps.Copy(out, m)
	}
	return out
}

const a, b, c = "/tv/X/a.mkv", "/tv/X/b.mkv", "/tv/X/c.mkv"

func TestReport(t *testing.T) {
	x := series("x", 1)
	start := func(t *testing.T, sources ...string) library {
		l := newLibrary(t, append([]string{"sonarr"}, sources...)...)
		l.report("sonarr", x, ep("1", 1, a), ep("2", 2, b))
		l.made("tvdb-1", 1, a)
		l.made("tvdb-1", 2, b)
		return l
	}
	first, second := "tvdb-1-1", "tvdb-1-2"
	t.Run("the same again writes nothing", func(t *testing.T) {
		l := start(t)
		if l.report("sonarr", x, ep("2", 2, b), ep("1", 1, a)) {
			t.Error("an unchanged report is stored again")
		}
	})
	t.Run("two episodes trade numbers", func(t *testing.T) {
		l := start(t)
		l.report("sonarr", x, ep("1", 2, a), ep("2", 1, b))
		l.want(together(moved(first, "tvdb-1 1x2"), moved(second, "tvdb-1 1x1"), map[string]string{"ours " + first: "/tv/X/a.en.srt of " + a}))
	})
	t.Run("a chain, with the files renamed into each other's names", func(t *testing.T) {
		l := start(t)
		l.report("sonarr", x, ep("1", 2, b), ep("2", 3, c))
		l.want(together(moved(first, "tvdb-1 1x2"), moved(second, "tvdb-1 1x3"), map[string]string{
			"ours " + first: "/tv/X/b.en.srt of " + b, "ours " + second: "/tv/X/c.en.srt of " + c,
		}))
	})
	t.Run("a chain of three, with a file at every old name", func(t *testing.T) {
		const d = "/tv/X/d.mkv"
		l := start(t)
		l.there = func(context.Context, string) bool { return true }
		l.report("sonarr", x, ep("1", 1, a), ep("2", 2, b), ep("3", 3, c))
		l.report("sonarr", x, ep("1", 1, b), ep("2", 2, c), ep("3", 3, d))
		l.want(together(moved(first, "tvdb-1 1x1"), moved(second, "tvdb-1 1x2"), map[string]string{
			"ours " + first: "/tv/X/b.en.srt of " + b, "ours " + second: "/tv/X/c.en.srt of " + c,
		}))
	})
	t.Run("into a place with a lock nobody leaves", func(t *testing.T) {
		l := start(t)
		l.made("tvdb-1", 3, "")
		l.report("sonarr", x, ep("1", 2, a), ep("2", 3, b))
		l.want(together(moved(first, "tvdb-1 1x1"), moved(second, "tvdb-1 1x2"), moved("tvdb-1-3", "tvdb-1 1x3")))
	})
	t.Run("the number corrected", func(t *testing.T) {
		l := start(t)
		l.report("sonarr", series("x", 2), ep("1", 1, a), ep("2", 2, b))
		l.want(together(moved(first, "tvdb-2 1x1"), moved(second, "tvdb-2 1x2")))
	})
	t.Run("the number lost, and another one later", func(t *testing.T) {
		l := start(t)
		l.report("sonarr", series("x", 0), ep("1", 1, a), ep("2", 2, b))
		l.want(together(moved(first, "tvdb-1 1x1"), map[string]string{"entry 1": "none -1x-1 " + a}))
		l.report("sonarr", series("x", 0), ep("1", 1, c), ep("2", 2, b))
		l.report("sonarr", series("x", 2), ep("1", 1, c), ep("2", 2, b))
		l.want(together(moved(first, "tvdb-2 1x1"), moved(second, "tvdb-2 1x2"), map[string]string{"ours " + first: "/tv/X/c.en.srt of " + c}))
	})
	t.Run("an episode without a place leaves what another one brought there", func(t *testing.T) {
		l := newLibrary(t, "sonarr")
		l.report("sonarr", x, ep("1", 1, a), ep("2", 2, b))
		l.made("tvdb-1", 2, b)
		lost := ep("1", 1, a)
		lost.Numbering, lost.Unidentified = media.Numbering{}, mediasource.ReasonOrderUnknown
		l.report("sonarr", x, lost, ep("2", 1, b))
		l.want(moved(second, "tvdb-1 1x1"))
		l.report("sonarr", x, ep("1", 5, a), ep("2", 1, b))
		l.want(moved(second, "tvdb-1 1x1"))
		l.report("sonarr", x, ep("1", 5, a), ep("2", 2, b))
		l.want(moved(second, "tvdb-1 1x2"))
	})
	t.Run("the number corrected while an episode has no place", func(t *testing.T) {
		l := start(t)
		lost := ep("1", 1, a)
		lost.Numbering, lost.Unidentified = media.Numbering{}, mediasource.ReasonOrderUnknown
		l.report("sonarr", x, lost, ep("2", 2, b))
		l.report("sonarr", series("x", 2), lost, ep("2", 2, b))
		l.want(together(moved(first, "tvdb-2 1x1"), moved(second, "tvdb-2 1x2")))
		l.report("sonarr", series("x", 2), ep("1", 4, a), ep("2", 2, b))
		l.want(moved(first, "tvdb-2 1x4"))
	})
	t.Run("two files of an episode go to its new place", func(t *testing.T) {
		l := newLibrary(t, "sonarr")
		second := func(e int) mediasource.Item { it := ep("1", e, b); it.Variant = "other"; return it }
		l.report("sonarr", x, ep("1", 1, a), second(1))
		l.made("tvdb-1", 1, a)
		l.report("sonarr", x, ep("1", 2, a), second(2))
		l.want(moved(first, "tvdb-1 1x2"))
	})
	t.Run("a chain of files whose last name is taken", func(t *testing.T) {
		l := newLibrary(t, "sonarr")
		l.report("sonarr", x, ep("1", 1, a), ep("2", 2, b), ep("3", 3, c))
		for i, path := range []string{a, b, c} {
			l.made("tvdb-1", i+1, path)
		}
		l.report("sonarr", x, ep("1", 1, a), ep("2", 2, b))
		l.report("sonarr", x, ep("1", 1, b), ep("2", 2, c))
		l.want(map[string]string{
			"ours " + first: "/tv/X/a.en.srt of " + a, "ours " + second: "/tv/X/b.en.srt of " + b, "ours tvdb-1-3": "/tv/X/c.en.srt of " + c,
			"entry 1": "tvdb-1 1x1 " + b, "entry 2": "tvdb-1 1x2 " + c,
		})
	})
	t.Run("two files under one new name", func(t *testing.T) {
		l := start(t)
		l.report("sonarr", x, ep("1", 1, c), ep("2", 2, c))
		l.want(map[string]string{"entry 1": "tvdb-1 1x1 " + c, "entry 2": "tvdb-1 1x2 " + c, "ours " + first: "/tv/X/a.en.srt of " + a})
	})
	t.Run("a film known by its IMDb number gets its TMDB number", func(t *testing.T) {
		l := newLibrary(t, "radarr")
		f := film("f", 0)
		f.External, f.Scheme = media.ExternalIDs{IMDb: 111161}, media.IMDb
		file := mediasource.Item{Native: "f", VideoPath: "/films/F.mkv", Variant: "1"}
		l.report("radarr", f, file)
		l.exec("insert into locks values('tt0111161', -1, -1, 'en', 0, 0, '')")
		f.External, f.Scheme = media.ExternalIDs{IMDb: 111161, TMDB: 278}, media.TMDB
		l.report("radarr", f, file)
		if got := l.locks(); !slices.Equal(got, []string{"tmdb-278 -1x-1 en"}) {
			t.Errorf("locks %q, want it under the new number", got)
		}
	})
	t.Run("the order unknown, and another one later", func(t *testing.T) {
		l := start(t)
		l.recount(policyOf(t, "en"))
		lost := ep("1", 1, a)
		lost.Numbering, lost.Unidentified = media.Numbering{}, mediasource.ReasonOrderUnknown
		l.report("sonarr", x, lost, ep("2", 2, b))
		l.want(together(moved(first, "tvdb-1 1x1"), map[string]string{"entry 1": "tvdb-1 -1x-1 " + a}))
		if rows, err := l.Copies(t.Context(), key(t, "tvdb-1", 1)); len(rows) > 0 || err != nil {
			t.Errorf("the episode is still listed at its old number: %+v, %v", rows, err)
		}
		if err := l.BeginDeliver(t.Context(), a, l.delivery(a, "a.fr.srt", 1, key(t, "tvdb-1", 1))); err == nil {
			t.Error("a subtitle for the old number is taken")
		}
		l.report("sonarr", x, ep("1", 5, a), ep("2", 2, b))
		l.want(moved(first, "tvdb-1 1x5"))
	})
	t.Run("another source still has the number", func(t *testing.T) {
		l := start(t, "anime")
		l.report("anime", series("y", 1), ep("9", 1, a))
		l.report("sonarr", series("x", 2), ep("1", 1, a), ep("2", 2, b))
		l.want(together(moved(first, "tvdb-1 1x1"), moved(second, "tvdb-2 1x2")))
	})
	t.Run("another title of the source took the number before this one left it", func(t *testing.T) {
		l := start(t)
		l.report("sonarr", series("y", 1), ep("8", 1, "/tv/Y/1.mkv"))
		l.report("sonarr", series("x", 2), ep("1", 1, a), ep("2", 2, b))
		l.want(moved(first, "tvdb-2 1x1"))
	})
	t.Run("a title that had the number first keeps what was made", func(t *testing.T) {
		l := newLibrary(t, "sonarr")
		l.report("sonarr", series("y", 1), ep("8", 1, "/tv/Y/1.mkv"))
		l.made("tvdb-1", 1, "")
		l.report("sonarr", x, ep("1", 1, a))
		l.report("sonarr", series("x", 2), ep("1", 1, a))
		l.want(moved(first, "tvdb-1 1x1"))
	})
	t.Run("a title without its number keeps its place against a later one", func(t *testing.T) {
		l := start(t)
		l.report("sonarr", series("y", 1), ep("8", 1, "/tv/Y/1.mkv"))
		l.report("sonarr", series("x", 0), ep("1", 1, a), ep("2", 2, b))
		l.report("sonarr", series("y", 7), ep("8", 1, "/tv/Y/1.mkv"))
		l.want(moved(first, "tvdb-1 1x1"))
		l.report("sonarr", x, ep("1", 4, a), ep("2", 2, b))
		l.want(moved(first, "tvdb-1 1x4"))
	})
	t.Run("another install that gives an old number to another file", func(t *testing.T) {
		l := start(t)
		if other, err := l.ConfirmScope(t.Context(), "sonarr", 0, ""); err != nil || other {
			t.Fatalf("no install was known: %v, %v", other, err)
		}
		l.exec("update sources set cursor = x'01', proof = 'i'")
		if other, err := l.ConfirmScope(t.Context(), "sonarr", 0, "j"); err != nil || !other {
			t.Fatalf("another install: %v, %v", other, err)
		}
		n := ep("1", 2, c)
		l.report("sonarr", x, n)
		l.want(together(moved(first, "tvdb-1 1x1"), map[string]string{"ours " + first: "/tv/X/a.en.srt of " + a}))
	})
	t.Run("another file at another path", func(t *testing.T) {
		l := start(t)
		n := ep("1", 1, c)
		n.Variant = "f99"
		l.report("sonarr", x, n, ep("2", 2, b))
		l.want(together(moved(first, "tvdb-1 1x1"), map[string]string{"ours " + first: "/tv/X/a.en.srt of " + a, "entry 1": "tvdb-1 1x1 " + c}))
	})
	t.Run("a file two sources list, renamed by one", func(t *testing.T) {
		l := start(t, "anime")
		l.report("anime", series("y", 1), ep("9", 1, a))
		l.report("sonarr", x, ep("1", 1, c), ep("2", 2, b))
		l.want(map[string]string{"ours " + first: "/tv/X/a.en.srt of " + a, "entry 9": "tvdb-1 1x1 " + a, "entry 1": "tvdb-1 1x1 " + c})
		l.report("anime", series("y", 1), ep("9", 1, c))
		l.want(map[string]string{"ours " + first: "/tv/X/c.en.srt of " + c})
	})
	t.Run("an episode gone", func(t *testing.T) {
		l := start(t)
		l.report("sonarr", x, ep("2", 2, b))
		l.want(together(moved(first, "tvdb-1 1x1"), map[string]string{"entry 1": ""}))
		if got := l.texts("select path from videos"); !slices.Equal(got, []string{b}) {
			t.Errorf("videos %q, want the one still listed", got)
		}
	})
	t.Run("only what changed waits for an order that cannot be read", func(t *testing.T) {
		waiting := func(l library, step string, want ...string) {
			t.Helper()
			if got := l.texts("select native from entries where waits = 1 order by native"); !slices.Equal(got, want) {
				t.Errorf("%s: %q wait, want %q", step, got, want)
			}
		}
		p := x
		p.Outcome = mediasource.Outcome{Preserved: true}
		for _, c := range []struct {
			name string
			now  []mediasource.Item
			want []string
		}{
			{"nothing changed", []mediasource.Item{ep("1", 1, a), ep("2", 2, b)}, nil},
			{"a new episode", []mediasource.Item{ep("1", 1, a), ep("2", 2, b), ep("3", 3, c)}, nil},
			{"renumbered", []mediasource.Item{ep("1", 1, a), ep("2", 3, b)}, []string{"2"}},
			{"another file", []mediasource.Item{ep("1", 1, c), ep("2", 2, b)}, []string{"1"}},
			{"gone", []mediasource.Item{ep("2", 2, b)}, []string{"1"}},
		} {
			l := start(t)
			l.report("sonarr", p, c.now...)
			waiting(l, c.name, c.want...)
			work, err := l.NextWork(t.Context(), 100)
			l.must(errors.Join(err, l.AckWork(t.Context(), work)))
			if changed, err := l.Store.report(t.Context(), "sonarr", 0, &p, c.now, Import, nil); err != nil || changed {
				t.Errorf("%s: the same report again is a change: %v, %v", c.name, changed, err)
			}
			if again, err := l.NextWork(t.Context(), 100); err != nil || len(again) != 0 {
				t.Errorf("%s: the same report again has %+v searched, %v", c.name, again, err)
			}
			l.report("sonarr", p, ep("1", 1, a), ep("2", 2, b))
			waiting(l, c.name+", then back")
			l.report("sonarr", p, c.now...)
			l.report("sonarr", x, ep("1", 1, a), ep("2", 2, b))
			waiting(l, c.name+", then read whole")
		}
		l := start(t)
		p.Order = mediasource.Order{ID: "dvd"}
		l.report("sonarr", p, ep("1", 1, a), ep("2", 2, b))
		waiting(l, "another order", "1", "2")

		l = start(t)
		p = series("x", 7)
		p.Outcome = mediasource.Outcome{Preserved: true}
		l.report("sonarr", p, ep("1", 1, a), ep("2", 2, b))
		waiting(l, "another public number", "1", "2")

		l = start(t)
		p = x
		p.Outcome = mediasource.Outcome{Excluded: true}
		l.report("sonarr", p, ep("1", 1, a), ep("2", 3, b))
		waiting(l, "renumbered in a series a tag leaves out", "2")

		l = start(t)
		nowhere := ep("2", 2, b)
		nowhere.Numbering, nowhere.Unidentified = media.Numbering{}, mediasource.ReasonNotInCatalogue
		l.report("sonarr", x, ep("1", 1, a), nowhere)
		p.Outcome = mediasource.Outcome{Preserved: true}
		l.report("sonarr", p, ep("1", 1, a), nowhere)
		waiting(l, "one nobody could place before either")

		l = start(t, "tv")
		p = series("y", 1)
		l.report("tv", p, ep("9", 1, a))
		p.Outcome = mediasource.Outcome{Preserved: true}
		l.report("tv", p, ep("9", 2, a))
		if it, _, _, err := l.Item(t.Context(), l.video(a), key(t, "tvdb-1", 1)); err != nil || !it.Waits {
			t.Errorf("another source renumbered the file, but it does not wait: %v", err)
		}
	})
	t.Run("an order that cannot be read keeps the record", func(t *testing.T) {
		l := start(t)
		p := x
		p.Outcome = mediasource.Outcome{Preserved: true}
		l.report("sonarr", p, ep("1", 7, c))
		l.want(together(moved(first, "tvdb-1 1x1"), map[string]string{"entry 1": "tvdb-1 1x1 " + a}))
		if !l.report("sonarr", x, ep("1", 1, a), ep("2", 2, b)) {
			t.Error("the first whole report after it is not stored")
		}
	})
}

// TestReportOfANewInstall: behind the address stands a new install, whose small
// numbers mean other films. Nothing goes along with them.
func TestReportOfANewInstall(t *testing.T) {
	l := newLibrary(t, "radarr")
	one := mediasource.Item{Native: "1", Variant: "f1", VideoPath: "/m/a.mkv"}
	l.report("radarr", film("1", 603), one)
	l.exec("insert into locks values('tmdb-603', -1, -1, 'mine', 0, 0, '')")
	l.exec("insert into subtitles(folder, name, video, language, flags, target, variant, sum, size, modified, choice, timing, saved_at, turn, release) values('/m', 'a.en.srt', '/m/a.mkv', 'en', 0, 'en', 0, x'', 0, 0, '{}', x'', 0, 1, 'mine')")
	one.VideoPath = "/m/z.mkv"
	l.report("radarr", film("1", 700), one)
	l.want(map[string]string{"lock mine": "tmdb-603 -1x-1", "ours mine": "/m/a.en.srt of /m/a.mkv", "entry 1": "tmdb-700 -1x-1 /m/z.mkv"})
}

// TestLockThatWaits: the lock of an episode nobody can place waits where it was, through
// what is found out about its video and other rules. Who stands there next has it.
func TestLockThatWaits(t *testing.T) {
	ctx := t.Context()
	x, unplaced := series("x", 1), series("x", 0)
	std := language.Standard
	start := func(t *testing.T) library {
		l := writing(t)
		id := l.video(a)
		l.must(errors.Join(l.PutEmbedded(ctx, id, VideoProbe{Stamp: stamp, Tracks: english}), l.PutExternal(ctx, id, nil), l.SetLock(ctx, id, tag("en"), std, true)))
		return l
	}
	locked := func(l library, path string, e int) bool {
		l.t.Helper()
		rows, err := l.Coverage(ctx, l.video(path), key(l.t, "tvdb-1", e))
		if err != nil || len(rows) == 0 {
			l.t.Fatalf("episode %d at %s: %+v, %v", e, path, rows, err)
		}
		return rows[0].Locked
	}
	t.Run("the number lost and found", func(t *testing.T) {
		l := start(t)
		id := l.video(a)
		l.report("sonarr", unplaced, ep("1", 1, a), ep("2", 2, b))
		k := key(t, "tvdb-1", 1)
		rows, err := l.Copies(ctx, k)
		_, titled, rerr := l.Root(ctx, k.Root())
		in, _, ierr := l.Instance(ctx, id)
		if err := errors.Join(err, rerr, ierr); err != nil || len(rows)+len(in.Items) > 0 || titled {
			t.Errorf("without its number it is still %+v, %v, %+v, %v", rows, titled, in, err)
		}
		l.must(errors.Join(l.PutEmbedded(ctx, id, VideoProbe{Stamp: VideoStamp{Size: 9, MtimeNs: 9}}), l.PutExternal(ctx, id, nil)))
		l.recount(policyOf(t, "fr"))
		l.recount(policyOf(t, "en"))
		if got := l.locks(); !slices.Equal(got, []string{"tvdb-1 1x1 en"}) {
			t.Errorf("locks %q, want it to wait", got)
		}
		l.report("sonarr", x, ep("1", 1, a), ep("2", 2, b))
		if !locked(l, a, 1) {
			t.Error("the episode is back without its lock")
		}
	})
	t.Run("another episode takes the place", func(t *testing.T) {
		l := start(t)
		lost := ep("1", 1, a)
		lost.Numbering, lost.Unidentified = media.Numbering{}, mediasource.ReasonOrderUnknown
		l.report("sonarr", x, lost, ep("2", 2, b))
		l.report("sonarr", x, lost, ep("2", 2, b), ep("9", 1, c))
		if !locked(l, c, 1) {
			t.Error("the newcomer is not locked")
		}
		l.report("sonarr", x, ep("1", 5, a), ep("2", 2, b), ep("9", 1, c))
		if !locked(l, c, 1) || locked(l, a, 5) {
			t.Errorf("locks %q, want it with the one that stands there", l.locks())
		}
	})
	t.Run("a wrong number, taken back", func(t *testing.T) {
		l := newLibrary(t, "sonarr")
		l.report("sonarr", x, ep("1", 1, a))
		l.report("sonarr", series("y", 2), ep("2", 1, b))
		l.made("tvdb-1", 1, "")
		l.made("tvdb-2", 1, "")
		l.report("sonarr", series("y", 1), ep("2", 1, b))
		l.report("sonarr", series("y", 2), ep("2", 1, b))
		l.want(together(moved("tvdb-1-1", "tvdb-1 1x1"), moved("tvdb-2-1", "tvdb-2 1x1")))
	})
	t.Run("one episode of two in a file", func(t *testing.T) {
		l := newLibrary(t, "sonarr")
		l.recount(policyOf(t, "en"))
		second, own := ep("2", 2, a), ep("2", 2, b)
		second.Variant, own.Variant = "f1", "f9"
		l.report("sonarr", x, ep("1", 1, a), second)
		id := l.video(a)
		l.delivered(a, "a.en.srt", 1, key(t, "tvdb-1", 1), key(t, "tvdb-1", 2))
		lost := ep("1", 1, a)
		lost.Numbering, lost.Unidentified = media.Numbering{}, mediasource.ReasonOrderUnknown
		l.report("sonarr", x, lost, own)
		l.report("sonarr", x, ep("1", 1, a), own)
		if now := l.video(a); now != id {
			t.Errorf("the video is %d, it was %d", now, id)
		}
		if _, found, err := l.Baseline(ctx, id, "a.en.srt"); !found || err != nil {
			t.Errorf("its subtitle's text before our timing: %v, %v", found, err)
		}
		if rows, err := l.Coverage(ctx, id, key(t, "tvdb-1", 1)); err != nil || len(rows) != 1 || rows[0].Coverage != Exact {
			t.Errorf("the episode has %+v, %v; want our subtitle", rows, err)
		}
	})
}
