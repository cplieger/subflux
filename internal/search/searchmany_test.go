package search_test

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/timing"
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

// TestSearchTellsWhatItFound: a job says how many subtitles were saved by its searches,
// of one video and of many.
func TestSearchTellsWhatItFound(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		r.provider("p", "en").answer(nil, cand(1, "en")).serve("ref-en-01", nil, srtBytes)
		insts := r.seed(show, nil, ep1, episode(2))
		r.script(alignedAs(t, timing.Verified))
		e := r.engine()
		defer r.drain(e)()
		if got := r.settled(r.searchMany(e, insts...).ID); got.Found != 1 || got.Done != 2 {
			t.Errorf("of two videos: %+v, want one subtitle found", got)
		}
		again := r.settled(r.searchNow(e, insts[0]).ID)
		if again.Found != 0 {
			t.Errorf("of a video that lacks nothing: %+v, want none found", again)
		}
	})
}

// TestStoppedSearchTellsWhatItFound: a job that is stopped after its first language says
// that one was saved.
func TestStoppedSearchTellsWhatItFound(t *testing.T) {
	t.Parallel()
	inRig(t, "en fr", func(t *testing.T, r *rig) {
		p := r.provider("p", "en", "fr").answer(nil, cand(1, "en"), cand(1, "fr")).serve("ref-en-01", nil, srtBytes).serve("ref-fr-01", nil, srtBytes)
		inst := r.seed(show, nil, ep1)[0]
		r.script(alignedAs(t, timing.Verified), alignedAs(t, timing.Verified))
		second := make(chan struct{})
		var fetches atomic.Int64
		p.onFetch = func(ctx context.Context) error {
			if fetches.Add(1) < 2 {
				return nil
			}
			close(second)
			<-ctx.Done()
			return ctx.Err()
		}
		e := r.engine()
		defer r.drain(e)()
		j := r.searchNow(e, inst)
		<-second
		if err := r.st.Cancel(j.ID, status.Caller{Owner: owner}); err != nil {
			t.Fatal(err)
		}
		if got := r.settled(j.ID); got.Outcome != status.Cancelled || got.Found != 1 {
			t.Errorf("%+v, want it stopped with one found", got)
		}
	})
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

// TestSearchManyGoesOn: a video whose folder is away does not hold up the others. It
// stays queued for the day the folder is back.
func TestSearchManyGoesOn(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		insts := r.seed(show, nil, ep1, episode(2))
		if err := r.db.AckWork(t.Context(), r.due()); err != nil {
			t.Fatal(err)
		}
		e := r.engine()
		search.WrapRun(e, func(search.RunFunc) search.RunFunc {
			return func(_ context.Context, w statedb.Work) error {
				if w.Inst == insts[0] {
					return mediawrite.ErrRootUnavailable
				}
				return nil
			}
		})
		defer r.drain(e)()
		got := r.settled(r.searchMany(e, insts...).ID)
		if got.Outcome != status.Partial || got.Done != 2 || got.Cause.String() != "write_failed" {
			t.Errorf("the job ends %+v, want Partial with 2 done, write_failed", got)
		}
		if n := r.queued(); n != 1 {
			t.Errorf("%d videos stay queued, want the one whose folder is away", n)
		}
	})
}

// TestSearchNowGivenUp: a job ends when the search it waits for is given up.
func TestSearchNowGivenUp(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		inst := r.seed(show, nil, ep1)[0]
		e := r.engine()
		search.WrapRun(e, func(search.RunFunc) search.RunFunc {
			return func(context.Context, statedb.Work) error { return mediawrite.ErrRootUnavailable }
		})
		defer r.drain(e)()
		j := r.searchNow(e, inst)
		time.Sleep(23 * time.Hour)
		if got, _, _ := r.st.Get(t.Context(), j.ID); got.State == status.Done {
			t.Fatalf("the job ends %+v while its search still waits", got)
		}
		time.Sleep(2 * time.Hour)
		synctest.Wait()
		if got, _, _ := r.st.Get(t.Context(), j.ID); got.Outcome != status.Failed {
			t.Errorf("the job is %+v once its search is given up, want Failed", got)
		}
	})
}

// TestWithdrawnSearch: a search cancelled while it waits for its turn does not begin.
func TestWithdrawnSearch(t *testing.T) {
	t.Parallel()
	inRig(t, "en", func(t *testing.T, r *rig) {
		var eps []mediasource.Item
		for n := range 5 {
			eps = append(eps, episode(n+1))
		}
		insts := r.seed(show, nil, eps...)
		if err := r.db.AckWork(t.Context(), r.due()); err != nil {
			t.Fatal(err)
		}
		e := r.engine()
		release := make(chan struct{})
		begun := make(chan statedb.InstanceID, 10)
		search.WrapRun(e, func(search.RunFunc) search.RunFunc {
			return func(_ context.Context, w statedb.Work) error {
				begun <- w.Inst
				<-release
				return nil
			}
		})
		defer r.drain(e)()
		var last status.Job
		for _, inst := range insts { // the first four take every place there is
			last = r.searchNow(e, inst)
			synctest.Wait()
		}
		if err := r.st.Cancel(last.ID, status.Caller{Owner: owner}); err != nil {
			t.Fatal(err)
		}
		close(release)
		time.Sleep(time.Hour)
		synctest.Wait()
		close(begun)
		for inst := range begun {
			if inst == insts[4] {
				t.Error("the cancelled search began")
			}
		}
	})
}
