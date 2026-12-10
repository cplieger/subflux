package scan

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// maxHints bounds a source's queue of pushed roots.
const maxHints = 256

var errConnectTimeout = errtext.New("scan: the push stream did not open in time")

// hints is a source's queue of pushed changes: its stream pushes, its loop
// takes. reconcile asks one reconciliation of the source.
type hints struct {
	queued    map[mediasource.NativeRef]struct{}
	wake      chan struct{}
	roots     []mediasource.NativeRef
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

// take empties the queue, answering its roots and whether a
// reconciliation was asked.
func (q *hints) take() (roots []mediasource.NativeRef, reconcile bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	roots, reconcile = q.roots, q.reconcile
	q.roots, q.reconcile = nil, false
	clear(q.queued)
	return roots, reconcile
}

// takeHints moves the pushed roots to the loop's hinted list; a
// reconciliation makes a tick due at once, its poll covering the
// cursor-covered kinds, and marks a gap for the walk-only kinds.
func (l *loop) takeHints(now time.Time) {
	roots, reconcile := l.hints.take()
	for _, ref := range roots {
		l.hinted = appendNew(l.hinted, ref)
	}
	if reconcile {
		l.lastTick, l.gapAt = time.Time{}, now
	}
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
// retryFloor of ready on the Set still in force, waits a backoff doubling
// from retryFloor to retryMax before the next connect.
func (l *loop) watch(ctx context.Context) {
	var backoff time.Duration
	for ctx.Err() == nil {
		set, _ := l.s.current()
		if !streams(set, l.src) {
			select {
			case <-ctx.Done():
			case <-l.watchProbed:
			}
			continue
		}
		up, err := l.stream(ctx, set)
		if ctx.Err() != nil {
			return
		}
		if now, _ := l.s.current(); up >= retryFloor || now != set {
			backoff = 0
			continue
		}
		backoff = min(max(2*backoff, retryFloor), retryMax)
		if err != nil {
			l.s.log.Warn("scan: the source's push stream failed; polling goes on", "source", l.src, "error", errtext.Line(err), "retry_in", backoff)
		}
		t := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
		case <-t.C:
		}
		t.Stop()
	}
}

// streams reports whether src's snapshot in set declares Events.
func streams(set sources, src media.SourceID) bool {
	snap, err := set.Snapshot(src)
	return err == nil && snap.Probed && snap.Probe.Capabilities.Events
}

// stream runs one connect over set: it waits StreamConnect for ready, asks
// the catch-up reconciliation there, and closes the stream once set's
// snapshot loses Events. It answers how long the stream stayed open after
// ready, 0 when it never got there, and the error it ended on.
func (l *loop) stream(ctx context.Context, set sources) (time.Duration, error) {
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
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
			if !streams(set, l.src) {
				_ = end()
				return time.Since(at), nil
			}
		}
	}
}
