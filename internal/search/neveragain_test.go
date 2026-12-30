package search_test

import (
	"slices"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/timing"
)

// TestNeverAgain: a subtitle a person has thrown out is passed over for good, not only for
// as long as a try is remembered, until the person takes that back.
func TestNeverAgain(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		ctx := t.Context()
		const best, other = "Show.S01E01.1080p.WEB-DL.x264-GRP", "Show.S01E01.720p.HDTV.x264-OTHER"
		p := r.provider("p", "en").answer(nil, cand(1, "en"), cand(1, "en", withRef("b"), func(c *provider.Candidate) { c.Release = other })).
			serve("ref-en-01", nil, srtBytes).serve("b", nil, srtBytes)
		inst := r.seed(show, nil, ep1)[0]
		r.script(alignedAs(t, timing.Verified))
		r.mustRun(inst, statedb.Scan)
		inv, err := r.writer.List(ctx, inst, mediawrite.ListOptions{})
		if err != nil || len(inv.Files) != 1 || !slices.Equal(p.fetches(), []string{"ref-en-01"}) {
			t.Fatalf("the first search saved %+v, %v from %q; want the best one", inv.Files, err, p.fetches())
		}
		if err := r.db.Bar(ctx, inst, inv.Files[0].Name); err != nil {
			t.Fatal(err)
		}
		if err := r.writer.Delete(ctx, inv.Files[0].File, inv.Files[0].Expect); err != nil {
			t.Fatal(err)
		}
		time.Sleep(60 * 24 * time.Hour)

		why := map[string]search.WhyNot{}
		for _, c := range r.candidates(r.engine(), inst, "en").Candidates {
			why[c.Release] = c.WhyNot
		}
		if len(why) != 2 || why[best] != search.NeverAgain || why[other] != search.None {
			t.Errorf("a person sees %v, want never_again on the first alone", why)
		}
		if got := releases(pickOf(t, r.pick(inst, statedb.Scan), "en", language.Standard)); !slices.Equal(got, []string{other}) {
			t.Errorf("a search ranks %q, want the other one alone", got)
		}
		key := keyOf(t, show, ep1)
		barred, err := r.db.Barred(ctx, key)
		if err != nil || len(barred) != 1 {
			t.Fatalf("barred are %+v, %v", barred, err)
		}
		if err := r.db.Unbar(ctx, key, barred[0].ID); err != nil {
			t.Fatal(err)
		}
		if got := releases(pickOf(t, r.pick(inst, statedb.Scan), "en", language.Standard)); !slices.Equal(got, []string{best, other}) {
			t.Errorf("once taken back a search ranks %q, want both", got)
		}
	})
}
