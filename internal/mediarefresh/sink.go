package mediarefresh

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/statedb"
)

// The tick.
const (
	// debounce follows a feed wake, so a season pack arrives as one batch.
	debounce      = 5 * time.Second
	rescanTimeout = 30 * time.Second
	pingTimeout   = 10 * time.Second
	// maxAttempts counts a root's transient failures while its source
	// answers Ping; the last one skips that root alone.
	maxAttempts = 6
)

// sink rescans one source's roots as the feed reports them written.
type sink struct {
	store  feed
	log    *slog.Logger
	src    sources
	cancel context.CancelFunc
	done   chan struct{}
	// watched is the Set whose Subscribe channel probed is; probed is nil
	// once that Set closed it.
	watched sources
	probed  <-chan media.SourceID
	unwatch func()
	// swapped is signalled by use, so wait subscribes to the new Set.
	swapped chan struct{}
	// pending holds the written roots seen while the source was unprobed,
	// each with the Set and RescanEpoch it was seen under.
	pending map[mediasource.NativeRef]held
	id      media.SourceID
	// cur is the feed position through which every written root is handled.
	cur      Position
	retry    backoff
	attempts int
	mu       sync.Mutex
}

// held is a pending root's Set and its kind's RescanEpoch when collected.
type held struct {
	set   sources
	epoch uint64
}

// batch is one Since answer's written roots not yet handled: keys still to
// resolve through RootTargets, then refs, the sink's own roots resolved and
// not rescanned yet, refs[0] in progress. Since lists each key once and a
// source root's items all key under one root, so each ref comes once.
type batch struct {
	keys []media.RootKey
	refs []mediasource.NativeRef
}

func (b *batch) done() bool { return len(b.keys) == 0 && len(b.refs) == 0 }

// resolve replaces keys[0] with the sink's own roots among its targets.
func (b *batch) resolve(id media.SourceID, targets []statedb.RootTarget) {
	b.keys = b.keys[1:]
	for _, t := range targets {
		if t.Source == id {
			b.refs = append(b.refs, t.Root)
		}
	}
}

// newSink is a sink of id handling every root written after at.
func newSink(store feed, log *slog.Logger, id media.SourceID, src sources, at Position) *sink {
	return &sink{store: store, log: log, id: id, src: src, cur: at, pending: map[mediasource.NativeRef]held{}, swapped: make(chan struct{}, 1)}
}

func (s *sink) use(src sources) {
	s.mu.Lock()
	s.src = src
	s.mu.Unlock()
	select {
	case s.swapped <- struct{}{}:
	default:
	}
}

func (s *sink) source() sources {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.src
}

// run refreshes until ctx ends. A first Since from the zero Position is
// Full, so the sink starts at the head. Changed is read before each Since
// and the Set subscribed before any snapshot is read, so a commit or probe
// landing between the two still wakes it.
func (s *sink) run(ctx context.Context) {
	defer func() {
		if s.unwatch != nil {
			s.unwatch()
		}
	}()
	for {
		s.watch()
		changed := s.store.Changed()
		d, ok := s.since(ctx)
		if !ok || !s.refresh(ctx, &d) || !s.flush(ctx) || !s.wait(ctx, changed) {
			return
		}
	}
}

// watch subscribes to the sink's current Set unless it already has,
// answering whether it subscribed now.
func (s *sink) watch() bool {
	src := s.source()
	if src == s.watched {
		return false
	}
	if s.unwatch != nil {
		s.unwatch()
	}
	s.watched = src
	s.probed, s.unwatch = src.Subscribe()
	return true
}

// wait returns once the feed has changed and the debounce has passed,
// flushing the pending roots on each change of the source's snapshot
// meanwhile; false once ctx ends.
func (s *sink) wait(ctx context.Context, changed <-chan struct{}) bool {
	for {
		if s.watch() && !s.flush(ctx) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-changed:
			return httpclient.SleepCtx(ctx, debounce) == nil
		case <-s.swapped:
		case id, open := <-s.probed:
			if !open {
				s.probed = nil
				continue
			}
			if id == s.id && !s.flush(ctx) {
				return false
			}
		}
	}
}

// flush sends each pending root whose Set's good probe declares Rescan for
// its kind with the RescanEpoch it was collected under, and drops each one
// that Set's probe declares no Rescan for or that a confirmed false outdated.
// A root of a replaced Set never probed is collected again under the
// current one. False once ctx ends.
func (s *sink) flush(ctx context.Context) bool {
	var b batch
	for _, ref := range slices.SortedFunc(maps.Keys(s.pending), compareRefs) {
		h := s.pending[ref]
		snap, err := h.set.Snapshot(s.id)
		switch {
		case err != nil:
			delete(s.pending, ref)
		case snap.Probed:
			if snap.Probe.Capabilities.Kinds[ref.Kind].Rescan && snap.RescanEpoch[ref.Kind] == h.epoch {
				b.refs = append(b.refs, ref)
			}
			delete(s.pending, ref)
		case h.set != s.source():
			delete(s.pending, ref)
			b.refs = append(b.refs, ref)
		}
	}
	for !b.done() {
		if !s.step(ctx, &b) {
			return false
		}
	}
	return true
}

