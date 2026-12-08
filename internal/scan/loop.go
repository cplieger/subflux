package scan

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/status"
)

// loop is one source's state, held by its goroutine alone except q, which
// Start shares under q.mu, and poke and rearm, the signals that wake it.
type loop struct {
	s *Scanner
	q *admission
	// poke asks for a due whole pass now (a request, PassNow); rearm
	// recomputes the next wake (SetSchedule); rekey drops the whole-pass
	// backoff (Reload of a rekeyed edit); probed says the source's
	// snapshot changed.
	poke, rearm, rekey, probed chan struct{}
	// cancel stops the loop and done is closed once it has returned; Run
	// sets both when it starts it.
	cancel context.CancelFunc
	done   chan struct{}

	// confirmedSet and confirmedInstance are the Set and Instance the
	// store last judged the scope by (ConfirmScope); a reload or another
	// Instance is judged again before the next pass.
	confirmedSet      sources
	confirmedInstance string

	// wholeSourceErr is the latest *SourceError a whole pass failed on, nil
	// once one completes; it keeps source:<id> raised between attempts. A
	// pass failed by storage or cancelled leaves it as it was.
	wholeSourceErr *mediasource.SourceError
	// unserved is the Set's Unserved answer at the last probed tick: a
	// setting the source no longer serves, which a good read does not end.
	unserved *mediasource.SourceError

	// retry holds the roots whose read failed while the source still
	// answered, at most one entry per root; it lives in memory, since a
	// restart's boot whole pass covers it.
	retry map[mediasource.NativeRef]retryRoot

	// A whole pass is due, never before backoffUntil, at the scheduled time
	// (firstWhole until wholeFrom is set, then wholeFrom + the whole
	// interval), or once invalid, wholeRetry or a queued request is set.
	started, firstWhole, wholeFrom time.Time
	backoffUntil, lastTick         time.Time

	src media.SourceID

	// cur is the cursor batches read from, read from curInstance over
	// curKinds: the stored one, a whole pass's head, or a failed one's when
	// there was none, which is provisional: batches poll from it but store
	// none. haveCur is false before a fresh source's first whole pass starts
	// and once the cursor is invalidated; batches poll only while the probe
	// declares Changes.
	cur         mediasource.Cursor
	curInstance string
	curKinds    []media.Kind

	firstDelay time.Duration
	// backoff is the latest failed whole pass's wait, 0 after a complete one.
	backoff time.Duration

	// invalid makes a whole pass due at once, which replaces the stored
	// cursor or, failing, deletes it. headless is set by a completed walk
	// that took no head, so a kind gaining Changes walks for its baseline.
	invalid     bool
	headless    bool
	provisional bool
	wholeRetry  bool
	haveCur     bool
	cursorRead  bool
	poked       bool
	// unprobed is set by a tick that found no good probe yet; the next
	// published snapshot starts a tick at once.
	unprobed bool
	// held, under s.mu, is set by Reload before it stops a rekeyed loop it
	// may resume, so run keeps the queued requests.
	held bool
}

func newLoop(s *Scanner, src media.SourceID, firstDelay time.Duration) *loop {
	return &loop{s: s, q: newAdmission(), src: src, firstDelay: firstDelay, retry: map[mediasource.NativeRef]retryRoot{}, poke: make(chan struct{}, 1), rearm: make(chan struct{}, 1), rekey: make(chan struct{}, 1), probed: make(chan struct{}, 1)}
}

// interruptQueued ends every unstarted request Interrupted, so none waits
// on a loop that no longer runs.
func (l *loop) interruptQueued() {
	for _, id := range l.q.takeQueued() {
		l.s.status.Update(id, func(j *status.Job) { j.State, j.Outcome = status.Done, status.Interrupted })
	}
}

// signal wakes the loop on c without blocking; wakes coalesce.
func signal(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// run ticks the source until ctx ends, then ends its unstarted requests
// Interrupted unless Reload holds it. Each tick starts after the previous
// one ended, so its passes never overlap.
func (l *loop) run(ctx context.Context) {
	defer func() {
		l.s.mu.Lock()
		held := l.held
		l.s.mu.Unlock()
		if !held {
			l.interruptQueued()
		}
	}()
	if l.started.IsZero() {
		l.started = time.Now()
		l.firstWhole = l.started.Add(l.firstDelay)
		l.s.metrics.mark(l.src, l.started)
	}
	for {
		_, sched := l.s.current()
		now := time.Now()
		at := l.nextWake(now, sched)
		if !at.After(now) {
			l.poked = false
			err := l.tick(ctx, now)
			if ctx.Err() != nil {
				return
			}
			l.reconcileSource(err)
			continue
		}
		t := time.NewTimer(at.Sub(now))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		case <-l.poke:
			t.Stop()
			l.poked = true
		case <-l.rearm:
			t.Stop()
		case <-l.rekey:
			t.Stop()
			l.backoff, l.backoffUntil = 0, time.Time{}
		case <-l.probed:
			t.Stop()
			if l.unprobed {
				l.lastTick = time.Time{}
			}
		}
	}
}

// nextWake is the next change tick, or a due whole pass when sooner; at once
// before the first tick and after a probe a tick waited for. A whole
// pass due before the latest tick began, which that tick could not run,
// waits for the next tick unless a poke asks for it, so a failing probe
// never spins the loop.
func (l *loop) nextWake(now time.Time, sched mediasource.Schedule) time.Time {
	if l.lastTick.IsZero() {
		return now
	}
	at := l.lastTick.Add(sched.Change)
	if w := l.wholeDueAt(sched); w.Before(at) && (w.After(l.lastTick) || l.poked) {
		at = w
	}
	return at
}

