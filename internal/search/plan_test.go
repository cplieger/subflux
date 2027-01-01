package search_test

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/timing"
)

const day = 24 * time.Hour

// TestHITrackAsksNobody: a video with a subtitle for the deaf in the language
// is searched for only when the setting says that it does not count.
func TestHITrackAsksNobody(t *testing.T) {
	t.Parallel()
	for policy, want := range map[string]int{"en": 0, "en:standard,nohi": 1} {
		t.Run(policy, func(t *testing.T) {
			inRig(t, policy, func(t *testing.T, r *rig) {
				p := r.provider("p", "en")
				track := statedb.EmbeddedTrack{Tag: mustTag("en"), Codec: "subrip", Index: 2, Flags: language.Flags{HI: true}}
				inst := r.seed(film, []statedb.EmbeddedTrack{track}, movie())[0]
				r.pick(inst, statedb.Scan)
				if p.calls() != want {
					t.Errorf("%d searches, want %d", p.calls(), want)
				}
			})
		})
	}
}

// stem is episode n's video name less its extension.
func stem(n int) string { return episode(n).ReleaseName }

// The candidates' fits against episode 1's video, by their release names.
var (
	sameRelease = func(c *provider.Candidate) { c.Release = stem(1) }
	sameSource  = func(c *provider.Candidate) { c.Release = "Show.S01E01.1080p.WEB-DL.x264-OTHER" }
	otherFit    = func(c *provider.Candidate) { c.Release = "Show.S01E01.720p.HDTV.x264-OTHER" }
)

func withRef(token string) func(*provider.Candidate) {
	return func(c *provider.Candidate) { c.Ref = provider.NewRef(token) }
}

// unverified is a Provenance whose timing nothing verified, Method None
// when unreferenced.
func unverified(fit rank.Fit, unreferenced bool) statedb.Provenance {
	m := timing.MethodReference
	if unreferenced {
		m = timing.MethodNone
	}
	return statedb.Provenance{Provider: "p", Release: stem(1), Fit: fit, Timing: timing.Outcome{Verdict: timing.Unverified, Method: m}}
}

func verified(fit rank.Fit) statedb.Provenance {
	return statedb.Provenance{Provider: "p", Release: stem(1), Fit: fit, Timing: timing.Outcome{Verdict: timing.Verified, Method: timing.MethodReference}}
}

var textTrack = []statedb.EmbeddedTrack{{Codec: "srt", Index: 2, Tag: mustTag("ja")}}

// seedHeld seeds episode 1 with tracks and lands an English Standard file
// holding prov delivered at.
func (r *rig) seedHeld(tracks []statedb.EmbeddedTrack, prov statedb.Provenance, at time.Time) statedb.InstanceID {
	r.t.Helper()
	item := episode(1)
	inst := r.seed(show, tracks, item)[0]
	r.deliver(inst, keyOf(r.t, show, item), stem(1)+".en.srt", mustTag("en"), language.Flags{}, prov, language.Standard, at)
	return inst
}

func TestNoReferenceUnverifiedNotResearched(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en").answer(nil, cand(1, "en", sameRelease))
		inst := r.seedHeld(nil, unverified(rank.Other, true), time.Now())
		for _, cause := range []statedb.WorkCause{statedb.Scan, statedb.Import} {
			if got := r.pick(inst, cause); len(got) != 0 {
				t.Errorf("cause %d wants %+v, want nothing", cause, got)
			}
		}
		if p.calls() != 0 {
			t.Errorf("a scan and an import asked the provider %d times for a file no reference can verify", p.calls())
		}
		got := r.pick(inst, statedb.Item)
		if pk := pickOf(t, got, "en", language.Standard); !pk.Upgrade || len(pk.Ranked) != 1 {
			t.Errorf("a user's run picked %+v, want the same-release candidate over the held file", pk)
		}
	})
}