func compareRefs(a, b mediasource.NativeRef) int {
	return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.ID, b.ID))
}

// since reads the feed after the cursor, retrying a failed read on the
// backoff and counting nothing; false once ctx ends.
func (s *sink) since(ctx context.Context) (statedb.Delta, bool) {
	for {
		d, err := s.store.Since(ctx, s.cur.Epoch, s.cur.Rev)
		if err == nil {
			s.retry.reset()
			return d, true
		}
		if !s.backOff(ctx, "reading the change feed failed", err) {
			return statedb.Delta{}, false
		}
	}
}

// refresh handles d's written roots, then moves the cursor to d's revision;
// a Full d moves it to the head, refreshes nothing and drops the pending
// roots, the source's own scan covering the gap. False once ctx ends, the
// cursor kept.
func (s *sink) refresh(ctx context.Context, d *statedb.Delta) bool {
	if d.Full {
		clear(s.pending)
	} else {
		b := batch{keys: d.Written}
		for !b.done() {
			if !s.step(ctx, &b) {
				return false
			}
		}
	}
	s.cur = Position{Epoch: d.Epoch, Rev: d.Rev}
	return true
}

// step resolves b's next key, retrying a failed read on the backoff and
// counting nothing, or rescans its next ref; false once ctx ends.
func (s *sink) step(ctx context.Context, b *batch) bool {
	if ctx.Err() != nil {
		return false
	}
	if len(b.refs) > 0 {
		return s.rescan(ctx, b)
	}
	targets, err := s.store.RootTargets(ctx, b.keys[0])
	if err != nil {
		return s.backOff(ctx, "reading the targets of root "+b.keys[0].String()+" failed", err)
	}
	s.retry.reset()
	b.resolve(s.id, targets)
	return true
}

// rescan makes one attempt at b.refs[0], moving past it unless a transient
// failure keeps it for a retry, and consumes a held entry of that root, so
// a flush does not send it again; false once ctx ends.
func (s *sink) rescan(ctx context.Context, b *batch) bool {
	ref, src := b.refs[0], s.source()
	var err error
	switch snap, serr := src.Snapshot(s.id); {
	case serr != nil:
	case !snap.Probed:
		s.pending[ref] = held{set: src, epoch: snap.RescanEpoch[ref.Kind]}
	case snap.Probe.Capabilities.Kinds[ref.Kind].Rescan:
		delete(s.pending, ref)
		err = within(ctx, rescanTimeout, func(c context.Context) error { return src.Rescan(c, s.id, ref) })
	}
	switch {
	case ctx.Err() != nil:
		return false
	case err == nil:
	case errors.Is(err, mediasource.ErrRescanOutcomeUnknown):
		s.log.Warn("the source may have run the rescan, so it is not sent again", "error", errtext.Line(err), "error_type", errtext.Type(err))
	case !transient(err):
		s.log.Warn("the rescan failed", "error", errtext.Line(err), "error_type", errtext.Type(err))
	default:
		skip, ok := s.unanswered(ctx, src, err)
		if !ok || !skip {
			return ok
		}
	}
	b.refs = b.refs[1:]
	s.attempts = 0
	s.retry.reset()
	return true
}

// unanswered pings the source after the current root's transient failure,
// err. A failed ping is an outage, counting nothing; an answered one counts
// one of the root's attempts, the last skipping it. Unless skipping, it waits the backoff. ok
// is false once ctx ends.
func (s *sink) unanswered(ctx context.Context, src sources, err error) (skip, ok bool) {
	perr := within(ctx, pingTimeout, func(c context.Context) error { _, perr := src.Probe(c, s.id); return perr })
	switch {
	case ctx.Err() != nil:
		return false, false
	case perr != nil:
		return false, s.backOff(ctx, "a root's rescan failed and the source does not answer", err)
	}
	s.attempts++
	if s.attempts == maxAttempts {
		s.log.Warn("the rescan failed on every attempt while the source answered; the root is skipped", "attempts", s.attempts, "error", errtext.Line(err), "error_type", errtext.Type(err))
		return true, true
	}
	return false, s.backOff(ctx, "a root's rescan failed while the source answered", err)
}

// backOff logs what failed and waits the next retry delay; false once ctx
// ends, logging nothing.
func (s *sink) backOff(ctx context.Context, what string, err error) bool {
	if ctx.Err() != nil {
		return false
	}
	d := s.retry.next()
	s.log.Warn(what+"; retrying", "in", d, "error", errtext.Line(err), "error_type", errtext.Type(err))
	return httpclient.SleepCtx(ctx, d) == nil
}

// transient is a source's Unreachable failure, the only one a retry can
// change.
func transient(err error) bool {
	var se *mediasource.SourceError
	return errors.As(err, &se) && se.Cause == mediasource.Unreachable
}

// within runs f under ctx bounded to d.
func within(ctx context.Context, d time.Duration, f func(context.Context) error) error {
	c, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	return f(c)
}
