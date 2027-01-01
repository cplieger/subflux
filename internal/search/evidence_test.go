package search_test

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/cplieger/go/keyenc"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/timing"
)

// rowTags are the target tags of rows naming key and id.
func rowTags(rows []statedb.NoResult, key media.Key, id string) []string {
	var out []string
	for _, r := range rows {
		if r.Key == key && r.Provider == id {
			out = append(out, r.Tag.String())
		}
	}
	slices.Sort(out)
	return out
}

func TestNoResultTagIsTarget(t *testing.T) {
	t.Parallel()
	inRig(t, "close nb pt-BR", func(t *testing.T, r *rig) {
		maps := r.provider("maps", "no", "pt-PT")
		items := []mediasource.Item{episode(1), episode(2), episode(3), episode(4)}
		insts := make([]statedb.InstanceID, len(items))
		for i := range items {
			insts[i] = r.seed(show, nil, items[i])[0]
		}
		for i := range 3 {
			r.pick(insts[i], statedb.Scan)
			if got := maps.lastQuery().Langs; !slices.Equal(got, []language.Tag{mustTag("no"), mustTag("pt-PT")}) {
				t.Errorf("episode %d asked %v, want the map's [no pt-PT]", i+1, got)
			}
		}
		rows := r.noResults(show, 1)
		for i := range 3 {
			if got := rowTags(rows, keyOf(t, show, items[i]), "maps"); !slices.Equal(got, []string{"nb", "pt-BR"}) {
				t.Errorf("episode %d's rows are under %v, want the targets [nb pt-BR]", i+1, got)
			}
		}
		calls := maps.calls()
		r.pick(insts[0], statedb.Scan)
		if maps.calls() != calls {
			t.Error("the next scan of episode 1 asked the provider its rows hold off")
		}
		r.pick(insts[3], statedb.Scan)
		if maps.calls() != calls {
			t.Error("episode 4 asked the provider three other episodes' rows hold off (the season stop)")
		}
		r.pick(insts[3], statedb.Item)
		if maps.calls() != calls+1 {
			t.Error("a user's run of episode 4 skipped the provider")
		}
	})
}

func TestOneProviderEmptyOthersStillAsked(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		empty := r.provider("empty", "en")
		other := r.provider("other", "en").answer(nil, cand(1, "en"))
		one := r.seed(show, nil, episode(1))[0]
		two := r.seed(show, nil, episode(2))[0]
		r.pick(one, statedb.Scan)
		r.pick(two, statedb.Scan)
		if empty.calls() != 2 || other.calls() != 2 {
			t.Errorf("calls empty %d, other %d over two episodes; want each asked for each", empty.calls(), other.calls())
		}
		r.pick(one, statedb.Scan)
		if empty.calls() != 2 || other.calls() != 3 {
			t.Errorf("rescanning episode 1: calls empty %d, other %d; want only the empty provider held off", empty.calls(), other.calls())
		}
	})
}

// attemptKey is a candidate's attempt key: its provider and ref token.
func attemptKey(id provider.ProviderID, c *provider.Candidate) [32]byte {
	return sha256.Sum256([]byte(keyenc.Join(string(id), c.Ref.Token())))
}

func TestTriedOnlyAnswerBacksOff(t *testing.T) {
	t.Parallel()
	cases := []struct {
		edit  func(*provider.Candidate)
		name  string
		tried bool
	}{
		{name: "already tried", tried: true},
		{name: "conflicting", edit: func(c *provider.Candidate) { c.Release = "Dune.2021.HDCAM.x264-GRP" }},
		{name: "below the minimum fit", edit: func(c *provider.Candidate) { c.Release = "Dune.2021.720p.HDTV.x264-OTHER" }},
		{name: "manual only", edit: func(c *provider.Candidate) { c.Unconfirmed = true }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			inRig(t, "en", func(t *testing.T, r *rig) {
				r.cfg.MinFit = rank.SameSource
				offered := movieCand("en")
				if c.edit != nil {
					c.edit(&offered)
				}
				r.provider("p", "en").answer(nil, offered)
				item := movie()
				inst := r.seed(film, nil, item)[0]
				key := keyOf(t, film, item)
				if c.tried {
					err := r.db.RecordAttempts(t.Context(), []statedb.Download{{
						At: time.Now(), Target: mustTag("en"), Variant: language.Standard, Items: []media.Key{key},
						Inst: inst, Run: statedb.RunID{2}, Attempt: 1, Candidate: attemptKey("p", &offered), Refusal: "different_cut",
					}})
					if err != nil {
						t.Fatal(err)
					}
				}
				got := r.pick(inst, statedb.Scan)
				if p := pickOf(t, got, "en", language.Standard); len(p.Ranked) != 0 {
					t.Errorf("ranked %v, want nothing usable", releases(p))
				}
				if rows := rowTags(r.noResults(film, 0), key, "p"); !slices.Equal(rows, []string{"en"}) {
					t.Errorf("rows %v, want one en row", rows)
				}
			})
		})
	}
}