func TestNoReferenceUnverifiedUserSearchStrictOnly(t *testing.T) {
	t.Parallel()
	answer := []provider.Candidate{
		cand(1, "en", otherFit, withRef("equal")),
		cand(1, "en", sameSource, withRef("gain")),
		cand(1, "en", sameRelease, withRef("close")),
	}
	t.Run("no reference", func(t *testing.T) {
		inRig(t, "en", func(t *testing.T, r *rig) {
			r.provider("p", "en").answer(nil, answer...)
			inst := r.seedHeld(nil, unverified(rank.Other, true), time.Now())
			got := pickOf(t, r.pick(inst, statedb.Item), "en", language.Standard)
			if want := []string{stem(1), "Show.S01E01.1080p.WEB-DL.x264-OTHER"}; !slices.Equal(releases(got), want) {
				t.Errorf("ranked %v, want the same-release candidate then the strict gain, never the equal one", releases(got))
			}
		})
	})
	t.Run("a text reference", func(t *testing.T) {
		inRig(t, "en", func(t *testing.T, r *rig) {
			r.provider("p", "en").answer(nil, answer...)
			inst := r.seedHeld(textTrack, unverified(rank.Other, true), time.Now())
			got := pickOf(t, r.pick(inst, statedb.Scan), "en", language.Standard)
			if len(got.Ranked) != 3 {
				t.Errorf("with a reference track ranked %v, want every untried candidate", releases(got))
			}
		})
	})
}

func TestMachineTranslatedUpgradableAnyAge(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		r.provider("p", "en").answer(nil,
			cand(1, "en", otherFit, withRef("human")),
			cand(1, "en", otherFit, withRef("machine"), func(c *provider.Candidate) {
				c.MachineTranslated, c.Release = true, "Show.S01E01.720p.HDTV.x264-MT"
			}))
		prov := verified(rank.Other)
		prov.MachineTranslated = true
		inst := r.seedHeld(textTrack, prov, time.Now().Add(-400*day))
		got := pickOf(t, r.pick(inst, statedb.Scan), "en", language.Standard)
		if want := []string{"Show.S01E01.720p.HDTV.x264-OTHER"}; !got.Upgrade || !slices.Equal(releases(got), want) {
			t.Errorf("over a 400-day-old machine translation ranked %v, want only the equal human candidate", releases(got))
		}
	})
}

// TestUpgradesOff: with the switch off a scan replaces nothing it saved, and a search a
// person asks for still does.
func TestUpgradesOff(t *testing.T) {
	t.Parallel()
	machine := verified(rank.Other)
	machine.MachineTranslated = true
	for name, prov := range map[string]statedb.Provenance{"a better fit": verified(rank.Other), "a machine translation": machine, "timing unverified": unverified(rank.Other, false)} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			inRig(t, "en", func(t *testing.T, r *rig) {
				r.cfg.Upgrades = false
				p := r.provider("p", "en").answer(nil, cand(1, "en", sameRelease))
				inst := r.seedHeld(textTrack, prov, time.Now().Add(-day))
				if got := r.pick(inst, statedb.Scan); len(got) != 0 || p.calls() != 0 {
					t.Errorf("a scan wants %+v after %d calls, want nothing asked", got, p.calls())
				}
				if got := pickOf(t, r.pick(inst, statedb.Item), "en", language.Standard); !got.Upgrade || len(got.Ranked) != 1 {
					t.Errorf("a person's search: %+v, want the better one", got)
				}
			})
		})
	}
}

func TestUpgradeHumanTermPerSide(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		r.provider("p", "en").answer(nil,
			cand(1, "en", otherFit, withRef("equal machine"), func(c *provider.Candidate) { c.MachineTranslated = true }),
			cand(1, "en", sameSource, withRef("better machine"), func(c *provider.Candidate) { c.MachineTranslated = true }),
			cand(1, "en", sameSource, withRef("better human")))
		inst := r.seedHeld(textTrack, verified(rank.Other), time.Now().Add(-day))
		got := pickOf(t, r.pick(inst, statedb.Scan), "en", language.Standard)
		if len(got.Ranked) != 1 || got.Ranked[0].Fit != rank.SameSource {
			t.Errorf("over a human file ranked %+v, want only the better human candidate: a machine translation never replaces a human file", got.Ranked)
		}
	})
}

func TestUpgradeNeedsBetterClass(t *testing.T) {
	t.Parallel()
	t.Run("over a substitute", func(t *testing.T) {
		inRig(t, "close pt-BR", func(t *testing.T, r *rig) {
			r.provider("p", "pt-BR", "pt-PT").answer(nil, cand(1, "pt-PT", sameRelease), cand(1, "pt-BR", otherFit))
			item := episode(1)
			inst := r.seed(show, textTrack, item)[0]
			r.deliver(inst, keyOf(t, show, item), stem(1)+".pt-PT.srt", mustTag("pt-PT"), language.Flags{}, verified(rank.SameRelease), language.Standard, time.Now().Add(-400*day))
			got := pickOf(t, r.pick(inst, statedb.Scan), "pt-BR", language.Standard)
			if !slices.Equal(releases(got), []string{"Show.S01E01.720p.HDTV.x264-OTHER"}) {
				t.Errorf("over a substitute ranked %v, want only the Exact candidate", releases(got))
			}
		})
	})
	t.Run("a tie-break is no gain", func(t *testing.T) {
		inRig(t, "en", func(t *testing.T, r *rig) {
			r.provider("p", "en").answer(nil, cand(1, "en", otherFit), cand(1, "en", sameRelease, withRef("pack"), func(c *provider.Candidate) {
				c.Release = "Show.S01.1080p.WEB-DL.x264-GRP"
			}))
			inst := r.seedHeld(textTrack, verified(rank.SameRelease), time.Now().Add(-day))
			got := pickOf(t, r.pick(inst, statedb.Scan), "en", language.Standard)
			if len(got.Ranked) != 0 {
				t.Errorf("over a same-release file ranked %v, want nothing", releases(got))
			}
		})
	})
}

