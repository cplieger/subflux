package scan

import (
	"context"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// maxHints bounds a source's queue of pushed roots.
const maxHints = 256

var errConnectTimeout = errtext.New("the source's push stream did not open in time")

// hints is a source's queue of pushed changes: its stream pushes, its loop
// takes. reconcile asks one reconciliation of the source; instance is the
// probed Instance the queued roots were pushed by. rereads are the roots
// Reread queued, which no instance pushed.
type hints struct {
	queued    map[mediasource.NativeRef]struct{}
	wake      chan struct{}
	instance  string
	roots     []mediasource.NativeRef
	rereads   []mediasource.NativeRef
	mu        sync.Mutex
	reconcile bool
}

func newHints() *hints {
	return &hints{queued: map[mediasource.NativeRef]struct{}{}, wake: make(chan struct{}, 1)}
}

// push queues h's root once; a gap, or a new root past maxHints, clears
// the queue and asks a reconciliation instead. The Set hands it hints
// naming exactly one of a root or a gap.
func (q *hints) push(h mediasource.Hint) {
	q.mu.Lock()
	if h.Gap {
		q.overflowLocked()
	} else {
		q.addLocked(*h.Root)
	}
	q.mu.Unlock()
	signal(q.wake)
}

func (q *hints) addLocked(ref mediasource.NativeRef) {
	switch _, dup := q.queued[ref]; {
	case dup:
	case len(q.roots) == maxHints:
		q.overflowLocked()
	default:
		q.queued[ref] = struct{}{}
		q.roots = append(q.roots, ref)
	}
}

// reconcileNow asks a reconciliation, keeping the queue.
func (q *hints) reconcileNow() {
	q.mu.Lock()
	q.reconcile = true
	q.mu.Unlock()
	signal(q.wake)
}

// overflowLocked clears the queue for the reconciliation it asks, which
// reads what the queue held.
func (q *hints) overflowLocked() {
	q.reconcile, q.roots = true, nil
	clear(q.queued)
}

// bind makes instance the one later roots are pushed by, dropping the
// queued roots of another.
func (q *hints) bind(instance string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.instance != instance {
		q.instance, q.roots = instance, nil
		clear(q.queued)
	}
}

// reread queues refs for the loop's next batch.
func (q *hints) reread(refs []mediasource.NativeRef) {
	q.mu.Lock()
	q.rereads = append(q.rereads, refs...)
	q.mu.Unlock()
	signal(q.wake)
}

// takeRereads empties the queued rereads.
func (q *hints) takeRereads() []mediasource.NativeRef {
	q.mu.Lock()
	defer q.mu.Unlock()
	refs := q.rereads
	q.rereads = nil
	return refs
}

// take empties the queue, answering its roots, the instance that pushed
// them and whether a reconciliation was asked.
func (q *hints) take() (roots []mediasource.NativeRef, instance string, reconcile bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	roots, instance, reconcile = q.roots, q.instance, q.reconcile
	q.roots, q.reconcile = nil, false
	clear(q.queued)
	return roots, instance, reconcile
}

// takeHints moves the pushed roots to the loop's hinted list, dropping them
// when pushed by another instance than the store last judged the scope by;
// a reconciliation makes a tick due at once, its poll covering the
// cursor-covered kinds, and marks a gap for the walk-only kinds. Rereads
// join the loop's own set.
func (l *loop) takeHints(now time.Time) {
	for _, ref := range l.hints.takeRereads() {
		l.rereads[ref] = struct{}{}
	}
	roots, instance, reconcile := l.hints.take()
	for _, ref := range roots {
		if instance == l.confirmedInstance {
			l.hinted = appendNew(l.hinted, ref)
		}
	}
	if reconcile {
		l.lastTick, l.gapAt = time.Time{}, now
	}
}

// dueRereads lists the rereads not waiting in the retry set, in ref order.
func (l *loop) dueRereads(now time.Time) []mediasource.NativeRef {
	return slices.DeleteFunc(sortedRefs(l.rereads), func(ref mediasource.NativeRef) bool { return l.waiting(ref, now) })
}

// lostHints marks a gap when lost names a hinted root left unread of a kind
// no change cursor in caps covers, so the walk-only kinds are walked; the
// next poll reads the cursor-covered ones.
func (l *loop) lostHints(caps *mediasource.Capabilities, lost []mediasource.NativeRef, now time.Time) {
	if slices.ContainsFunc(lost, func(r mediasource.NativeRef) bool { return !caps.Kinds[r.Kind].Changes }) {
		l.gapAt = now
	}
}

// takeHinted answers and drops the hinted roots of kinds caps serves, less
// those waiting in the retry set, whose own retry reads them.
func (l *loop) takeHinted(caps *mediasource.Capabilities, now time.Time) []mediasource.NativeRef {
	var out []mediasource.NativeRef
	for _, ref := range l.hinted {
		if caps.Serves(ref.Kind) && !l.waiting(ref, now) {
			out = append(out, ref)
		}
	}
	l.hinted = nil
	return out
}

// drain reads the hinted roots as a change batch storing no cursor, once
// the store has judged the scope by the snapshot's instance. An invalid
// cursor, as after a scope bump, drops them: the whole pass due at once
// reads every root.
func (l *loop) drain(ctx context.Context) error {
	set, _ := l.s.current()
	snap, err := set.Snapshot(l.src)
	if err != nil || !snap.Probed {
		l.hinted = nil
		return errNoVerdict
	}
	if err := l.confirmScope(ctx, set, snap.Probe.Instance); err != nil {
		l.lostHints(&snap.Probe.Capabilities, l.hinted, time.Now())
		l.hinted = nil
		return err
	}
	if l.invalid {
		l.hinted = nil
		return errNoVerdict
	}
	return l.batch(ctx, set, snap.Probe, false)
}

// watch holds the source's stream open whenever its snapshot declares
// Events, until ctx ends. A connect failing, or a stream ending within
// retryFloor of ready on the Set and instance still in force, waits a
// backoff doubling from retryFloor to retryMax, plus up to a quarter of it
// so sources failing together spread their connects, before the next
// connect; a Set replacing that one, or its snapshot answering as another
// instance, ends the wait.
func (l *loop) watch(ctx context.Context) {
	var backoff time.Duration
	for ctx.Err() == nil {
		set, _ := l.s.current()
		instance, ok := streamed(set, l.src)
		if !ok {
			select {
			case <-ctx.Done():
			case <-l.watchProbed:
			}
			continue
		}
		up, err := l.stream(ctx, set, instance)
		if ctx.Err() != nil {
			return
		}
		if l.replaced(set, instance) || up >= retryFloor {
			backoff = 0
			continue
		}
		backoff = min(max(2*backoff, retryFloor), retryMax)
		wait := backoff + rand.N(backoff/4) //nolint:gosec // G404: retry jitter, no secret
		if err != nil {
			l.s.log.Warn("source.stream.failed", "detail", "the source's push stream failed; polling goes on", "source_id", l.src, "error", errtext.Line(err), "", errtext.Detail(err), "retry_in", wait)
		}
		if l.backOff(ctx, set, instance, wait) {
			backoff = 0
		}
	}
}

// replaced reports whether the Set in force is no longer set or its
// snapshot of the source answers as another instance.
func (l *loop) replaced(set sources, instance string) bool {
	now, _ := l.s.current()
	got, _ := streamed(now, l.src)
	return now != set || got != instance
}

// backOff waits d, until ctx ends or set or instance is replaced; true in
// the last case.
func (l *loop) backOff(ctx context.Context, set sources, instance string, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
			return false
		case <-l.watchProbed:
			if l.replaced(set, instance) {
				return true
			}
		}
	}
}

