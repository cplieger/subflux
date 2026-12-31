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
	"github.com/cplieger/subflux/internal/keygate"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/statedb"
)

// The tick.
const (
	// debounce follows a write, so a season pack arrives as one batch.
	debounce      = 5 * time.Second
	rescanTimeout = 30 * time.Second
	pingTimeout   = 10 * time.Second
	// maxAttempts counts a root's transient failures while its source
	// answers Ping; the last one skips that root alone.
	maxAttempts = 6
)

// sink rescans one source's roots as they are written.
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
	// written are the roots heard of and not taken yet; changed is signalled
	// with them.
	written  []media.RootKey
	changed  chan struct{}
	retry    backoff
	attempts int
	mu       sync.Mutex
}

// held is a pending root's Set and its kind's RescanEpoch when collected.
type held struct {
	set   sources
	epoch uint64
}

// batch is the written roots taken and not yet handled: keys still to resolve
// through RootTargets, then refs, the sink's own roots resolved and not
// rescanned yet, refs[0] in progress. A key comes once and a source root's
// items all key under one root, so each ref comes once.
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

func newSink(store feed, log *slog.Logger, id media.SourceID, src sources) *sink {
	return &sink{store: store, log: log, id: id, src: src, pending: map[mediasource.NativeRef]held{}, swapped: make(chan struct{}, 1), changed: make(chan struct{}, 1)}
}

func signal(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

func (s *sink) use(src sources) {
	s.mu.Lock()
	s.src = src
	s.mu.Unlock()
	signal(s.swapped)
}

// add hands the sink written roots; it never blocks.
func (s *sink) add(roots []media.RootKey) {
	s.mu.Lock()
	for _, r := range roots {
		if !slices.Contains(s.written, r) {
			s.written = append(s.written, r)
		}
	}
	s.mu.Unlock()
	signal(s.changed)
}

func (s *sink) take() []media.RootKey {
	s.mu.Lock()
	defer s.mu.Unlock()
	roots := s.written
	s.written = nil
	return roots
}

func (s *sink) source() sources {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.src
}

// run refreshes until ctx ends. The Set is subscribed before any snapshot is
// read, so a probe landing between the two still wakes it.
func (s *sink) run(ctx context.Context) {
	defer func() {
		if s.unwatch != nil {
			s.unwatch()
		}
	}()
	for {
		s.watch()
		if !s.refresh(ctx, &batch{keys: s.take()}) || !s.flush(ctx) || !s.wait(ctx) {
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

// wait returns once a root was written and the debounce has passed,
// flushing the pending roots on each change of the source's snapshot
// meanwhile; false once ctx ends.
func (s *sink) wait(ctx context.Context) bool {
	for {
		if s.watch() && !s.flush(ctx) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-s.changed:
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
	return s.refresh(ctx, &b)
}

func compareRefs(a, b mediasource.NativeRef) int {
	return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.ID, b.ID))
}

// refresh handles all of b; false once ctx ends.
func (s *sink) refresh(ctx context.Context, b *batch) bool {
	for !b.done() {
		if !s.step(ctx, b) {
			return false
		}
	}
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
		return s.backOff(ctx, "refresh.targets.unread", "the paths of the folder to read again", err)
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
		s.log.Warn("refresh.rescan.unsure", "detail", "the source may have run the rescan, so it is not sent again", "error", errtext.Line(err), "", errtext.Detail(err))
	case keygate.Waits(err): // the gate has said it in the log
		return httpclient.SleepCtx(ctx, s.retry.next()) == nil
	case !transient(err):
		s.log.Warn("refresh.rescan.failed", "error", errtext.Line(err), "", errtext.Detail(err))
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
		return false, s.backOff(ctx, "refresh.rescan.failed", "the source does not answer", err)
	}
	s.attempts++
	if s.attempts == maxAttempts {
		s.log.Warn("refresh.rescan.given_up", "detail", "the rescan failed on every attempt while the source answered; the root is skipped", "attempts", s.attempts, "error", errtext.Line(err), "", errtext.Detail(err))
		return true, true
	}
	return false, s.backOff(ctx, "refresh.rescan.failed", "the source answers", err)
}

// backOff logs err under name, with why, and waits the next retry delay; false once ctx
// ends, logging nothing.
func (s *sink) backOff(ctx context.Context, name, why string, err error) bool {
	if ctx.Err() != nil {
		return false
	}
	d := s.retry.next()
	s.log.Warn(name, "retry_in", d, "detail", why, "error", errtext.Line(err), "", errtext.Detail(err))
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
