package search

import (
	"context"
	"errors"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// SearchMany starts one ItemScan job of scope that searches each of insts in turn, as
// SearchNow does. It ends Succeeded when every search did, Failed when every one failed,
// else Partial, with the cause of the first that did not succeed. One whose folder is
// away counts as failed, and stays queued until the folder is back. Stopping it ends the search under
// way and starts no other; what a drained engine leaves is enqueued, and the job
// settles Interrupted.
func (e *Engine) SearchMany(ctx context.Context, owner int64, scope string, insts []statedb.InstanceID) (status.Job, error) {
	jctx, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	j, err := e.begin(ctx, status.Job{Kind: status.ItemScan, Owner: owner, Scope: scope, Total: len(insts)}, func() { cancel(errStopped) })
	if err != nil {
		cancel(nil)
		return j, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.draining {
		cancel(nil)
	} else {
		e.jobs[j.ID] = func() { cancel(nil) }
	}
	e.items.Go(func() error {
		defer e.forget(j.ID)
		e.searchEach(jctx, j.ID, insts)
		return nil
	})
	return j, nil
}

var errStopped = errtext.New("somebody stopped the search")

func (e *Engine) searchEach(ctx context.Context, id status.JobID, insts []statedb.InstanceID) {
	e.deps.Status.Update(id, func(j *status.Job) { j.State, j.Phase = status.Running, "searching" })
	kept := context.WithoutCancel(ctx)
	good, failed := 0, 0
	var wrong status.Cause
	for i, inst := range insts {
		var r ran
		if ctx.Err() == nil {
			r = e.searchOne(ctx, id, inst)
		}
		if ctx.Err() != nil {
			e.leftOver(kept, id, insts[i:], errors.Is(context.Cause(ctx), errStopped))
			return
		}
		if r.outcome == status.Failed {
			failed++
		}
		if r.outcome == status.Succeeded {
			good++
		} else if good == i {
			wrong = r.cause
		}
		e.deps.Status.Update(id, func(j *status.Job) { j.Done, j.Found = i+1, j.Found+r.found })
	}
	switch len(insts) {
	case good:
		e.end(id, status.Succeeded, status.Cause{})
	case failed:
		e.end(id, status.Failed, wrong)
	default:
		e.end(id, status.Partial, wrong)
	}
}

// searchOne waits for inst's search, or stops it when ctx ends.
func (e *Engine) searchOne(ctx context.Context, id status.JobID, inst statedb.InstanceID) ran {
	w := &waiter{told: make(chan ran, 1)}
	if err := e.await(context.WithoutCancel(ctx), inst, w, id); err != nil {
		e.log.Warn("search.run.unqueued", "instance_id", inst, "job_id", id, "error", errtext.Line(err), "", errtext.Detail(err))
	}
	select {
	case r := <-w.told:
		return r
	case <-ctx.Done():
		e.cancelWaiter(inst, w)
		return <-w.told
	}
}

// leftOver ends the job before it was through: rest is what it has not searched.
func (e *Engine) leftOver(ctx context.Context, id status.JobID, rest []statedb.InstanceID, stopped bool) {
	if stopped {
		e.end(id, status.Cancelled, status.Cause{})
		return
	}
	if err := e.deps.Store.EnqueueWork(ctx, rest, statedb.Item); err != nil {
		e.log.Warn("search.run.unqueued", "job_id", id, "error", errtext.Line(err), "", errtext.Detail(err))
	}
	e.end(id, status.Interrupted, errtext.Code(causeSettingsChanged))
}
