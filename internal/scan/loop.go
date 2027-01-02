package scan

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/turn"
)

// loop is one source's state, held by its goroutine alone except q, which
// Start shares under q.mu, hints, which its stream fills under hints.mu,
// and the signals that wake it.
type loop struct {
	s     *Scanner
	q     *admission
	hints *hints
	// poke asks for a due whole pass now (a request, Rewalk); rearm
	// recomputes the next wake (SetSchedule); rekey drops the whole-pass
	// and tick backoffs (Reload of a rekeyed edit); probed says the
	// source's snapshot changed.
	poke, rearm, rekey, probed chan struct{}
	// turn is late once a read has hung.
	turn turn.Loop
	// watchProbed is probed's twin for the stream, which waits on it.
	watchProbed chan struct{}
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
	// gapErr is the latest *SourceError a walk of the walk-only kinds alone
	// failed on, nil once one or a whole pass completes.
	gapErr *mediasource.SourceError
	// tickErr is the failure the latest tick with a verdict ended on.
	tickErr *mediasource.SourceError
	// stored are the store's conditions for the source, read again once
	// storedStale says a write since may have moved them.
	stored []condition
	// storedHeld are the titles the store keeps for an order nobody can tell now,
	// read with stored, and noOrder those and the ones no read has got yet.
	storedHeld map[mediasource.NativeRef]string
	noOrder    atomic.Pointer[[]string]
	nextWhole  atomic.Int64 // when the next whole pass is due, in Unix ms

	// retry holds the roots whose read failed while the source still
	// answered, at most one entry per root; it lives in memory, since a
	// restart's boot whole pass covers it.
	retry map[mediasource.NativeRef]retryRoot
	// hinted are the pushed roots taken from hints and not yet read.
	hinted []mediasource.NativeRef
	// rereads are the roots Reread queued that no pass has ended yet: each
	// batch reads them, less those waiting in the retry set.
	rereads map[mediasource.NativeRef]struct{}

	// A whole pass is due, never before backoffUntil, at the scheduled time
	// (firstWhole until wholeFrom is set, then the schedule's next after
	// wholeFrom), or once invalid, wholeRetry or a queued request is set.
	started, firstWhole, wholeFrom time.Time
	lastWhole                      time.Time // the end of the last one before this start, zero for none
	backoffUntil, lastTick         time.Time
	// gapAt is the latest gap no walk of the walk-only kinds has started
	// since, zero when none; gapWalked is when the last walk a gap made due
	// started, which bounds them to one per whole interval. A failed walk of
	// those kinds alone leaves gapWalked as it was and waits until
	// gapRetryAt, gapBackoff after it.
	gapAt, gapWalked, gapRetryAt time.Time
	tickFailedAt                 time.Time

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
	// backoff is the latest failed whole pass's wait, 0 after a complete one;
	// gapBackoff is the walk-only kinds' alone. tickBackoff is the wait
	// after tickFailedAt, when a tick failed before its walk could start (the
	// probe, the scope or the cursor read), and holds every tick; 0 once a
	// tick reaches its walk or a good probe answers after the failure.
	backoff, gapBackoff, tickBackoff time.Duration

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
	unprobed    bool
	storedStale bool
	// shrunk is since when the whole passes end on a list which has lost most
	// of its titles, zero for not. It is believed once somebody asks for a scan
	// or it has said so for shrunkFor.
	shrunk time.Time
	// held, under s.mu, is set by Reload before it stops a rekeyed loop it
	// may resume, so run keeps the queued requests.
	held bool
}