// wholeDueAt is when the next whole pass is due.
func (l *loop) wholeDueAt(sched mediasource.Schedule) time.Time {
	at := l.scheduledAt(sched)
	if l.invalid || l.wholeRetry || l.q.pendingWhole() {
		at = time.Time{}
	}
	if l.backoffUntil.After(at) {
		at = l.backoffUntil
	}
	return at
}

func (l *loop) scheduledAt(sched mediasource.Schedule) time.Time {
	if l.wholeFrom.IsZero() {
		return l.firstWhole
	}
	return l.wholeFrom.Add(sched.Whole)
}

// due is what makes a whole pass due now; the zero due is not due.
type due struct{ schedule, invalid, retry, requested bool }

// system reports whether the pass carries a SystemOwner job: anything but
// queued requests made it due.
func (d due) system() bool { return d.schedule || d.invalid || d.retry }

func (d due) any() bool { return d.system() || d.requested }

func (l *loop) wholeDue(now time.Time, sched mediasource.Schedule) due {
	if now.Before(l.backoffUntil) {
		return due{}
	}
	d := due{schedule: !now.Before(l.scheduledAt(sched)), invalid: l.invalid, retry: l.wholeRetry}
	l.q.mu.Lock()
	d.requested = len(l.q.whole) > 0
	d.schedule = d.schedule || l.q.passNow
	l.q.mu.Unlock()
	return d
}

// tick probes the source, reads the stored cursor once, then runs a due
// whole pass or else a change batch on the probed snapshot, and answers the
// error it ended on. A failed probe or cursor read ends the tick, as does a
// source with no good probe yet, on its first probe's failure once that
// failure is published.
func (l *loop) tick(ctx context.Context, now time.Time) error {
	l.lastTick = now
	set, sched := l.s.current()
	snap, err := set.Snapshot(l.src)
	l.unprobed = err == nil && !snap.Probed
	if err != nil {
		return errNoVerdict
	}
	if !snap.Probed {
		if se, ok := errors.AsType[*mediasource.SourceError](snap.Err); ok {
			return se
		}
		return errNoVerdict
	}
	if snap, err = l.probe(ctx, set); err != nil {
		return err
	}
	l.unserved = set.Unserved(l.src)
	if err := l.confirmScope(ctx, set, snap.Probe.Instance); err != nil {
		return err
	}
	if kinds := snap.Probe.Capabilities.CursorKinds(); len(kinds) > 0 {
		if err := l.readCursor(ctx); err != nil {
			return err
		}
		l.checkCoverage(kinds)
	}
	if d := l.wholeDue(time.Now(), sched); d.any() {
		return l.whole(ctx, set, snap.Probe, d)
	}
	return l.batch(ctx, set, snap.Probe)
}

// confirmScope has the store judge the source's scope by instance once per
// Set and Instance. A bump dropped the stored cursor and hid every older
// row, so the loop forgets its cursor and retry set and walks at once.
func (l *loop) confirmScope(ctx context.Context, set sources, instance string) error {
	if l.confirmedSet == set && l.confirmedInstance == instance {
		return nil
	}
	bumped, err := l.s.store.ConfirmScope(ctx, l.src, instance)
	if err != nil {
		if ctx.Err() == nil {
			l.s.log.Warn("scan: cannot confirm the source's scope", "source", l.src, "error", errtext.Line(err))
		}
		return err
	}
	l.confirmedSet, l.confirmedInstance = set, instance
	if bumped {
		l.s.log.Info("scan: the source answers as another instance; a whole pass reads it again", "source", l.src)
		l.invalidate()
		l.cursorRead, l.headless = true, false
		clear(l.retry)
		if l.s.bumped != nil {
			l.s.bumped(ctx, l.src)
		}
	}
	return nil
}

// readCursor takes the stored cursor the first time the source declares
// Changes.
func (l *loop) readCursor(ctx context.Context) error {
	if l.cursorRead {
		return nil
	}
	c, found, err := l.s.store.SourceCursor(ctx, l.src)
	if err != nil {
		if ctx.Err() == nil {
			l.s.log.Warn("scan: cannot read the stored cursor", "source", l.src, "error", errtext.Line(err))
		}
		return err
	}
	l.cursorRead = true
	if found && !c.Cursor.IsZero() {
		l.cur, l.curInstance, l.curKinds, l.haveCur = c.Cursor, c.Instance, c.Kinds, true
	}
	return nil
}

// checkCoverage invalidates a cursor covering other kinds than the probe's
// change cursor, and the missing one of a source whose last walk took no
// head, since nothing marks where polling would start. A cursor of another
// instance never reaches it: confirmScope's bump dropped it.
func (l *loop) checkCoverage(kinds []media.Kind) {
	if l.haveCur && !slices.Equal(l.curKinds, kinds) {
		l.s.log.Info("scan: the stored cursor covers other kinds; a whole pass replaces it", "source", l.src)
		l.invalidate()
	}
	if !l.haveCur && l.headless {
		l.invalid = true
	}
}

// invalidate drops the cursor and makes a whole pass due.
func (l *loop) invalidate() {
	l.invalid, l.haveCur, l.provisional = true, false, false
	l.cur, l.curInstance, l.curKinds = mediasource.Cursor{}, "", nil
}