func TestUnverifiedAndSubstituteUpgradeAfterWindow(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		r.provider("p", "en").answer(nil, cand(1, "en", otherFit))
		inst := r.seedHeld(textTrack, unverified(rank.Other, false), time.Now().Add(-30*day))
		got := pickOf(t, r.pick(inst, statedb.Scan), "en", language.Standard)
		if !got.Upgrade || len(got.Ranked) != 1 {
			t.Errorf("a 30-day-old unverified file: %+v, want upgradable by any untried candidate", got)
		}
	})
	inRig(t, "close pt-BR", func(t *testing.T, r *rig) {
		r.provider("p", "pt-BR").answer(nil, cand(1, "pt-BR", otherFit))
		item := episode(1)
		inst := r.seed(show, textTrack, item)[0]
		r.deliver(inst, keyOf(t, show, item), stem(1)+".pt-PT.srt", mustTag("pt-PT"), language.Flags{}, verified(rank.Exact), language.Standard, time.Now().Add(-30*day))
		if got := pickOf(t, r.pick(inst, statedb.Scan), "pt-BR", language.Standard); len(got.Ranked) != 1 {
			t.Errorf("a 30-day-old substitute: %+v, want upgradable by an Exact candidate", got)
		}
	})
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en").answer(nil, cand(1, "en", sameRelease))
		inst := r.seedHeld(textTrack, verified(rank.Other), time.Now().Add(-30*day))
		if got := r.pick(inst, statedb.Scan); len(got) != 0 || p.calls() != 0 {
			t.Errorf("a verified human file past the window: %+v and %d calls, want nothing asked", got, p.calls())
		}
	})
}

func TestUserExactFileCoversPair(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en").answer(nil, cand(1, "en", sameRelease))
		inst := r.seedHeld(textTrack, unverified(rank.Other, false), time.Now())
		in, _, err := r.db.Instance(t.Context(), inst)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(filepath.Dir(in.VideoPath), stem(1)+".en-US.srt"), []byte("1\n00:00:01,000 --> 00:00:02,000\nHi\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := r.pick(inst, statedb.Scan); len(got) != 0 || p.calls() != 0 {
			t.Errorf("beside a user's Exact file: %+v and %d calls, want the pair covered", got, p.calls())
		}
	})
}

func TestLockedPairNotSearched(t *testing.T) {
	t.Parallel()
	inRig(t, "en fr", func(t *testing.T, r *rig) {
		p := r.provider("p", "en", "fr")
		item := episode(1)
		inst := r.seed(show, textTrack, item)[0]
		r.deliver(inst, keyOf(t, show, item), stem(1)+".fr.srt", mustTag("fr"), language.Flags{}, unverified(rank.Other, false), language.Standard, time.Now())
		if err := r.db.SetLock(t.Context(), inst, mustTag("fr"), language.Standard, true); err != nil {
			t.Fatal(err)
		}
		got := r.pick(inst, statedb.Item)
		if len(got) != 1 || got[0].Target != mustTag("en") {
			t.Errorf("wants %+v, want only the unlocked en pair", got)
		}
		if q := p.lastQuery().Langs; !slices.Equal(q, []language.Tag{mustTag("en")}) {
			t.Errorf("asked %v, want [en]", q)
		}
	})
}