// streamed answers the Instance of src's snapshot in set, and whether it
// declares Events.
func streamed(set sources, src media.SourceID) (string, bool) {
	snap, err := set.Snapshot(src)
	return snap.Probe.Instance, err == nil && snap.Probed && snap.Probe.Capabilities.Events
}

// stream runs one connect over set to instance: it waits StreamConnect for
// ready, asks the catch-up reconciliation there, and closes the stream once
// set's snapshot loses Events or answers as another instance. It answers how
// long the stream stayed open after ready, 0 when it never got there, and
// the error it ended on.
func (l *loop) stream(ctx context.Context, set sources, instance string) (time.Duration, error) {
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	l.hints.bind(instance)
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- set.Watch(sctx, l.src, func() { close(ready) }, l.hints.push) }()
	end := func() error {
		cancel()
		return <-done
	}
	t := time.NewTimer(mediasource.StreamConnect)
	defer t.Stop()
	select {
	case <-ready:
	case err := <-done:
		select {
		case <-ready:
			l.hints.reconcileNow()
		default:
		}
		return 0, err
	case <-t.C:
		_ = end()
		return 0, errConnectTimeout
	}
	at := time.Now()
	l.hints.reconcileNow()
	for {
		select {
		case err := <-done:
			return time.Since(at), err
		case <-l.watchProbed:
			if got, ok := streamed(set, l.src); !ok || got != instance {
				_ = end()
				return time.Since(at), nil
			}
		}
	}
}
