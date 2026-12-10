package scan

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// The batch's bounds.
const (
	rootTimeout = 60 * time.Second
	// batchFailBudget is the consecutive root failures, under a source that
	// still answers its probe, that end a batch, its unread roots to retry.
	batchFailBudget = 3
)

// batch reads the changes since the loop's cursor on a tick and runs the
// changed roots, less those waiting in the retry set, with the queued
// refetches, the due retry roots and the hinted roots, one pass per root,
// under one Import job. A check finding nothing moves the in-memory cursor
// and writes nothing; a batch that did not fail moves it to the check's
// next, whatever each root did. Outside a tick it polls nothing and stores
// no cursor. If Begin fails, the batch waits for the next tick; hinted
// roots a batch did not read mark a gap. It answers what failed the tick.
func (l *loop) batch(ctx context.Context, set sources, probe mediasource.Probe, tick bool) error {
	now := time.Now()
	poll := tick && l.haveCur && len(probe.Capabilities.CursorKinds()) > 0
	roots, c, next, err := l.changed(ctx, set, poll, now)
	if err != nil {
		return err
	}
	hinted := l.takeHinted(&probe.Capabilities, now)
	for _, ref := range slices.Concat(l.dueRetries(now), hinted) {
		roots = appendNew(roots, ref)
	}
	if len(roots) == 0 && !l.q.pendingRoots() {
		if poll {
			l.cur = next
		}
		return nil
	}
	bctx, cancel := context.WithCancel(ctx)
	defer cancel()
	j, _, err := l.s.status.Begin(ctx, status.Job{Kind: status.Import, Owner: status.SystemOwner, Scope: string(l.src), Source: l.src}, cancel)
	if err != nil {
		l.s.log.Warn("scan: cannot record a batch's job; it waits for the next tick", "source", l.src, "error", errtext.Line(err))
		l.lostHints(&probe.Capabilities, hinted, now)
		return errNoVerdict
	}
	b := &batchRun{l: l, job: j.ID, reqs: l.q.takeRoots()}
	for _, ref := range sortedRefs(b.reqs) {
		roots = appendNew(roots, ref)
	}
	l.s.status.Update(b.job, func(j *status.Job) { j.State, j.Total = status.Running, len(roots) })
	cu := statedb.KeepCursor()
	if poll && !l.provisional {
		cu = statedb.ReplaceCursor(c, l.curInstance, l.curKinds)
	}
	o, verdict := b.outcome(ctx, bctx, b.run(bctx, set, roots, cu))
	switch {
	case o != status.Succeeded:
		l.lostHints(&probe.Capabilities, hinted, time.Now())
	case poll:
		l.cur = next
	}
	b.end(o, roots)
	return verdict
}

// changed reads the roots changed since the loop's cursor when poll, less
// those waiting in the retry set, with the cursor read from and the one
// after them; none otherwise. Expired invalidates the cursor, the stored
// one too, so a restart before the next walk does not poll from it.
func (l *loop) changed(ctx context.Context, set sources, poll bool, now time.Time) (roots []mediasource.NativeRef, c, next mediasource.Cursor, err error) {
	if !poll {
		return nil, c, next, nil
	}
	cctx, cancel := context.WithTimeout(ctx, changesTimeout)
	changes, next, err := set.Changes(cctx, l.src, l.cur)
	cancel()
	if err != nil {
		if se, ok := errors.AsType[*mediasource.SourceError](err); ok && se.Cause == mediasource.Expired && ctx.Err() == nil {
			l.invalidate()
			l.s.log.Info("scan: the source no longer serves its cursor; a whole pass replaces it", "source", l.src)
			if derr := l.s.store.DropCursor(ctx, l.src); derr != nil && ctx.Err() == nil {
				l.s.log.Warn("scan: cannot delete the expired cursor; the next walk replaces it", "source", l.src, "error", errtext.Line(derr))
			}
		}
		return nil, c, next, err
	}
	for _, ch := range changes {
		if !l.waiting(ch.Root, now) {
			roots = appendNew(roots, ch.Root)
		}
	}
	return roots, l.cur, next, nil
}

// batchRun is one batch in flight: its Import job and the refetch jobs it
// carries by root.
type batchRun struct {
	l    *loop
	reqs map[mediasource.NativeRef][]status.JobID
	err  error
	job  status.JobID
	done int
}