func TestNoResultVariantOrderFree(t *testing.T) {
	t.Parallel()
	for _, answer := range []string{"hi", "forced"} {
		var rows [2][]string
		for i, order := range []string{"standard,hi,forced", "forced,hi,standard"} {
			t.Run(answer+" "+order, func(t *testing.T) {
				inRig(t, "en:"+order, func(t *testing.T, r *rig) {
					c := cand(1, "en", func(c *provider.Candidate) {
						c.Flags = language.Flags{HI: answer == "hi", Forced: answer == "forced"}
					})
					r.provider("p", "en").answer(nil, c)
					item := episode(1)
					r.pick(r.seed(show, nil, item)[0], statedb.Scan)
					rows[i] = rowTags(r.noResults(show, 1), keyOf(t, show, item), "p")
				})
			})
		}
		if !slices.Equal(rows[0], rows[1]) || len(rows[0]) != 0 {
			t.Errorf("an %s-only answer booked %v and %v under the two variant orders, want no row under either", answer, rows[0], rows[1])
		}
	}
}

func TestNoResultBookedOnlyForAskedEmpty(t *testing.T) {
	t.Parallel()
	inRig(t, "en fr", func(t *testing.T, r *rig) {
		r.provider("english", "en")
		r.provider("french", "fr").answer(nil, cand(1, "fr"))
		item := episode(1)
		r.pick(r.seed(show, nil, item)[0], statedb.Scan)
		rows := r.noResults(show, 1)
		key := keyOf(t, show, item)
		if got := rowTags(rows, key, "english"); !slices.Equal(got, []string{"en"}) {
			t.Errorf("the empty English provider booked %v, want only en, the target it was asked", got)
		}
		if got := rowTags(rows, key, "french"); len(got) != 0 {
			t.Errorf("the French provider, which answered a usable candidate, booked %v", got)
		}
	})
}

func TestPartialAnswerBooksNothing(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		r.provider("p", "en").
			answer(nil).
			answer(provider.Fail(provider.Transient, errtext.Say("page 2 failed")), cand(1, "en"))
		item := episode(1)
		inst := r.seed(show, nil, item)[0]
		key := keyOf(t, show, item)
		r.pick(inst, statedb.Item)
		before := r.noResults(show, 1)
		if len(before) != 1 {
			t.Fatalf("rows after an empty answer = %v, want one", before)
		}
		got := r.pick(inst, statedb.Item)
		if p := pickOf(t, got, "en", language.Standard); len(p.Ranked) != 1 {
			t.Errorf("a partial answer's candidates were not used: %v", releases(p))
		}
		after := r.noResults(show, 1)
		if len(after) != 1 || after[0].Count != before[0].Count || after[0].Key != key {
			t.Errorf("rows after a partial answer = %v, want %v unchanged", after, before)
		}
	})
}

func TestSkippedBooksNoEvidence(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		r.provider("skips", "en").answer(&provider.Skipped{Cause: errtext.Say("no IMDb id")})
		r.provider("answers", "en")
		item := episode(1)
		r.pick(r.seed(show, nil, item)[0], statedb.Scan)
		rows := r.noResults(show, 1)
		key := keyOf(t, show, item)
		if got := rowTags(rows, key, "skips"); len(got) != 0 {
			t.Errorf("a skipped search booked %v", got)
		}
		if got := rowTags(rows, key, "answers"); !slices.Equal(got, []string{"en"}) {
			t.Errorf("an empty answer booked %v, want en", got)
		}
	})
}

func TestNoResultBackOffDoubles(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		r.provider("p", "en")
		item := episode(1)
		inst := r.seed(show, nil, item)[0]
		var waits []time.Duration
		for range 3 {
			start := time.Now()
			r.pick(inst, statedb.Item)
			rows := r.noResults(show, 1)
			if len(rows) != 1 {
				t.Fatalf("rows = %v, want one", rows)
			}
			waits = append(waits, rows[0].Next.Sub(start.Add(time.Hour)))
		}
		want := []time.Duration{search.NoResultInitial, 2 * search.NoResultInitial, 4 * search.NoResultInitial}
		if !slices.Equal(waits, want) {
			t.Errorf("waits %v, want %v", waits, want)
		}
	})
}