// TestCopiesSearchedEach: of two files of one film each is judged by its own
// subtitles, so the one that has none is searched and the other is left alone.
func TestCopiesSearchedEach(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en").answer(nil, movieCand("en"))
		hd, uhd := movie(), movie()
		hd.Variant, uhd.Variant = "1", "2"
		uhd.VideoPath = filepath.Join("Dune (2021)", "Dune.2021.2160p.WEB-DL.x265-GRP.mkv")
		r.seed(film, textTrack, hd, uhd)
		k := keyOf(t, film, hd)
		rowsPage, err := r.db.Items(t.Context(), k.Root(), statedb.From{}, 10)
		rows := rowsPage.Rows
		if err != nil || len(rows) != 2 {
			t.Fatalf("%d files, %v; want both", len(rows), err)
		}
		for i := range rows {
			r.storeProbe(rows[i].Inst, rows[i].Item.VideoPath, textTrack)
		}
		has, lacks := rows[1], rows[0]
		for range 2 {
			name := strings.TrimSuffix(filepath.Base(has.Item.VideoPath), ".mkv") + ".en.srt"
			r.deliver(has.Inst, k, name, mustTag("en"), language.Flags{}, verified(rank.Other), language.Standard, time.Now().Add(-30*day))
			asked := p.calls()
			if got := r.pick(has.Inst, statedb.Scan); len(got) != 0 || p.calls() != asked {
				t.Errorf("%s has its subtitle: %+v and %d calls, want nothing asked", has.Item.VideoPath, got, p.calls()-asked)
			}
			if lacks.Inst == 0 {
				break
			}
			if got := r.pick(lacks.Inst, statedb.Scan); len(got) != 1 || p.calls() != asked+1 {
				t.Errorf("%s lacks one: %+v and %d calls, want it searched", lacks.Item.VideoPath, got, p.calls()-asked)
			}
			has, lacks = lacks, statedb.ItemRow{}
		}
	})
}

// TestDoubtNotSearched: a film whose number another title of the source has too gets
// nothing written, so nobody is asked for it.
func TestDoubtNotSearched(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en").answer(nil, movieCand("en"))
		inst := r.seed(film, textTrack, movie())[0]
		twin, other := film, movie()
		twin.Native.ID, other.Native = "m2", "m2"
		other.VideoPath = filepath.Join("Dune (1984)", "Dune.1984.1080p.mkv")
		r.seed(twin, textTrack, other)
		for _, cause := range []statedb.WorkCause{statedb.Scan, statedb.Item} {
			if got := r.pick(inst, cause); len(got) != 0 || p.calls() != 0 {
				t.Errorf("cause %d: %+v and %d calls, want nothing asked", cause, got, p.calls())
			}
		}
	})
}

// TestSpeechlessSearchedOnlyByHand: no automatic run asks for a video in which
// nobody speaks; a person's does.
func TestSpeechlessSearchedOnlyByHand(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en")
		inst := r.seed(show, nil, episode(1))[0]
		probe, _, err := r.db.Embedded(t.Context(), inst)
		if err != nil {
			t.Fatal(err)
		}
		probe.Speechless = true
		if err := r.db.PutEmbedded(t.Context(), inst, probe); err != nil {
			t.Fatal(err)
		}
		r.pick(inst, statedb.Scan)
		r.pick(inst, statedb.Import)
		if p.calls() != 0 {
			t.Errorf("automatic runs asked %d times, want none", p.calls())
		}
		r.pick(inst, statedb.Item)
		if p.calls() != 1 {
			t.Errorf("a person's run asked %d times, want once", p.calls())
		}
	})
}

func TestExcludedNotSearched(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en")
		item := episode(1)
		item.Excluded = true
		inst := r.seed(show, nil, item)[0]
		for _, cause := range []statedb.WorkCause{statedb.Scan, statedb.Import} {
			if got := r.pick(inst, cause); got != nil {
				t.Errorf("cause %d planned %+v for an excluded item", cause, got)
			}
		}
		if p.calls() != 0 {
			t.Errorf("an excluded item was searched %d times automatically", p.calls())
		}
		if got := r.pick(inst, statedb.Item); len(got) != 1 || p.calls() != 1 {
			t.Errorf("a user's run planned %+v with %d calls, want the item searched", got, p.calls())
		}
	})
}

func TestRootUnavailableNoProviderCall(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en")
		inst := r.seed(show, nil, episode(1))[0]
		if err := os.RemoveAll(r.dir); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Hour)
		_, err := search.PickFor(t.Context(), r.engine(), statedb.Work{Inst: inst, Gen: 1, Cause: statedb.Item})
		if !errors.Is(err, mediawrite.ErrRootUnavailable) {
			t.Errorf("PickFor = %v, want ErrRootUnavailable", err)
		}
		if p.calls() != 0 {
			t.Errorf("an unavailable root's instance asked the provider %d times", p.calls())
		}
	})
}