func newLoop(s *Scanner, src media.SourceID, firstDelay time.Duration) *loop {
	return &loop{
		s: s, q: newAdmission(), hints: newHints(), src: src, firstDelay: firstDelay, retry: map[mediasource.NativeRef]retryRoot{},
		rereads: map[mediasource.NativeRef]struct{}{},
		poke:    make(chan struct{}, 1), rearm: make(chan struct{}, 1), rekey: make(chan struct{}, 1), probed: make(chan struct{}, 1),
		watchProbed: make(chan struct{}, 1),
	}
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
// Interrupted unless Reload holds it. It takes the pushed roots before each
// turn, so a due tick's batch reads them, and reads them alone between
// ticks. Each tick or read starts after the previous one ended, so its
// passes never overlap.
func (l *loop) run(ctx context.Context) {
	l.turned()
	defer l.turn.Rest()
	defer func() {
		l.s.mu.Lock()
		held := l.held
		l.s.mu.Unlock()
		if !held {
			l.interruptQueued()
			l.forgetPlace(ctx)
		}
	}()
	if l.started.IsZero() {
		l.started = time.Now()
		l.firstWhole = l.started.Add(l.firstDelay)
		l.seedMetrics(ctx)
	}
	l.storedStale = true
	l.reconcileSource(ctx, errNoVerdict)
	for {
		l.turned()
		_, sched := l.s.current()
		now := time.Now()
		select {
		case <-l.hints.wake:
			l.takeHints(now)
		default:
		}
		at := l.nextWake(now, sched)
		l.nextWhole.Store(l.wholeDueAt(sched).UnixMilli())
		var err error
		switch {
		case !at.After(now):
			l.poked = false
			err = l.tick(ctx, now)
		case len(l.hinted) > 0:
			err = l.drain(ctx)
		default:
			if !l.wait(ctx, at.Sub(now)) {
				return
			}
			continue
		}
		if ctx.Err() != nil {
			return
		}
		l.reconcileSource(ctx, err)
	}
}

// forgetPlace has the next start read everything when titles whose read has failed are
// still to be read again: they stand in memory alone, and with an hour no start reads them
// otherwise.
func (l *loop) forgetPlace(ctx context.Context) {
	if _, sched := l.s.current(); sched.Zone == nil || len(l.retry) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := l.s.store.DropCursor(ctx, l.src); err != nil {
		l.s.log.Warn("scan.cursor.undeleted", "detail", "titles that could not be read wait for the next full scan", "source_id", l.src, "error", errtext.Line(err), "", errtext.Detail(err))
	}
}

// seedMetrics has the series of the source go on where they were before a restart, and
// notes when its last whole pass ended.
func (l *loop) seedMetrics(ctx context.Context) {
	last, err := l.s.store.ReadWhole(ctx, l.src)
	if err != nil && ctx.Err() == nil {
		l.s.log.Warn("scan.cursor.unread", "detail", "the time of the last full scan is not known, so its alert counts from now", "source_id", l.src, "error", errtext.Line(err), "", errtext.Detail(err))
	}
	l.lastWhole = last
	l.s.metrics.begun(l.src, l.started, last)
}

// turned says that the loop goes on to the next title.
func (l *loop) turned() { l.turn.Next(turnLease) }

// wait sleeps d or until a signal wakes the loop, applying it; false once
// ctx ends.
func (l *loop) wait(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	l.turn.Next(d + turnLease)
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
	case <-l.poke:
		l.poked = true
	case <-l.rearm:
	case <-l.rekey:
		l.backoff, l.backoffUntil, l.tickBackoff = 0, time.Time{}, 0
	case <-l.probed:
		if l.unprobed {
			l.lastTick = time.Time{}
		}
		set, _ := l.s.current()
		if snap, err := set.Snapshot(l.src); err == nil && snap.Probed && snap.Err == nil && snap.ProbedAt.After(l.tickFailedAt) {
			l.tickBackoff = 0
		}
	case <-l.hints.wake:
		l.takeHints(time.Now())
	}
	return true
}

