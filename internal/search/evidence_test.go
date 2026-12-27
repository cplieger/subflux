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
	inRig(t, "close_varieties: true\ndefault: [{tag: nb}, {tag: pt-BR}]", func(t *testing.T, r *rig) {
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
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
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
			inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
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
	for _, answer := range []string{"hi", "forced"} {
		var rows [2][]string
		for i, order := range []string{"[standard, hi, forced]", "[forced, hi, standard]"} {
			t.Run(answer+" "+order, func(t *testing.T) {
				inRig(t, "default: [{tag: en, variants: "+order+"}]", func(t *testing.T, r *rig) {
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
	inRig(t, "default: [{tag: en}, {tag: fr}]", func(t *testing.T, r *rig) {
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
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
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
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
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
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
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

// TestNewEpisodeAskedAgain: a site with nothing for a new episode is asked
// again by itself after 6 hours, then daily for three weeks after the air
// date, then at the old item's pace, and the first subtitle it has ends that.
func TestNewEpisodeAskedAgain(t *testing.T) {
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
		p := r.provider("p", "en")
		item := episode(1)
		item.AirDate = time.Now().UTC().Format(time.DateOnly)
		aired, _ := time.Parse(time.DateOnly, item.AirDate)
		r.enqueue(statedb.Scan, r.seed(show, nil, item)...)
		var asked []time.Duration
		p.onSearch = func(context.Context) error {
			asked = append(asked, time.Since(aired).Round(time.Hour))
			return nil
		}
		stop := r.drain(r.engine())
		time.Sleep(60 * 24 * time.Hour)
		_ = stop()
		if len(asked) < 22 || len(asked) > 24 {
			t.Fatalf("asked %d times in 60 days, want about once a day for 21 days and once after", len(asked))
		}
		if first := asked[1] - asked[0]; first < 6*time.Hour || first > 7*time.Hour {
			t.Errorf("asked again after %v, want 6 hours", first)
		}
		if day := asked[10] - asked[9]; day < 24*time.Hour || day > 25*time.Hour {
			t.Errorf("asked again after %v, want a day", day)
		}
	})
}

// TestNewItem: what counts as new, by the air date, else by the video file.
func TestNewItem(t *testing.T) {
	day := 24 * time.Hour
	for _, c := range []struct {
		name string
		air  time.Duration // before now, no date when zero
		file time.Duration // before now
		want time.Duration
	}{
		{name: "aired yesterday", air: day, file: 90 * day, want: search.NewInitial},
		{name: "aired a month ago, its file new", air: 30 * day, file: day, want: search.NoResultInitial},
		{name: "no air date, its file new", file: day, want: search.NewInitial},
		{name: "no air date, its file old", file: 30 * day, want: search.NoResultInitial},
		{name: "no air date, its file from the future", file: -30 * day, want: search.NoResultInitial},
	} {
		t.Run(c.name, func(t *testing.T) {
			inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
				r.provider("p", "en")
				item := episode(1)
				if c.air != 0 {
					item.AirDate = time.Now().UTC().Add(-c.air).Format(time.DateOnly)
				}
				inst := r.seed(show, nil, item)[0]
				at := time.Now().Add(-c.file)
				if err := os.Chtimes(filepath.Join(r.dir, item.VideoPath), at, at); err != nil {
					t.Fatal(err)
				}
				asked := time.Now().Add(time.Hour) // pick asks an hour from now
				r.pick(inst, statedb.Scan)
				rows := r.noResults(show, 1)
				if len(rows) != 1 || rows[0].Next.Sub(asked) != c.want {
					t.Errorf("rows %+v from %v, want one of %v", rows, asked, c.want)
				}
			})
		})
	}
}

// TestNewEpisodeNotStoppedBySeason: three episodes with nothing keep an old
// one of their season from being asked for, never a new one.
func TestNewEpisodeNotStoppedBySeason(t *testing.T) {
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
		p := r.provider("p", "en")
		fresh := episode(5)
		fresh.AirDate = time.Now().UTC().Format(time.DateOnly)
		insts := r.seed(show, nil, episode(1), episode(2), episode(3), episode(4), fresh)
		for _, inst := range insts {
			r.pick(inst, statedb.Scan)
		}
		if got := p.calls(); got != 4 {
			t.Errorf("%d searches, want the first three and the new one", got)
		}
	})
}

// TestNothingBetterBooksNothing: a site with nothing better than a held
// subtitle of a lesser fit is asked again by the next scan while the upgrade
// window lasts.
func TestNothingBetterBooksNothing(t *testing.T) {
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
		held := movieCand("en", func(c *provider.Candidate) { c.Release = "Dune.2021.720p.WEB-DL.x264-OTHER" })
		p := r.provider("p", "en").answer(nil, held).serve(held.Ref.Token(), nil, srtBytes)
		inst := r.seed(film, nil, movie())[0]
		r.script(alignedAs(t, timing.Verified))
		r.mustRun(inst, statedb.Scan)
		if subs := r.subtitles(inst); len(subs) != 1 {
			t.Fatalf("subtitles %q, want one held", subs)
		}
		for range 3 {
			time.Sleep(24 * time.Hour)
			r.mustRun(inst, statedb.Scan)
		}
		if rows := r.noResults(film, 0); len(rows) != 0 || p.calls() != 4 {
			t.Errorf("%d searches, rows %+v; want one a day and no row", p.calls(), rows)
		}
	})
}

func TestExpiredNoResultAsksAgain(t *testing.T) {
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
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
