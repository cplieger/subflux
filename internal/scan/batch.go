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

// batch reads the changes since the loop's cursor on a tick and runs them,
// less roots waiting in the retry set, with the queued refetches, the due
// retry roots, the hinted roots and the rereads, one pass per root, under
// one Import job. A check finding nothing moves the in-memory cursor and
// writes nothing; a batch that did not fail moves it to the check's next,
// whatever each root did. No pass stores a cursor outside a tick or for a
// root only a hint named. If Begin fails, the batch waits for the next
// tick; hinted roots left unread or out of the retry set mark a gap.
func (l *loop) batch(ctx context.Context, set sources, probe mediasource.Probe, tick bool) error {
	now := time.Now()
	poll := tick && l.haveCur && len(probe.Capabilities.CursorKinds()) > 0
	roots, c, next, err := l.changed(ctx, set, poll, now)
	if err != nil {
		return err
	}
	hinted := l.takeHinted(&probe.Capabilities, now)
	pushed := l.pushedOnly(hinted, roots)
	for _, ref := range slices.Concat(l.dueRetries(now), hinted, l.dueRereads(now)) {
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
	j, err := l.s.status.Begin(ctx, status.Job{Kind: status.Import, Owner: status.SystemOwner, Scope: string(l.src), Source: l.src}, cancel)
	if err != nil {
		l.s.log.Warn("scan.batch.unrecorded", "detail", "cannot record a change batch's job; it waits for the next tick", "source_id", l.src, "error", errtext.Line(err), "", errtext.Detail(err))
		l.lostHints(&probe.Capabilities, hinted, now)
		return errNoVerdict
	}
	b := &batchRun{l: l, job: j.ID, reqs: l.q.takeRoots(), pushed: pushed}
	for _, ref := range sortedRefs(b.reqs) {
		roots = appendNew(roots, ref)
		delete(pushed, ref)
	}
	l.s.status.Update(b.job, func(j *status.Job) { j.State, j.Total = status.Running, len(roots) })
	var cu *statedb.Cursor
	if poll && !l.provisional {
		cu = &statedb.Cursor{Position: c, Proof: l.curInstance, Kinds: l.curKinds}
	}
	o, verdict := b.outcome(ctx, bctx, b.run(bctx, set, roots, cu))
	for _, ref := range roots[:b.done] {
		delete(l.rereads, ref)
	}
	lost := b.lost
	switch {
	case o != status.Succeeded:
		lost = append(lost, slices.DeleteFunc(slices.Clone(roots[b.done:]), func(ref mediasource.NativeRef) bool { return !slices.Contains(hinted, ref) })...)
	case poll:
		l.cur = next
	}
	l.lostHints(&probe.Capabilities, lost, time.Now())
	b.end(o, roots)
	return verdict
}

// pushedOnly answers the hinted roots neither polled nor in the retry set.
func (l *loop) pushedOnly(hinted, polled []mediasource.NativeRef) map[mediasource.NativeRef]bool {
	out := map[mediasource.NativeRef]bool{}
	for _, ref := range hinted {
		if _, retried := l.retry[ref]; !retried && !slices.Contains(polled, ref) {
			out[ref] = true
		}
	}
	return out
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
			l.s.log.Info("scan.cursor.expired", "detail", "the source no longer serves its change cursor; a whole pass replaces it", "source_id", l.src)
			if derr := l.s.store.DropCursor(ctx, l.src); derr != nil && ctx.Err() == nil {
				l.s.log.Warn("scan.cursor.undeleted", "detail", "cannot delete the expired change cursor; the next walk replaces it", "source_id", l.src, "error", errtext.Line(derr), "", errtext.Detail(derr))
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

// batchRun is one batch in flight: its Import job, the refetch jobs it
// carries by root, the roots only a hint named and those of them the
// retry set had no room for. done counts the roots ended, in order.
type batchRun struct {
	err    error
	l      *loop
	reqs   map[mediasource.NativeRef][]status.JobID
	pushed map[mediasource.NativeRef]bool
	job    status.JobID
	lost   []mediasource.NativeRef
	done   int
}

// run runs one pass per root, each storing c when it completes but for a
// pushed one, and answers Succeeded when the batch did not fail. A root
// whose read fails while the source answers a fresh probe joins the retry
// set; the batchFailBudget-th in a row ends the batch, the rest joining it
// unread. A root preserved for its order joins it with no probe and ends
// the row, since the source answered. A failed probe, a storage error or
// cancellation fails the batch, which replays from c.
func (b *batchRun) run(ctx context.Context, set sources, roots []mediasource.NativeRef, c *statedb.Cursor) status.Outcome {
	l, fails := b.l, 0
	for i, ref := range roots {
		l.turned()
		err := l.rootPass(ctx, set, ref, b.cursor(ref, c), b.later(ref))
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
			b.retain(ref, se, time.Now(), l.retryLater)
			b.endRoot(ref, status.Failed, mediasource.PublicText(se).Text())
		default:
			if _, perr := l.probe(ctx, set); perr != nil {
				b.err = perr
				return status.Failed
			}
			now := time.Now()
			b.retain(ref, se, now, l.retryLater)
			b.endRoot(ref, status.Failed, mediasource.PublicText(se).Text())
			fails++
			if fails == batchFailBudget {
				for _, rest := range roots[i+1:] {
					b.retain(rest, se, now, l.deferUnread)
					b.endRoot(rest, status.Failed, mediasource.PublicText(se).Text())
				}
				return status.Succeeded
			}
		}
	}
	return status.Succeeded
}

// later is from when on what ref brings is searched, at once where a person waits for it.
func (b *batchRun) later(ref mediasource.NativeRef) time.Time {
	if len(b.reqs[ref]) > 0 {
		return time.Time{}
	}
	_, sched := b.l.s.current()
	return sched.Later(time.Now())
}

// cursor is the update ref's pass stores: c, or none for a root only a
// hint named, read first or retried.
func (b *batchRun) cursor(ref mediasource.NativeRef, c *statedb.Cursor) *statedb.Cursor {
	if b.pushed[ref] || b.l.retry[ref].pushed {
		return nil
	}
	return c
}

// retain puts ref in the retry set with put, unless only a hint named it
// and the set holds maxHints such roots already: ref is then lost, its kind
// reconciled instead.
func (b *batchRun) retain(ref mediasource.NativeRef, se *mediasource.SourceError, now time.Time, put func(mediasource.NativeRef, *mediasource.SourceError, time.Time)) {
	l := b.l
	if !b.pushed[ref] {
		put(ref, se, now)
		return
	}
	if l.pushedRetries() >= maxHints {
		b.lost = append(b.lost, ref)
		return
	}
	put(ref, se, now)
	r := l.retry[ref]
	r.pushed = true
	l.retry[ref] = r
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
		cause = mediasource.PublicText(b.err).Text()
		b.l.s.log.Warn("scan.batch.failed", "detail", "the change batch failed; it replays at the next tick", "source_id", b.l.src, "error", errtext.Line(b.err), "", errtext.Detail(b.err))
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
// root answers its cause. Its videos are searched from later on, at once for zero.
func (l *loop) rootPass(ctx context.Context, set sources, ref mediasource.NativeRef, c *statedb.Cursor, later time.Time) error {
	read := l.s.store.BeginRead(l.src, statedb.Scope{Number: set.Number(l.src), NotBefore: later, Titles: []mediasource.NativeRef{ref}, Kinds: []media.Kind{ref.Kind}})
	rctx, cancel := context.WithTimeout(ctx, rootTimeout)
	root, items, found, err := set.Root(rctx, l.src, ref)
	cancel()
	if err == nil && found {
		err = report(ctx, read, &root, items)
		l.storedStale = l.storedStale || err == nil
	}
	if err == nil {
		if err = read.End(ctx, statedb.End{Whole: true, Cursor: c}); err == nil {
			l.storedStale = true
			if root.Outcome.Preserved {
				return root.Outcome.Cause
			}
			return nil
		}
	}
	l.abandon(ctx, read, nil)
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