func TestInstanceGonePlansNothing(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		r.provider("p", "en")
		got, err := search.PickFor(context.Background(), r.engine(), statedb.Work{Inst: 999, Gen: 1, Cause: statedb.Scan})
		if err != nil || got != nil {
			t.Errorf("PickFor of an unknown instance = %+v, %v; want nothing planned", got, err)
		}
	})
}

func TestVideoStringPathParsesBaseName(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		r.provider("p", "en").answer(nil, cand(1, "en", sameRelease))
		item := episode(1)
		item.ReleaseName = ""
		got := r.pick(r.seed(show, nil, item)[0], statedb.Scan)
		if len(got) != 1 || len(got[0].Ranked) != 1 || got[0].Ranked[0].Fit != rank.SameRelease {
			t.Errorf("picks = %+v, want the candidate named as the video's base name to fit same_release", got)
		}
	})
}

// TestQueryCarriesVideoString: a provider is asked with the video's scene
// name, else its file's base name less its extension.
func TestQueryCarriesVideoString(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, scene string
		want        string
	}{
		{"release name", "Show.S01E01.720p.HDTV.x264-OTHER", "Show.S01E01.720p.HDTV.x264-OTHER"},
		{"path", "", stem(1)},
	} {
		t.Run(c.name, func(t *testing.T) {
			inRig(t, "en", func(t *testing.T, r *rig) {
				p := r.provider("p", "en")
				item := episode(1)
				item.ReleaseName = c.scene
				r.pick(r.seed(show, nil, item)[0], statedb.Scan)
				if got := p.lastQuery().Video; got != c.want {
					t.Errorf("Video %q, want %q", got, c.want)
				}
			})
		})
	}
}

// TestQueryCarriesEpisodeTitle: an episode's query carries its first item's
// title as the source lists it, a film's none.
func TestQueryCarriesEpisodeTitle(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en")
		r.pick(r.seed(show, nil, episode(3))[0], statedb.Scan)
		if got := p.lastQuery().EpisodeTitle; got != "Episode 03" {
			t.Errorf("episode: EpisodeTitle %q, want %q", got, "Episode 03")
		}
		r.pick(r.seed(film, nil, movie())[0], statedb.Scan)
		if got := p.lastQuery().EpisodeTitle; got != "" {
			t.Errorf("film: EpisodeTitle %q, want none", got)
		}
	})
}

// TestQueryIDs: the query carries the root's ids; a film's item fills only
// the schemes its root lacks, and an episode's own ids never stand in for
// its series'.
func TestQueryIDs(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en")
		partial := movie()
		partial.External = media.ExternalIDs{IMDb: 1160419}
		r.pick(r.seed(film, nil, partial)[0], statedb.Scan)
		if got, want := p.lastQuery().External, (media.ExternalIDs{TMDB: film.External.TMDB, IMDb: 1160419}); got != want {
			t.Errorf("film whose item has only an IMDb id: External %+v, want %+v", got, want)
		}
		other := mediasource.Root{
			Native: mediasource.NativeRef{ID: "10", Kind: media.Movie}, Title: "Arrival",
			External: media.ExternalIDs{TMDB: 329865}, Year: 2016, Scheme: media.TMDB,
		}
		clash := mediasource.Item{
			Native: "m2", Title: "Arrival", External: media.ExternalIDs{TMDB: 1, IMDb: 2543164},
			VideoPath: filepath.Join("Arrival (2016)", "Arrival.2016.1080p.WEB-DL.x264-GRP.mkv"), ReleaseName: "Arrival.2016.1080p.WEB-DL.x264-GRP",
		}
		r.pick(r.seed(other, nil, clash)[0], statedb.Scan)
		if got, want := p.lastQuery().External, (media.ExternalIDs{TMDB: 329865, IMDb: 2543164}); got != want {
			t.Errorf("film whose item names another TMDB id: External %+v, want %+v", got, want)
		}
		ep := episode(4)
		ep.External = media.ExternalIDs{IMDb: 959621, TMDB: 62085}
		r.pick(r.seed(show, nil, ep)[0], statedb.Scan)
		if got := p.lastQuery().External; got != show.External {
			t.Errorf("episode with its own ids: External %+v, want the series' %+v", got, show.External)
		}
	})
}

