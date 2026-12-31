package search_test

import (
	"testing"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/search/searchtest"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/timing"
)

// TestPickIsSaved: what a person picks or uploads is saved in the best timing found
// though the check calls it another cut, and says so; a run by itself refuses it.
func TestPickIsSaved(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		payload []byte
		answers []float64
		upload  bool
		film    bool
	}{
		"a download":                          {payload: []byte(heldText), answers: []float64{0.4}},
		"an upload":                           {payload: []byte(heldText), answers: []float64{0.4}, upload: true},
		"an archive of which no file fits it": {payload: zipOf(t, "Dune.2021.BluRay.srt", "Dune.2021.WEB.srt"), answers: []float64{0.2, 0.5}, film: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			inRig(t, "en", func(t *testing.T, r *rig) {
				root, item, found := show, episode(1), cand(1, "en", otherFit)
				if c.film {
					root, item, found = film, movie(), movieCand("en")
				}
				r.provider("p", "en").answer(nil, found).serve(found.Ref.Token(), nil, c.payload)
				inst := r.seed(root, textTrack, item)[0]
				e := r.engine()
				var answers []searchtest.Result
				for _, confidence := range c.answers {
					answers = append(answers, forAnotherCut(t, confidence))
				}
				r.script(answers...)
				var j status.Job
				if c.upload {
					j = r.uploaded(e, inst, uploadOf(keyOf(t, root, item), "mine.srt", c.payload))
				} else {
					j = r.downloaded(e, handleOf(t, r.candidates(e, inst, "en")), language.Standard)
				}
				if j.Outcome != status.Succeeded {
					t.Fatalf("job %v %q, want it saved", j.Outcome, j.Cause)
				}
				got, _ := r.held(inst)
				if o := got.Provenance.Timing; o.Verdict != timing.DifferentCut || o.OffsetMs != 2000 || o.Confidence != c.answers[len(c.answers)-1] || !got.Locked {
					t.Errorf("saved with %+v, locked %v; want the best timing, marked as of another cut, and locked", o, got.Locked)
				}
			})
		})
	}
	t.Run("a run by itself", func(t *testing.T) {
		t.Parallel()
		inRig(t, "en", func(t *testing.T, r *rig) {
			r.provider("p", "en").answer(nil, cand(1, "en", otherFit)).serve("ref-en-01", nil, []byte(heldText))
			inst := r.seed(show, textTrack, episode(1))[0]
			r.script(forAnotherCut(t, 0.4))
			r.mustRun(inst, statedb.Item)
			if rows := r.history(keyOf(t, show, episode(1))); len(rows) != 1 || rows[0].Refusal != search.RefusalDifferentCut || rows[0].Delivered {
				t.Errorf("rows %+v, want it refused", rows)
			}
		})
	})
}
