package search_test

import (
	"context"
	"testing"

	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

func (r *rig) searchMany(e *search.Engine, insts ...statedb.InstanceID) status.Job {
	r.t.Helper()
	j, err := e.SearchMany(r.t.Context(), owner, "tvdb-1", insts)
	if err != nil {
		r.t.Fatalf("SearchMany: %v", err)
	}
	return j
}

// TestSearchMany: one job searches several videos, one after the other.
func TestSearchMany(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		fails map[int]bool // the runs that fail, from 1
		want  status.Outcome
	}{
		"all are searched": {nil, status.Succeeded},
		"one fails":        {map[int]bool{1: true}, status.Partial},
		"all fail":         {map[int]bool{1: true, 2: true}, status.Failed},
	} {
		t.Run(name, func(t *testing.T) {
			inRig(t, "en", func(t *testing.T, r *rig) {
				insts := r.seed(show, nil, ep1, episode(2))
				e := r.engine()
				var ran []statedb.InstanceID
				search.WrapRun(e, func(search.RunFunc) search.RunFunc {
					return func(_ context.Context, w statedb.Work) error {
						ran = append(ran, w.Inst)
						if c.fails[len(ran)] {
							return errStoreDown
						}
						return r.db.AckWork(t.Context(), []statedb.Work{w})
					}
				})
				defer r.drain(e)()
				j := r.searchMany(e, insts...)
				if j.Kind != status.ItemScan || j.Scope != "tvdb-1" || j.Total != 2 {
					t.Errorf("the job: %+v, want an ItemScan of tvdb-1 over 2 videos", j)
				}
				if got := r.settled(j.ID); got.Outcome != c.want || got.Done != 2 {
					t.Errorf("the job ends %+v, want %v with 2 done", got, c.want)
				}
				if len(ran) != 2 || ran[0] != insts[0] || ran[1] != insts[1] {
					t.Errorf("searched %v, want %v in this order", ran, insts)
				}
			})
		})
	}
}

// TestSearchManyStops: a person stops it in the middle, and the second video is not
// searched; an engine that ends leaves it for the next one.
func TestSearchManyStops(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		stop func(*rig, status.JobID, func() error)
		want status.Outcome
		left int
	}{
		"by a person": {func(r *rig, id status.JobID, _ func() error) {
			if err := r.st.Cancel(id, status.Caller{Owner: owner}); err != nil {
				r.t.Fatal(err)
			}
		}, status.Cancelled, 0},
		"with the engine": {func(_ *rig, _ status.JobID, end func() error) { _ = end() }, status.Interrupted, 2},
	} {
		t.Run(name, func(t *testing.T) {
			inRig(t, "en", func(t *testing.T, r *rig) {
				insts := r.seed(show, nil, ep1, episode(2))
				e := r.engine()
				begun := make(chan struct{}, 2)
				search.WrapRun(e, func(search.RunFunc) search.RunFunc {
					return func(ctx context.Context, w statedb.Work) error {
						begun <- struct{}{}
						<-ctx.Done()
						return ctx.Err()
					}
				})
				end := r.drain(e)
				j := r.searchMany(e, insts...)
				<-begun
				c.stop(r, j.ID, end)
				if got := r.settled(j.ID); got.Outcome != c.want || got.Done != 0 {
					t.Errorf("the job ends %+v, want %v with nothing done", got, c.want)
				}
				if name == "by a person" {
					_ = end()
				}
				work, err := r.db.NextWork(t.Context(), 10)
				if err != nil {
					t.Fatal(err)
				}
				items := 0
				for _, w := range work {
					if w.Cause == statedb.Item {
						items++
					}
				}
				if c.left == 2 && items != 2 {
					t.Errorf("%d videos wait for the next engine, want both", items)
				}
			})
		})
	}
}
