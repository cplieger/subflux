package search

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// The drainer's bounds (8.1).
const (
	// runsInFlight bounds the Scan and Import runs at once.
	runsInFlight = 4
	// itemRunsInFlight bounds the Item runs and manual downloads at once,
	// apart from runsInFlight, so a user's run never waits behind a scan.
	itemRunsInFlight = 4
	// workBatch is how many rows one poll may start.
	workBatch = 16
	// storeRetryFloor and storeRetryMax bound the wait of a row whose run
	// failed, and of a failed poll: the first, doubling to the second.
	storeRetryFloor = time.Second
	storeRetryMax   = time.Minute
	// pollEvery polls for deferred rows coming due.
	pollEvery = time.Minute
	// maxPoll is statedb.NextWork's largest limit.
	maxPoll = 1000
	// closeTimeout bounds closing an engine's adapters, all at once, or the
	// connection test's one: a closed cache's fetch ends with its request's
	// cancellation.
	closeTimeout = 5 * time.Second
)

var errDrainTwice = errtext.New("the work queue's drainer started twice")

// Drain is the one drainer of the work queue and owns every goroutine the
// engine starts until ctx ends; it then waits for them, releases the
// engine's bindings and returns ctx's error. A second call returns an
// error at once.
func (e *Engine) Drain(ctx context.Context) error {
	e.mu.Lock()
	again := e.drained
	e.drained = true
	e.mu.Unlock()
	if again {
		return errDrainTwice
	}
	tick := time.NewTicker(pollEvery)
	defer tick.Stop()
	wake := time.NewTimer(time.Hour)
	defer wake.Stop()
	var polls backoff
	for {
		if after, ok := e.poll(ctx, &polls); ok {
			wake.Reset(after)
		} else {
			wake.Stop()
		}
		select {
		case <-ctx.Done():
			e.stop()
			return ctx.Err()
		case <-e.deps.Store.WorkReady():
		case <-e.done:
		case <-tick.C:
		case <-wake.C:
		}
	}
}

// stop sets the draining flag, so nothing starts another goroutine, ends
// every manual job, drops the handles, waits for the running goroutines,
// closes every adapter, releases every binding and settles the SearchNow
// jobs no run took Interrupted, their Item rows staying for the next engine.
func (e *Engine) stop() {
	e.mu.Lock()
	e.draining = true
	for _, cancel := range e.jobs {
		cancel()
	}
	e.mu.Unlock()
	e.handles.clear()
	_ = e.scans.Wait()
	_ = e.items.Wait()
	e.closeAdapters()
	for i := range e.providers {
		e.providers[i].binding.Release()
	}
	e.mu.Lock()
	var left []*waiter
	for inst, ws := range e.waiters {
		left = append(left, ws...)
		delete(e.waiters, inst)
	}
	e.mu.Unlock()
	e.settleWaiters(left, status.Interrupted, errtext.Code(causeSettingsChanged))
}

// poll starts every due row whose instance is neither running nor waiting
// out a failure, as far as its group has room, and answers when the next
// timed wake is due: a failed poll's retry or the earliest row's wait.
func (e *Engine) poll(ctx context.Context, polls *backoff) (time.Duration, bool) {
	e.mu.Lock()
	limit := min(workBatch+len(e.inFlight)+len(e.retries), maxPoll)
	clear(e.leftSince)
	e.mu.Unlock()
	rows, err := e.next(ctx, limit)
	if err != nil {
		if ctx.Err() != nil {
			return 0, false
		}
		if polls.fail() == 1 {
			e.log.Warn("reading the work queue failed", "err", errtext.Line(err), "error_type", errtext.Type(err))
		}
		return polls.wait, true
	}
	if polls.failures > 0 {
		e.log.Info("reading the work queue recovered", "failures", polls.failures)
		*polls = backoff{}
	}
	now := time.Now()
	for _, w := range rows {
		e.start(ctx, w, now)
	}
	return e.soonest(now)
}

// start runs w on its cause's group unless its instance is running,
// waiting, or ended a run after the poll's read, which may list the row
// that run acknowledged, w is an old video before its turn (oldPace), or
// the group is full; each leaves the row for a later poll, the ended run's
// wake bringing one.
func (e *Engine) start(ctx context.Context, w statedb.Work, now time.Time) {
	e.mu.Lock()
	r := e.retries[w.Inst]
	old := w.Cause == statedb.Scan
	if e.inFlight[w.Inst] || e.leftSince[w.Inst] || r != nil && r.until.After(now) || old && !e.old.ready(now) {
		e.mu.Unlock()
		return
	}
	e.inFlight[w.Inst] = true
	e.old.running = e.old.running || old
	e.mu.Unlock()
	run := func() {
		e.runRow(ctx, w)
		e.mu.Lock()
		e.leaveLocked(w)
		e.leftSince[w.Inst] = true
		e.mu.Unlock()
		// After leaving: a row re-enqueued during the run is startable
		// when this wake's poll reads it.
		select {
		case e.done <- struct{}{}:
		default:
		}
	}
	if w.Cause != statedb.Item {
		if !e.scans.TryGo(func() error { run(); return nil }) {
			e.leave(w)
		}
		return
	}
	select {
	case e.slots <- struct{}{}:
		e.items.Go(func() error {
			defer func() { <-e.slots }()
			run()
			return nil
		})
	default:
		e.leave(w)
	}
}

func (e *Engine) leave(w statedb.Work) {
	e.mu.Lock()
	e.leaveLocked(w)
	e.mu.Unlock()
}

func (e *Engine) leaveLocked(w statedb.Work) {
	delete(e.inFlight, w.Inst)
	if w.Cause == statedb.Scan {
		e.old.running = false
	}
}

// soonest is how long until the first row still waiting out a failure, or
// the next old video, may start. One past its wait needs no timer: a poll
// found it running or its group full, and the run ending wakes the drainer.
func (e *Engine) soonest(now time.Time) (time.Duration, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var first time.Time
	for _, r := range e.retries {
		if r.until.After(now) && (first.IsZero() || r.until.Before(first)) {
			first = r.until
		}
	}
	if e.old.gap > 0 && e.old.next.After(now) && (first.IsZero() || e.old.next.Before(first)) {
		first = e.old.next
	}
	if first.IsZero() {
		return 0, false
	}
	return first.Sub(now), true
}

// backoff is a failure streak's wait: storeRetryFloor, doubling to
// storeRetryMax.
type backoff struct {
	wait     time.Duration
	failures int
}

// fail counts one more failure and answers the streak's length.
func (b *backoff) fail() int {
	b.failures++
	if b.wait == 0 {
		b.wait = storeRetryFloor
	} else {
		b.wait = min(2*b.wait, storeRetryMax)
	}
	return b.failures
}

// closeAdapters closes every adapter at once under one closeTimeout, so the
// shutdown's bound does not grow with the number of providers.
func (e *Engine) closeAdapters() {
	ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
	defer cancel()
	var wg sync.WaitGroup
	for i := range e.providers {
		p := &e.providers[i]
		wg.Go(func() { closeAdapter(ctx, e.log, &p.entry, p.adapter) })
	}
	wg.Wait()
}

// closeAdapter closes a, which Build made a Closer, until ctx ends, logging
// an overrun.
func closeAdapter(ctx context.Context, log *slog.Logger, e *provider.Entry, a provider.Adapter) {
	c, ok := a.(provider.Closer)
	if !ok {
		return
	}
	if err := c.Close(ctx); err != nil {
		log.Warn("a provider's goroutines outlived its close", "provider", e.ID, "error", errtext.Line(err), "error_type", errtext.Type(err))
	}
}