func TestOneSweepPerInstance(t *testing.T) {
	t.Parallel()
	inRig(t, "en fr", func(t *testing.T, r *rig) {
		a := r.provider("a", "en", "fr")
		b := r.provider("b", "fr")
		one, two := episode(1), episode(2)
		two.VideoPath = one.VideoPath
		inst := r.seed(show, nil, one, two)
		if len(inst) != 1 {
			t.Fatalf("instances %v, want the two episodes in one", inst)
		}
		r.pick(inst[0], statedb.Scan)
		if a.calls() != 1 || b.calls() != 1 {
			t.Fatalf("calls a %d, b %d; want each provider asked once for the instance", a.calls(), b.calls())
		}
		if got := a.lastQuery().Langs; !slices.Equal(got, []language.Tag{mustTag("en"), mustTag("fr")}) {
			t.Errorf("a was asked %v, want both targets in one query", got)
		}
		q := b.lastQuery()
		if !slices.Equal(q.Langs, []language.Tag{mustTag("fr")}) || q.Numbering != one.Numbering || q.Year != show.Year || q.OSHash == 0 {
			t.Errorf("b's query = %+v, want fr, the first item's numbering, the root's year and the video's hash", q)
		}
	})
}

func TestNoProviderForTargetSkips(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		r.provider("p", "fr")
		if got := r.pick(r.seed(show, nil, episode(1))[0], statedb.Scan); len(got) != 1 || got[0].Skip != search.NoCandidate {
			t.Errorf("with no provider for the target: %+v, want the pair skipped, no candidate", got)
		}
	})
}