// TestLongestWait: no site is left alone longer than the setting says, which counts at once
// for a wait booked under a longer one.
func TestLongestWait(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		const day = 24 * time.Hour
		p := r.provider("p", "en")
		inst := r.seed(show, nil, episode(1))[0]
		wait := func() time.Duration {
			t.Helper()
			start := time.Now()
			r.pick(inst, statedb.Item)
			rows := r.noResults(show, 1)
			if len(rows) != 1 {
				t.Fatalf("rows = %v, want one", rows)
			}
			return rows[0].Next.Sub(start.Add(time.Hour)) // pick goes an hour on first
		}
		r.cfg.LongestWaitDays = 10
		for i, want := range []time.Duration{7 * day, 10*day - time.Hour, 10*day - time.Hour} {
			if got := wait(); got != want {
				t.Errorf("wait %d = %v, want %v", i+1, got, want)
			}
		}
		asked := p.calls()
		r.cfg.LongestWaitDays = 7
		r.pick(inst, statedb.Scan)
		if p.calls() != asked+1 {
			t.Error("a wait of ten days still holds where seven is the longest")
		}
	})
}

// TestLongestWaitFreesASeason: episodes that wait longer than the setting now says stop no
// other of their season either.
func TestLongestWaitFreesASeason(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en")
		insts := r.seed(show, nil, episode(1), episode(2), episode(3), episode(4))
		until := time.Now().Add(80 * 24 * time.Hour)
		for n := 1; n <= 4; n++ {
			if err := r.db.PutNoResults(t.Context(), []statedb.NoResult{{Key: keyOf(t, show, episode(n)), Provider: "p", Tag: mustTag("en"), Count: 5, Next: until}}); err != nil {
				t.Fatal(err)
			}
		}
		r.pick(insts[0], statedb.Scan)
		if p.calls() != 0 {
			t.Fatal("a site that waits is asked")
		}
		r.cfg.LongestWaitDays = 7
		r.pick(insts[0], statedb.Scan)
		if p.calls() != 1 {
			t.Errorf("asked %d times under a wait of a week, want once", p.calls())
		}
	})
}

// newEpisode is episode n aired today.
func newEpisode(n int) mediasource.Item {
	item := episode(n)
	item.AirDate = time.Now().UTC().Format(time.DateOnly)
	return item
}

// TestNewEpisodeAskedAgain: with no scan to help, a site with nothing for a
// new episode is asked again after 6 hours, then daily for three weeks, and
// the wait after them is a week.
func TestNewEpisodeAskedAgain(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en")
		start := time.Now()
		var asked []time.Duration
		p.onSearch = func(context.Context) error {
			asked = append(asked, time.Since(start))
			return nil
		}
		r.enqueue(statedb.Scan, r.seed(show, nil, newEpisode(1))...)
		stop := r.drain(r.engine())
		time.Sleep(60 * day)
		_ = stop()
		if len(asked) < 22 || len(asked) > 25 {
			t.Fatalf("asked %d times in 60 days, want about once a day for 21 days and once after", len(asked))
		}
		for i := 1; i < len(asked); i++ {
			want := 23 * time.Hour
			if i == 1 {
				want = 6 * time.Hour
			}
			if gap := asked[i] - asked[i-1]; gap < want || gap > want+2*time.Minute {
				t.Errorf("ask %d came %v after the one before, want %v", i, gap, want)
			}
		}
		last := start.Add(asked[len(asked)-1])
		if rows := r.noResults(show, 1); len(rows) != 1 || rows[0].Next.Sub(last).Round(time.Minute) != 7*day {
			t.Errorf("rows %+v after the last ask at %v, want a week's wait", rows, last)
		}
	})
}

// TestNewEpisodeRepeatEnds: the first subtitle ends the repeats.
func TestNewEpisodeRepeatEnds(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en")
		inst := r.seed(show, nil, newEpisode(1))[0]
		r.script(alignedAs(t, timing.Verified))
		r.enqueue(statedb.Scan, inst)
		stop := r.drain(r.engine())
		time.Sleep(3 * time.Hour)
		p.answer(nil, cand(1, "en")).serve("ref-en-01", nil, srtBytes)
		time.Sleep(30 * day)
		_ = stop()
		if subs := r.subtitles(inst); len(subs) != 1 || p.calls() != 2 {
			t.Errorf("subtitles %q after %d searches, want one after two", subs, p.calls())
		}
	})
}

// TestNewEpisodeFailingSite: a site that fails is asked again after 6 hours,
// not at once and not only by the next scan.
func TestNewEpisodeFailingSite(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en").answer(&provider.Failure{Kind: provider.Transient, Msg: errtext.Say("down")})
		r.enqueue(statedb.Scan, r.seed(show, nil, newEpisode(1))...)
		stop := r.drain(r.engine())
		time.Sleep(23 * time.Hour)
		_ = stop()
		if p.calls() != 4 {
			t.Errorf("%d searches in 23 hours, want 4", p.calls())
		}
	})
}