// run runs one pass per root, each storing c when it completes, and answers
// Succeeded when the batch did not fail. A root whose read fails while the
// source answers a fresh probe joins the retry set; the batchFailBudget-th
// in a row ends the batch, the rest joining it unread. A root preserved for
// its order joins it with no probe and ends the row, since the source
// answered. A failed probe, a storage error or cancellation fails the
// batch, which replays from c.
func (b *batchRun) run(ctx context.Context, set sources, roots []mediasource.NativeRef, c statedb.CursorUpdate) status.Outcome {
	l, fails := b.l, 0
	for i, ref := range roots {
		err := l.rootPass(ctx, set, ref, c)
		se, isSource := errors.AsType[*mediasource.SourceError](err)
		switch {
		case err == nil:
			delete(l.retry, ref)
			fails = 0
			b.endRoot(ref, status.Succeeded, status.Cause{})
		case ctx.Err() != nil || !isSource:
			b.err = err
			return status.Failed
		case errors.Is(err, mediasource.ErrOrderUnavailable):
			fails = 0
			l.retryLater(ref, se, time.Now())
			b.endRoot(ref, status.Failed, errtext.Of(se))
		default:
			if _, perr := l.probe(ctx, set); perr != nil {
				b.err = perr
				return status.Failed
			}
			now := time.Now()
			l.retryLater(ref, se, now)
			b.endRoot(ref, status.Failed, errtext.Of(se))
			fails++
			if fails == batchFailBudget {
				for _, rest := range roots[i+1:] {
					l.deferUnread(rest, se, now)
					b.endRoot(rest, status.Failed, errtext.Of(se))
				}
				return status.Succeeded
			}
		}
	}
	return status.Succeeded
}

// outcome is how the batch ended given run's o: its cancellation by ctx,
// the loop's, or bctx, its job's, wins over a failure.
func (b *batchRun) outcome(ctx, bctx context.Context, o status.Outcome) (status.Outcome, error) {
	switch {
	case o == status.Succeeded:
		return o, nil
	case ctx.Err() != nil:
		return status.Interrupted, errNoVerdict
	case bctx.Err() != nil:
		return status.Cancelled, errNoVerdict
	}
	return o, b.err
}

// endRoot ends ref's refetch jobs the batch still carries and counts the
// root done.
func (b *batchRun) endRoot(ref mediasource.NativeRef, o status.Outcome, cause status.Cause) {
	b.done++
	for _, id := range b.l.q.release(b.reqs[ref]) {
		b.l.s.status.Update(id, func(j *status.Job) { j.State, j.Outcome, j.Cause = status.Done, o, cause })
	}
	done := b.done
	b.l.s.status.Update(b.job, func(j *status.Job) { j.Done = done })
}

// end ends the Import job and every refetch job still carried with o.
func (b *batchRun) end(o status.Outcome, roots []mediasource.NativeRef) {
	var cause status.Cause
	if o == status.Failed && b.err != nil {
		cause = errtext.Of(b.err)
		b.l.s.log.Warn("scan: change batch failed; it replays at the next tick", "source", b.l.src, "error", errtext.Line(b.err))
	}
	for _, ref := range roots {
		for _, id := range b.l.q.release(b.reqs[ref]) {
			b.l.s.status.Update(id, func(j *status.Job) { j.State, j.Outcome, j.Cause = status.Done, o, cause })
		}
	}
	b.l.s.status.Update(b.job, func(j *status.Job) { j.State, j.Outcome, j.Cause = status.Done, o, cause })
}

func appendNew(refs []mediasource.NativeRef, ref mediasource.NativeRef) []mediasource.NativeRef {
	if slices.Contains(refs, ref) {
		return refs
	}
	return append(refs, ref)
}

// rootPass reads ref fresh as a pass scoped to it: observed when found,
// retired by the completion when not. A completed pass over a preserved
// root answers its cause.
func (l *loop) rootPass(ctx context.Context, set sources, ref mediasource.NativeRef, c statedb.CursorUpdate) error {
	pass, err := l.s.store.BeginPass(ctx, l.src, statedb.PassScope{Roots: []mediasource.NativeRef{ref}})
	if err != nil {
		return err
	}
	rctx, cancel := context.WithTimeout(ctx, rootTimeout)
	root, items, found, err := set.Root(rctx, l.src, ref)
	cancel()
	if err == nil && found {
		err = l.s.store.ObserveItems(ctx, l.src, pass, root, items)
	}
	if err == nil {
		var owners []media.SourceID
		if owners, err = l.s.store.FinishPass(ctx, l.src, pass, true, statedb.PassEnd{Cursor: c}); err == nil {
			l.reconcileOverlap(owners)
			if root.Outcome.Preserved {
				return root.Outcome.Cause
			}
			return nil
		}
	}
	l.abandon(ctx, pass, statedb.KeepCursor())
	return err
}

// probe checks the source is live with a probe through the Set, which
// refreshes its snapshot, and answers the snapshot after it; a failure
// keeps the probe's class.
func (l *loop) probe(ctx context.Context, set sources) (mediasource.Snapshot, error) {
	pctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	return set.Probe(pctx, l.src)
}
