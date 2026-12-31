package search

import (
	"context"
	"errors"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/statedb"
)

// The deferral of a run its media cannot take yet (8.1).
const (
	// rescheduleAfter is how long a deferred row waits.
	rescheduleAfter = 5 * time.Minute
	// rescheduleFor is how long after its first deferral a row is given up.
	rescheduleFor = 24 * time.Hour
)

// deferrable reports whether err defers the run: its root unavailable, or
// a write meeting a pending path, a changed file or a root preserved since
// the run was planned.
func deferrable(err error) bool {
	return errors.Is(err, mediawrite.ErrRootUnavailable) || errors.Is(err, mediawrite.ErrPathPending) ||
		errors.Is(err, mediawrite.ErrExpectation) || errors.Is(err, mediawrite.ErrOrderUnavailable)
}

// deferredFor is the code of what err, a deferrable one, waits for.
func deferredFor(err error) string {
	if errors.Is(err, mediawrite.ErrOrderUnavailable) {
		return causeOrderUnavailable
	}
	return causeWriteFailed
}

// deferRow makes w's row due rescheduleAfter from now, the store keeping
// its first deferral across restarts, and acknowledges it once that is
// rescheduleFor old, which is over. A row re-enqueued meanwhile stays as queued.
func (e *Engine) deferRow(ctx context.Context, w statedb.Work, cause error) (over bool, _ error) {
	now := time.Now()
	first, deferred, err := e.deps.Store.DeferWork(ctx, w, now.Add(rescheduleAfter))
	switch {
	case err != nil:
		return false, errtext.Errorf("could not defer instance %d's search: %w", w.Inst, err)
	case !deferred:
		return false, nil
	case now.Sub(first) < rescheduleFor:
		e.log.Info("search.run.deferred", "instance_id", w.Inst, "until", now.Add(rescheduleAfter), "error", errtext.Line(cause), "", errtext.Detail(cause))
		return false, nil
	}
	if err := e.deps.Store.AckWork(ctx, []statedb.Work{w}); err != nil {
		return false, errtext.Errorf("could not acknowledge instance %d's search work: %w", w.Inst, err)
	}
	e.log.Info("search.run.given_up", "detail", "the search run is given up, deferred since its first deferral", "instance_id", w.Inst, "first_deferral", first, "error", errtext.Line(cause), "", errtext.Detail(cause))
	return true, nil
}