// TestProbeFailurePlansWithStored runs outside a bubble: the failing probe
// waits on ffprobe, a child process.
func TestProbeFailurePlansWithStored(t *testing.T) {
	t.Parallel()
	r := newRig(t, "en")
	p := r.provider("p", "en")
	inst := r.seed(show, textTrack, episode(1))[0]
	if err := r.db.PutEmbedded(t.Context(), inst, statedb.VideoProbe{Tracks: textTrack, Stamp: statedb.VideoStamp{Size: 1, MtimeNs: 1}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	got, err := search.PickFor(ctx, r.engine(), statedb.Work{Inst: inst, Gen: 1, Cause: statedb.Scan})
	if err != nil || len(got) != 1 || p.calls() != 1 {
		t.Errorf("a run whose probe failed: %+v, %v, %d calls; want it planned with what is stored", got, err, p.calls())
	}
}

// tmdbShow is a series root whose episodes are numbered in TMDB's order; it
// carries a TVDB id too, so a gate reading ids instead of the numbering
// scheme would ask.
var tmdbShow = mediasource.Root{
	Native: mediasource.NativeRef{ID: "74", Kind: media.Episode}, Title: "Office",
	External: media.ExternalIDs{TMDB: 2316, TVDB: 73244}, Year: 2005, Order: mediasource.Order{ID: "official", Label: "Aired", KeyOrder: true},
	Scheme: media.TMDB,
}

// tmdbEpisode is tmdbShow's S04E03, keyed in TMDB's order.
func tmdbEpisode() mediasource.Item {
	name := "Office.S04E03.1080p.WEB-DL.x264-GRP"
	return mediasource.Item{
		Native: "t0403", Title: "Launch Party", VideoPath: filepath.Join("Office", name+".mkv"), ReleaseName: name,
		Numbering:       media.Numbering{Scheme: media.TMDB, Season: 4, Episode: 3},
		SeriesNumbering: media.Numbering{Scheme: media.TMDB, Season: 4, Episode: 3},
	}
}

// tvdbEpisodesOnly adds an enabled scripted provider for en whose entry
// takes episodes in TVDB's order only.
func (r *rig) tvdbEpisodesOnly(id provider.ProviderID) *scripted {
	s := r.provider(id, "en")
	e := &r.entries[len(r.entries)-1]
	e.Schemes, e.Kinds = []media.Scheme{media.TVDB}, []media.Kind{media.Episode}
	return s
}

// undeclaredCases are the queries an entry taking TVDB-numbered episodes
// only is not asked, with the cause it is not asked for.
var undeclaredCases = []struct {
	name   string
	root   mediasource.Root
	item   func() mediasource.Item
	season uint16
	cause  string
}{
	{name: "tmdb episode", root: tmdbShow, item: tmdbEpisode, season: 4, cause: "it takes episodes in TVDB's order only"},
	{name: "film", root: film, item: movie, cause: "it has episodes only"},
}

func TestPlannerSkipsUndeclared(t *testing.T) {
	t.Parallel()
	t.Run("paused", func(t *testing.T) {
		inRig(t, "en", func(t *testing.T, r *rig) {
			picky := r.tvdbEpisodesOnly("picky").answer(&provider.Failure{Kind: provider.RateLimited, Msg: errtext.Say("slow down"), RetryAfter: 12 * time.Hour})
			open := r.provider("open", "en")
			tvdb := r.seed(show, nil, episode(1))[0]
			e := r.engine()
			r.candidates(e, tvdb, "en")
			if a := answerOf(t, r.candidates(e, tvdb, "en"), "picky"); a.Answer != search.Paused || picky.calls() != 1 {
				t.Fatalf("picky answered %+v after %d calls, want a 429's pause after one", a, picky.calls())
			}
			for _, c := range undeclaredCases {
				inst := r.seed(c.root, nil, c.item())[0]
				key := keyOf(t, c.root, c.item())
				booked := statedb.NoResult{Key: key, Provider: "picky", Tag: mustTag("en"), Count: 2, Next: time.Now().Add(-time.Minute)}
				if err := r.db.PutNoResults(t.Context(), []statedb.NoResult{booked}); err != nil {
					t.Fatal(err)
				}
				openCalls := open.calls()
				time.Sleep(time.Hour)
				if _, err := search.PickFor(t.Context(), e, statedb.Work{Inst: inst, Gen: 1, Cause: statedb.Scan}); err != nil {
					t.Fatalf("PickFor: %v", err)
				}
				if picky.calls() != 1 || open.calls() != openCalls+1 {
					t.Errorf("%s: picky asked %d times, open %d more; want picky not asked and open asked once", c.name, picky.calls()-1, open.calls()-openCalls)
				}
				rows, err := r.db.NoResults(t.Context(), key.Root(), c.season)
				if err != nil {
					t.Fatal(err)
				}
				rows = slices.DeleteFunc(rows, func(n statedb.NoResult) bool { return n.Provider != "picky" })
				if len(rows) != 1 || rows[0].Count != booked.Count || !rows[0].Next.Equal(booked.Next) {
					t.Errorf("%s: picky's no-result rows %+v, want only the one booked before, unchanged", c.name, rows)
				}
				got := r.candidates(e, inst, "en")
				if a := answerOf(t, got, "picky"); a.Answer != search.NotAsked || a.Cause != c.cause || picky.calls() != 1 {
					t.Errorf("%s: picky answered %+v after %d calls, want NotAsked %q and no call", c.name, a, picky.calls(), c.cause)
				}
				if a := answerOf(t, got, "open"); a.Answer != search.Answered {
					t.Errorf("%s: open answered %+v, want an entry declaring nothing asked", c.name, a)
				}
			}
		})
	})
	t.Run("unpaused", func(t *testing.T) {
		inRig(t, "en", func(t *testing.T, r *rig) {
			picky := r.tvdbEpisodesOnly("picky")
			r.pick(r.seed(show, nil, episode(1))[0], statedb.Scan)
			if picky.calls() != 1 || picky.lastQuery().Numbering.Scheme != media.TVDB {
				t.Errorf("picky asked %d times, want once for a TVDB-numbered episode", picky.calls())
			}
			for i, c := range undeclaredCases {
				inst := r.seed(c.root, nil, c.item())[0]
				key := keyOf(t, c.root, c.item())
				var booked []statedb.NoResult
				if i == 0 {
					booked = []statedb.NoResult{{Key: key, Provider: "picky", Tag: mustTag("en"), Count: 2, Next: time.Now().Add(-time.Minute)}}
					if err := r.db.PutNoResults(t.Context(), booked); err != nil {
						t.Fatal(err)
					}
				}
				r.pick(inst, statedb.Scan)
				if picky.calls() != 1 {
					t.Errorf("%s: picky asked %d more times, want none", c.name, picky.calls()-1)
				}
				rows, err := r.db.NoResults(t.Context(), key.Root(), c.season)
				if err != nil {
					t.Fatal(err)
				}
				rows = slices.DeleteFunc(rows, func(n statedb.NoResult) bool { return n.Provider != "picky" })
				if len(rows) != len(booked) || len(rows) == 1 && (rows[0].Count != booked[0].Count || !rows[0].Next.Equal(booked[0].Next)) {
					t.Errorf("%s: picky's no-result rows %+v, want %+v", c.name, rows, booked)
				}
			}
		})
	})
}

// TestUnopenedVideoLogsTheInstance pins that a video that cannot be opened
// is logged by its instance, never its server path.
func TestUnopenedVideoLogsTheInstance(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p := r.provider("p", "en")
		inst := r.seed(show, nil, episode(1))[0]
		if err := os.Remove(filepath.Join(r.dir, episode(1).VideoPath)); err != nil {
			t.Fatal(err)
		}
		if got, err := search.PickFor(t.Context(), r.engine(), statedb.Work{Inst: inst, Gen: 1, Cause: statedb.Item}); err != nil || got != nil || p.calls() != 0 {
			t.Fatalf("PickFor of a missing video = %+v, %v, %d provider calls; want nothing planned", got, err, p.calls())
		}
		if !r.logs.HasAttr("search.video.unopened", "instance_id", strconv.FormatUint(uint64(inst), 10)) {
			t.Errorf("logs %q, want the unopened video logged by instance %d", r.logs.Messages(), inst)
		}
		for _, rec := range r.logs.Records() {
			rec.Attrs(func(a slog.Attr) bool {
				if strings.Contains(a.Value.String(), r.dir) || strings.Contains(a.Value.String(), filepath.Base(episode(1).VideoPath)) {
					t.Errorf("%s: %s=%s holds the server path %s or the video's name", rec.Message, a.Key, a.Value, r.dir)
				}
				return true
			})
		}
	})
}

