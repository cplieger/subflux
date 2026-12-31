package search

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// corruptAcks is how many consecutive statedb.ErrCorrupt failures of one
// row's runs acknowledge it: a stored record that does not decode fails
// every retry alike.
const corruptAcks = 3

// retry is one row's failure streak: when it may run again, and how many
// of its latest failures in a row were ErrCorrupt.
type retry struct {
	until   time.Time
	backoff backoff
	corrupt int
}

// runRow runs w under its instance's gate and settles its row: a success,
// or a run its SearchNow jobs all cancelled, acknowledges it; an error
// deferrable holds defers it (deferRow); an ended ctx leaves it for the
// next engine; any other failure leaves it waiting (failed). An Item row's
// run settles the SearchNow jobs registered before it started, but a
// deferred or drained run keeps them for the next.
func (e *Engine) runRow(ctx context.Context, w statedb.Work) {
	if e.wasWithdrawn(w) { // as a run that is cancelled ends
		if err := e.finish(ctx, w, time.Now().Add(newInitial)); err != nil {
			e.failed(ctx, w, err)
		}
		return
	}
	rctx, cancel := e.takeWaiters(ctx, w)
	defer cancel()
	rep, err := e.gated(rctx, w)
	ws := e.runEnded(w.Inst)
	cancelled := ctx.Err() == nil && rctx.Err() != nil && errors.Is(err, context.Canceled)
	switch {
	case ctx.Err() != nil:
		e.keepWaiters(w.Inst, ws)
		return
	case err == nil || cancelled:
		if cancelled {
			rep.again = time.Now().Add(newInitial)
		}
		e.settleRun(ws, rep)
		err = e.finish(ctx, w, rep.again)
	case deferrable(err):
		cause := errtext.Code(deferredFor(err))
		var over bool
		over, err = e.deferRow(ctx, w, err)
		// A job of many goes on with its next video.
		many := func(w *waiter) bool { return over || w.told != nil }
		e.settleWaiters(slices.DeleteFunc(slices.Clone(ws), func(w *waiter) bool { return !many(w) }), status.Failed, cause)
		e.keepWaiters(w.Inst, slices.DeleteFunc(ws, many))
	default:
		e.settleWaiters(ws, status.Failed, status.Cause{})
	}
	if err != nil {
		e.failed(ctx, w, err)
		return
	}
	e.mu.Lock()
	delete(e.retries, w.Inst)
	e.mu.Unlock()
}

// finish acknowledges w, or leaves it due again at again.
func (e *Engine) finish(ctx context.Context, w statedb.Work, again time.Time) error {
	finish := func() error { return e.deps.Store.AckWork(ctx, []statedb.Work{w}) }
	if !again.IsZero() {
		finish = func() error { return e.deps.Store.RepeatWork(ctx, w, again) }
	}
	if err := finish(); err != nil {
		return errtext.Errorf("could not acknowledge instance %d's search work: %w", w.Inst, err)
	}
	return nil
}

// gated runs w holding its instance's gate, which manual downloads of the
// instance share.
func (e *Engine) gated(ctx context.Context, w statedb.Work) (runReport, error) {
	unlock, err := e.gate.Lock(ctx, w.Inst)
	if err != nil {
		return runReport{}, err
	}
	defer unlock()
	return e.run(ctx, w)
}

// failed records a failed run: the row waits out its streak's backoff and
// is never acknowledged, but at its corruptAcks-th consecutive ErrCorrupt.
// A streak's first failure logs ERROR, later ones WARN.
func (e *Engine) failed(ctx context.Context, w statedb.Work, err error) {
	e.mu.Lock()
	r := e.retries[w.Inst]
	if r == nil {
		r = &retry{}
		e.retries[w.Inst] = r
	}
	n := r.backoff.fail()
	if errors.Is(err, statedb.ErrCorrupt) {
		r.corrupt++
	} else {
		r.corrupt = 0
	}
	r.until = time.Now().Add(r.backoff.wait)
	corrupt, wait := r.corrupt, r.backoff.wait
	e.mu.Unlock()
	if corrupt >= corruptAcks {
		e.giveUp(ctx, w, err)
		return
	}
	if n == 1 {
		e.log.Error("search.run.failed", "instance_id", w.Inst, "retry_in", wait, "error", errtext.Line(err), "", errtext.Detail(err))
		return
	}
	e.log.Warn("search.run.failed", "instance_id", w.Inst, "failures", n, "retry_in", wait, "error", errtext.Line(err), "", errtext.Detail(err))
}

// giveUp acknowledges a row whose stored record does not decode; a failed
// acknowledgement leaves it waiting as before.
func (e *Engine) giveUp(ctx context.Context, w statedb.Work, cause error) {
	if err := e.deps.Store.AckWork(ctx, []statedb.Work{w}); err != nil {
		e.log.Warn("search.work.unacknowledged", "detail", "acknowledging a corrupt instance's work failed", "instance_id", w.Inst, "error", errtext.Line(err), "", errtext.Detail(err))
		return
	}
	e.mu.Lock()
	delete(e.retries, w.Inst)
	e.mu.Unlock()
	e.log.Error("search.work.corrupt", "detail", "the work is acknowledged; its instance's stored record does not decode", "instance_id", w.Inst, "failures", corruptAcks, "error", errtext.Line(cause), "", errtext.Detail(cause))
}