// nextWake is the next change tick, or a due whole pass or gap walk when
// sooner; at once before the first tick, after a probe a tick waited for
// and at a reconciliation; otherwise never before a failed tick's backoff
// ends.
// A pass due before the latest tick began, which that tick could not run,
// waits for the next tick unless a poke asks for a whole one, so a failing
// probe never spins the loop.
func (l *loop) nextWake(now time.Time, sched mediasource.Schedule) time.Time {
	if l.lastTick.IsZero() {
		return now
	}
	at := l.lastTick.Add(sched.Change)
	if w := l.wholeDueAt(sched); w.Before(at) && (w.After(l.lastTick) || l.poked) {
		at = w
	}
	if g, ok := l.gapDueAt(sched); ok && g.Before(at) && g.After(l.lastTick) {
		at = g
	}
	if r := l.tickFailedAt.Add(l.tickBackoff); l.tickBackoff > 0 && r.After(at) {
		at = r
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
	return sched.Next(l.wholeFrom)
}

// due is what makes a whole pass due now; the zero due is not due.
// reconcile is a gap's walk, never made due by wholeDue.
type due struct{ schedule, invalid, retry, requested, reconcile bool }

// system reports whether the pass carries a SystemOwner job: anything but
// queued requests made it due.
func (d due) system() bool { return d.schedule || d.invalid || d.retry || d.reconcile }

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
// whole pass or else a change batch, then a due gap walk on the probed
// snapshot, and answers the first error. A failed probe ends the tick, as
// does a source with no good probe yet, on its first probe's failure once
// that failure is published; a failed cursor read skips to the gap walk,
// which reads no cursor. A failed probe, scope check or cursor read steps
// the tick backoff.
func (l *loop) tick(ctx context.Context, now time.Time) (err error) {
	probed := false
	defer func() { l.markReach(ctx, probed, err) }()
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
		l.tickFailed(ctx, err)
		return err
	}
	probed = true
	l.unserved = set.Unserved(l.src)
	if err = l.confirmScope(ctx, set, snap.Probe.Instance); err != nil {
		l.tickFailed(ctx, err)
		return err
	}
	if err = l.readCursorOf(ctx, snap.Probe.Capabilities.CursorKinds()); err != nil {
		l.tickFailed(ctx, err)
	} else {
		l.tickBackoff = 0
		if d := l.wholeDue(time.Now(), sched); d.any() {
			return l.whole(ctx, set, snap.Probe, d, nil)
		}
		err = l.batch(ctx, set, snap.Probe, true)
	}
	if ctx.Err() != nil {
		return err
	}
	if kinds, ok := l.gapWalk(time.Now(), sched, &snap.Probe.Capabilities); ok {
		return cmp.Or(err, l.whole(ctx, set, snap.Probe, due{reconcile: true}, kinds))
	}
	return err
}

// tickFailed steps the tick backoff from now unless ctx ended. A refused key that waits
// is tried as soon as its wait is over.
func (l *loop) tickFailed(ctx context.Context, err error) {
	if ctx.Err() != nil {
		return
	}
	l.tickBackoff = min(max(2*l.tickBackoff, retryFloor), retryMax)
	l.tickFailedAt = time.Now()
	if se, ok := errors.AsType[*mediasource.SourceError](err); ok && !se.RetryAt.IsZero() {
		l.tickBackoff = max(se.RetryAt.Sub(l.tickFailedAt), time.Nanosecond)
	}
}

// readCursorOf reads the stored cursor and checks kinds' coverage, reading
// nothing when no kind has a cursor.
func (l *loop) readCursorOf(ctx context.Context, kinds []media.Kind) error {
	if len(kinds) == 0 {
		l.goOn()
		return nil
	}
	if err := l.readCursor(ctx); err != nil {
		return err
	}
	l.checkCoverage(kinds)
	return nil
}

// markReach sets source_reachable once per tick, so no scrape reads a
// probe's 1 between it and a later failure of the same tick: 0 when the
// tick ended on a failure that reached no usable API (no answer, a refused
// credential, a 404 or web page at the address, an unreadable answer), the
// first probe's published failure included; 1 when its probe answered and
// nothing after it failed so. A tick with no verdict or cancelled leaves it,
// so the series is absent until the source's first attempt ends.
func (l *loop) markReach(ctx context.Context, probed bool, err error) {
	if ctx.Err() != nil {
		return
	}
	if se, ok := errors.AsType[*mediasource.SourceError](err); ok {
		switch se.Cause {
		case mediasource.Unreachable, mediasource.Unauthorized, mediasource.NotFound, mediasource.Protocol:
			l.s.metrics.reach(l.src, false)
			return
		case mediasource.Unsupported, mediasource.UnknownSource, mediasource.Expired, mediasource.Shrunk:
			// these say nothing of the source's reach: the probe decides below
		}
	}
	if probed {
		l.s.metrics.reach(l.src, true)
	}
}