// preserve has the rig's Sonarr report items under root in one whole pass while
// the root's catalogue cannot answer.
func (r *rig) preserve(root mediasource.Root, items ...mediasource.Item) {
	r.t.Helper()
	ctx := r.t.Context()
	pass := r.db.BeginRead("sonarr", statedb.Scope{})
	root.Outcome = mediasource.Outcome{Preserved: true}
	seen := slices.Clone(items)
	for i := range seen {
		seen[i].Numbering = media.Numbering{}
		seen[i].VideoPath = filepath.Join(r.dir, seen[i].VideoPath)
	}
	if _, err := pass.Report(ctx, &root, seen); err != nil {
		r.t.Fatal(err)
	}
	if err := pass.End(ctx, statedb.End{Whole: true}); err != nil {
		r.t.Fatal(err)
	}
}

// renumbered is it as its source shows it under another number.
func renumbered(it mediasource.Item) mediasource.Item {
	it.SeriesNumbering.Episode += 8
	return it
}

// TestKnownEpisodeGoesOn: the order of a series cannot be read, but its source shows
// the episode as it did before.
func TestKnownEpisodeGoesOn(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		_, inst, e, h := r.manual()
		r.script(alignedAs(t, timing.Verified))
		r.seed(show, nil, episode(2))
		r.preserve(show, ep1, renumbered(episode(2)))
		if got, err := e.Candidates(t.Context(), owner, inst, mustTag("en")); err != nil || len(got.Candidates) == 0 {
			t.Errorf("Candidates = %+v, %v; want what the site has", got, err)
		}
		if j := r.downloaded(e, h, language.Standard); j.Outcome != status.Succeeded {
			t.Errorf("Download ended %+v, want Succeeded", j)
		}
	})
}

// TestEpisodeWaitsForItsOrder: the source renumbers an episode while nobody can read
// the order of its series, so nothing is searched or saved for it.
func TestEpisodeWaitsForItsOrder(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		p, inst, e, h := r.manual()
		asked := p.calls()
		r.preserve(show, renumbered(ep1))
		if _, err := e.Candidates(t.Context(), owner, inst, mustTag("en")); !errors.Is(err, search.ErrOrderUnavailable) {
			t.Errorf("Candidates = %v, want ErrOrderUnavailable", err)
		}
		if j := r.downloaded(e, h, language.Standard); j.Outcome != status.Failed || j.Cause.String() != "order_unavailable" {
			t.Errorf("Download ended %+v, want Failed with order_unavailable", j)
		}
		k := keyOf(t, show, ep1)
		if j := r.uploaded(e, inst, uploadOf(k, "a.srt", srtBytes)); j.Outcome != status.Failed || j.Cause.String() != "order_unavailable" {
			t.Errorf("Upload ended %+v, want Failed with order_unavailable", j)
		}
		defer r.drain(e)()
		if got := r.settled(r.searchNow(e, inst).ID); got.Outcome != status.Failed || got.Cause.String() != "order_unavailable" {
			t.Errorf("Search Now ended %+v, want Failed with order_unavailable", got)
		}
		// pick moves the clock an hour, past the handle's life: it runs last.
		for _, cause := range []statedb.WorkCause{statedb.Scan, statedb.Import, statedb.Item} {
			if got := r.pick(inst, cause); got != nil {
				t.Errorf("cause %d planned %+v", cause, got)
			}
		}
		if n := p.calls() - asked; n != 0 {
			t.Errorf("searched %d times", n)
		}
		if got := p.fetches(); len(got) != 0 {
			t.Errorf("fetched %q", got)
		}
		r.wroteNothing(inst, k)
	})
}
