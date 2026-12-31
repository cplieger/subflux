package search_test

import (
	"testing"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/statedb"
)

// TestSiteLanguages: a site that is set to some languages is asked for no other, by a
// search by itself and by a person's; one that is set to none is asked for all.
func TestSiteLanguages(t *testing.T) {
	t.Parallel()
	inRig(t, "en fr", func(t *testing.T, r *rig) {
		french, all := r.provider("french", "en", "fr"), r.provider("all", "en", "fr")
		tag, ok := language.Parse("fr")
		if !ok {
			t.Fatal("fr is no language")
		}
		r.cfgs[0].Languages = []language.Tag{tag}
		inst := r.seed(show, nil, ep1)[0]
		r.pick(inst, statedb.Scan)
		asked := func(s *scripted) (out string) {
			s.mu.Lock()
			defer s.mu.Unlock()
			for _, q := range s.queries {
				for _, l := range q.Langs {
					out += l.String() + " "
				}
			}
			return out
		}
		if got := asked(french); got != "fr " {
			t.Errorf("the site set to French is asked for %q, want fr alone", got)
		}
		if got := asked(all); got != "en fr " {
			t.Errorf("the site set to nothing is asked for %q, want en and fr", got)
		}
		for _, a := range r.candidates(r.engine(), inst, "en").Providers {
			if notAsked := a.Answer == search.NotAsked; notAsked != (a.Provider == "french") {
				t.Errorf("a person's search for English: %s answers %v (%s)", a.Provider, a.Answer, a.Cause)
			}
		}
	})
}