// gapDueAt is when a pending gap's walk is due: at the gap, a whole
// interval after the last such walk started, or at a failed one's retry,
// whichever is latest; false while no gap is pending or a whole pass is,
// which starts after the gap and so covers it.
func (l *loop) gapDueAt(sched mediasource.Schedule) (time.Time, bool) {
	if l.gapAt.IsZero() || l.wholeFrom.IsZero() || l.invalid || l.wholeRetry || l.q.pendingWhole() {
		return time.Time{}, false
	}
	at := later(l.gapAt, l.gapRetryAt)
	if l.gapWalked.IsZero() {
		return at, true
	}
	return later(at, l.gapWalked.Add(sched.Whole)), true
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// gapWalk answers whether a gap's walk is due at now and the kinds it
// walks: the served kinds without Changes, nil when that is every kind, a
// whole pass. With no such kind the gap is dropped, the poll covering it.
func (l *loop) gapWalk(now time.Time, sched mediasource.Schedule, caps *mediasource.Capabilities) ([]media.Kind, bool) {
	at, ok := l.gapDueAt(sched)
	if !ok || now.Before(at) {
		return nil, false
	}
	served := caps.Served()
	kinds := slices.DeleteFunc(slices.Clone(served), func(k media.Kind) bool { return caps.Kinds[k].Changes })
	switch len(kinds) {
	case 0:
		l.gapAt = time.Time{}
		return nil, false
	case len(served):
		return nil, true
	}
	return kinds, true
}

// confirmScope has the store judge the source's scope by instance once per
// Set and Instance. A bump dropped the stored cursor and hid every older
// row, so the loop forgets its cursor and retry set and walks at once.
func (l *loop) confirmScope(ctx context.Context, set sources, instance string) error {
	if l.confirmedSet == set && l.confirmedInstance == instance {
		return nil
	}
	bumped, err := l.s.store.ConfirmScope(ctx, l.src, set.Number(l.src), instance)
	if err != nil {
		if ctx.Err() == nil {
			l.s.log.Warn("source.scope.unconfirmed", "source_id", l.src, "error", errtext.Line(err), "", errtext.Detail(err))
		}
		return err
	}
	l.confirmedSet, l.confirmedInstance = set, instance
	if bumped {
		l.storedStale = true
		l.s.log.Info("source.instance.changed", "detail", "the source answers as another instance; a whole pass reads it again", "source_id", l.src)
		l.invalidate()
		l.cursorRead, l.headless = true, false
		clear(l.retry)
		clear(l.rereads)
		l.hinted = nil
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
			l.s.log.Warn("scan.cursor.unread", "source_id", l.src, "error", errtext.Line(err), "", errtext.Detail(err))
		}
		return err
	}
	l.cursorRead = true
	if found && !c.Position.IsZero() {
		l.cur, l.curInstance, l.curKinds, l.haveCur = c.Position, c.Proof, c.Kinds, true
		l.goOn()
	}
	return nil
}

// goOn has a timetable with an hour go on after a start where it was: a restart by day
// begins no whole pass, and one that was missed is due. A source that has lost its place in
// its own changes never comes here, since only a whole pass finds it again.
func (l *loop) goOn() {
	if _, sched := l.s.current(); sched.Zone != nil && l.wholeFrom.IsZero() {
		l.wholeFrom = l.lastWhole
	}
}

// checkCoverage invalidates a cursor covering other kinds than the probe's
// change cursor, and the missing one of a source whose last walk took no
// head, since nothing marks where polling would start. A cursor of another
// instance never reaches it: confirmScope's bump dropped it.
func (l *loop) checkCoverage(kinds []media.Kind) {
	if l.haveCur && !slices.Equal(l.curKinds, kinds) {
		l.s.log.Info("scan.cursor.partial", "detail", "the stored change cursor covers other kinds; a whole pass replaces it", "source_id", l.src)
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
