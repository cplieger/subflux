package search_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/timing"
)

// foreign seeds Firefly in its DVD order with one episode more, of number own there, that
// the aired list lacks, and answers its video and key.
func (r *rig) foreign(own int) (statedb.InstanceID, media.Key) {
	r.t.Helper()
	s := firefly14(true)
	r.seedSeries(&s, fireflySerenity)
	shown := media.Numbering{Scheme: media.TVDB, Season: 1, Episode: own}
	kept, ok := shown.InOrder("dvd")
	if !ok {
		r.t.Fatal("no key for the DVD order")
	}
	it := mediasource.Item{
		Native: "extra", Title: "Done the Impossible", VideoPath: filepath.Join("Firefly", "extra.mkv"), ReleaseName: "Firefly.Done.the.Impossible.1080p.BluRay.x264-DISC",
		Numbering: kept, SeriesNumbering: shown,
	}
	return r.seed(s.root, textTrack, it)[0], keyOf(r.t, s.root, it)
}

// TestForeignEpisodeByHand: an episode only the DVD order has is asked for under its number
// there. What a site lists under that number in the aired order is another episode, so it is
// shown as unconfirmed, and a person can still take it.
func TestForeignEpisodeByHand(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		c := packCand("Firefly.S01E15.720p.HDTV.x264-OTHER")
		c.Covers = []media.Numbering{{Scheme: media.TVDB, Season: 1, Episode: 15}}
		p := r.provider("p", "en").answer(nil, c).serve(c.Ref.Token(), nil, srtBytes)
		inst, key := r.foreign(15)
		e := r.engine()
		got := r.candidates(e, inst, "en")
		if q := p.lastQuery(); q.Numbering != c.Covers[0] {
			t.Errorf("the site is asked for %+v, want the number of the disc", q.Numbering)
		}
		if len(got.Candidates) != 1 || got.Candidates[0].Automatic || got.Candidates[0].WhyNot != search.IdentityUnconfirmed {
			t.Fatalf("%+v, want the result shown as unconfirmed", got.Candidates)
		}
		r.script(alignedAs(t, timing.Verified))
		if j := r.downloaded(e, got.Candidates[0].Handle, language.Standard); j.Outcome != status.Succeeded {
			t.Fatalf("job %+v, want it saved", j)
		}
		if rows := r.history(key); len(rows) != 1 || !rows[0].Delivered {
			t.Errorf("the history of %s is %+v, want the download", key, rows)
		}
	})
}

// TestForeignEpisodeByItself: a scan takes a name with the episode's own title. A number
// alone, which another episode has in the aired order, has to be verified.
func TestForeignEpisodeByItself(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		release string
		verdict timing.Verdict
		saved   bool
	}{
		"its title":                      {"Firefly.S01E05.Done.the.Impossible.720p.HDTV.x264-OTHER", timing.Unverified, true},
		"another's number, not verified": {"Firefly.S01E05.720p.HDTV.x264-OTHER", timing.Unverified, false},
		"another's number, verified":     {"Firefly.S01E05.720p.HDTV.x264-OTHER", timing.Verified, true},
		"another's title":                {"Firefly.S01E05.Out.of.Gas.720p.HDTV.x264-OTHER", timing.Verified, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			inRig(t, "en", func(t *testing.T, r *rig) {
				cand := provider.Candidate{Ref: provider.NewRef("a"), Lang: mustTag("en"), Release: c.release, MatchedBy: rank.ID, MatchedID: media.TVDB}
				r.provider("p", "en").answer(nil, cand).serve("a", nil, srtBytes)
				inst, _ := r.foreign(5)
				r.timing = timing.Config{Sync: true}
				r.script(alignedAs(t, c.verdict))
				time.Sleep(time.Hour)
				r.mustRun(inst, statedb.Scan)
				if got := r.subtitles(inst); (len(got) == 1) != c.saved {
					t.Errorf("saved %q, want saved %v", got, c.saved)
				}
			})
		})
	}
}
