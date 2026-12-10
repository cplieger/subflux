package mediasource

import (
	"context"
	"sync"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
)

// StreamConnect bounds a Watch's connection setup, from the call to ready;
// the open stream itself has no overall bound.
const StreamConnect = 30 * time.Second

// Watch holds the source's push stream open, passing on ready once and
// each hint the adapter emits that names exactly one of a root or a gap,
// the root by the identity rule. It answers nil when the stream ends or the
// Set closes, Protocol, ending the stream at once, for any other hint, and
// otherwise the adapter's error as every Set call maps it, ctx's
// cancellation and a passed deadline's Unreachable included. ready and emit
// are never called concurrently, nor after Watch returns.
func (s *Set) Watch(ctx context.Context, id media.SourceID, ready func(), emit func(Hint)) error {
	a, err := s.call(ctx, id, "Watch", func(c *Capabilities) bool { return c.Events })
	if err != nil {
		return err
	}
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.ctx, cancel)()
	st := &stream{a: a, cancel: cancel, ready: ready, emit: emit}
	err = a.guard(func() error { return a.src.adapter.Watch(wctx, st.onReady, st.onHint) })
	switch refused := st.close(); {
	case refused != nil:
		return refused
	case err == nil, ctx.Err() == nil && s.ctx.Err() != nil:
		return nil
	}
	return fail(ctx, a, err)
}

// stream is one Watch call's gate between the adapter and the caller.
type stream struct {
	a       *answer
	cancel  context.CancelFunc
	ready   func()
	emit    func(Hint)
	refused *SourceError
	mu      sync.Mutex
	readied bool
	closed  bool
}

func (st *stream) onReady() {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.closed || st.readied || st.refused != nil {
		return
	}
	st.readied = true
	st.a.note(nil)
	st.ready()
}

func (st *stream) onHint(h Hint) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.closed || st.refused != nil {
		return
	}
	if h.Root != nil {
		ref := *h.Root
		h.Root = &ref
	}
	if se := st.check(h); se != nil {
		st.refused = se
		st.cancel()
		return
	}
	st.emit(h)
}

func (st *stream) check(h Hint) *SourceError {
	switch {
	case h.Gap && h.Root == nil:
		return nil
	case h.Gap:
		return st.a.refuse(errtext.New("a hint names both a root and a gap"))
	case h.Root == nil:
		return st.a.refuse(errtext.New("a hint names neither a root nor a gap"))
	}
	return st.a.ref(*h.Root)
}

// close stops every later call reaching the caller and answers the
// refusal that ended the stream, if one did.
func (st *stream) close() *SourceError {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.closed = true
	return st.refused
}