// TestNewItem: what counts as new, by the air date, else by the video file.
func TestNewItem(t *testing.T) {
	t.Parallel()
	const soon, week = 6 * time.Hour, 7 * day
	for _, c := range []struct {
		name string
		film int           // a film of this year instead of an episode
		air  time.Duration // before now, no date when zero
		file time.Duration // before now
		want time.Duration
	}{
		{name: "aired yesterday", air: day, file: 90 * day, want: soon},
		{name: "aired a month ago, its file new", air: 30 * day, file: day, want: week},
		{name: "an air date months ahead, its file old", air: -200 * day, file: 90 * day, want: week},
		{name: "no air date, its file new", file: day, want: soon},
		{name: "no air date, its file old", file: 30 * day, want: week},
		{name: "no air date, its file from the future", file: -30 * day, want: week},
		{name: "a film of last year, its file new", film: 1999, file: day, want: soon},
		{name: "an old film copied today", film: 1990, file: day, want: week},
	} {
		t.Run(c.name, func(t *testing.T) {
			inRig(t, "en", func(t *testing.T, r *rig) {
				r.provider("p", "en")
				root, item, season := show, episode(1), uint16(1)
				if c.film != 0 {
					root, item, season = film, movie(), 0
					root.Year = c.film
				}
				if c.air != 0 {
					item.AirDate = time.Now().UTC().Add(-c.air).Format(time.DateOnly)
				}
				inst := r.seed(root, nil, item)[0]
				at := time.Now().Add(-c.file)
				if err := os.Chtimes(filepath.Join(r.dir, item.VideoPath), at, at); err != nil {
					t.Fatal(err)
				}
				asked := time.Now().Add(time.Hour) // pick asks an hour from now
				r.pick(inst, statedb.Scan)
				rows := r.noResults(root, season)
				if len(rows) != 1 || rows[0].Next.Sub(asked) != c.want {
					t.Errorf("rows %+v from %v, want one of %v", rows, asked, c.want)
				}
			})
		})
	}
}

// TestNewEpisodeOldWait: a week's wait booked before the episode counted as
// new, or by a clock set wrong, does not hold a site off.
func TestNewEpisodeOldWait(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en")
		item := newEpisode(1)
		inst := r.seed(show, nil, item)[0]
		row := statedb.NoResult{Key: keyOf(t, show, item), Provider: "p", Tag: mustTag("en"), Count: 1, Next: time.Now().Add(6 * day)}
		if err := r.db.PutNoResults(t.Context(), []statedb.NoResult{row}); err != nil {
			t.Fatal(err)
		}
		r.pick(inst, statedb.Scan)
		if p.calls() != 1 {
			t.Errorf("%d searches, want one", p.calls())
		}
	})
}

// TestNewEpisodeNotStoppedBySeason: three episodes with nothing keep an old
// one of their season from being asked for, never a new one.
func TestNewEpisodeNotStoppedBySeason(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en")
		insts := r.seed(show, nil, episode(1), episode(2), episode(3), episode(4), newEpisode(5))
		var calls []int
		for _, inst := range insts {
			r.pick(inst, statedb.Scan)
			calls = append(calls, p.calls())
		}
		if want := []int{1, 2, 3, 3, 4}; !slices.Equal(calls, want) {
			t.Errorf("searches after each episode %v, want %v", calls, want)
		}
	})
}

// TestBetterFitAskedDaily: while the upgrade window lasts, every site is
// asked once a day for a better fit, whatever it had before.
func TestBetterFitAskedDaily(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		held := movieCand("en", func(c *provider.Candidate) { c.Release = "Dune.2021.720p.WEB-DL.x264-OTHER" })
		r.provider("p", "en").answer(nil, held).serve(held.Ref.Token(), nil, srtBytes)
		empty := r.provider("q", "en")
		root := film
		root.Year = 1990
		inst := r.seed(root, nil, movie())[0]
		r.script(alignedAs(t, timing.Verified))
		r.mustRun(inst, statedb.Scan)
		if subs := r.subtitles(inst); len(subs) != 1 {
			t.Fatalf("subtitles %q, want one held", subs)
		}
		for range 10 {
			time.Sleep(day)
			r.mustRun(inst, statedb.Scan)
		}
		if got := empty.calls(); got != 7 {
			t.Errorf("%d searches of the site with nothing in 10 days, want the first and one a day for the 7 of the window", got)
		}
	})
}

func TestExpiredNoResultAsksAgain(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en")
		inst := r.seed(show, nil, episode(1))[0]
		r.pick(inst, statedb.Scan)
		r.pick(inst, statedb.Scan)
		if p.calls() != 1 {
			t.Fatalf("calls %d within the row's wait, want 1", p.calls())
		}
		time.Sleep(search.NoResultInitial)
		r.pick(inst, statedb.Scan)
		if rows := r.noResults(show, 1); p.calls() != 2 || len(rows) != 1 || rows[0].Count != 2 {
			t.Errorf("past the row's wait: %d calls, rows %v; want the provider asked again and the count at 2", p.calls(), rows)
		}
	})
}
