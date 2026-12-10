package mediasource

import (
	"context"
	"errors"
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
// cancellation and a passed deadline's Unreachable included, with the
// entry's Secret values redacted from its text. ready and emit are never
// called concurrently, once ctx ends, nor after Watch returns.
func (s *Set) Watch(ctx context.Context, id media.SourceID, ready func(), emit func(Hint)) error {
	a, err := s.call(ctx, id, "Watch", func(c *Capabilities) bool { return c.Events })
	if err != nil {
		return err
	}
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.ctx, cancel)()
	st := &stream{a: a, ctx: wctx, cancel: cancel, ready: ready, emit: emit}
	err = a.guard(func() error { return a.src.adapter.Watch(wctx, st.onReady, st.onHint) })
	switch refused := st.close(); {
	case refused != nil:
		return refused
	case err == nil, ctx.Err() == nil && s.ctx.Err() != nil:
		return nil
	}
	return a.src.redacted(fail(ctx, a, err))
}

// redacted is err with each of the entry's Secret values replaced in its
// Err's line before the line is cut, so no echo of a credential an
// upstream put in a stream's last frame reaches a log.
func (src *source) redacted(err error) error {
	se, ok := errors.AsType[*SourceError](err)
	secrets := src.secrets()
	if !ok || se.Err == nil || len(secrets) == 0 {
		return err
	}
	out := *se
	out.Err = &sealed{err: se.Err, said: errtext.Redact(errtext.Say("%w", se.Err), maxErrLine, cutMarker, secrets...)}
	return &out
}

// maxErrLine bounds a redacted error's line, in bytes: errtext.Line's cap.
const maxErrLine = 256

// sealed is err rendered as said, its redacted line.
type sealed struct {
	err  error
	said errtext.Said
}

func (e *sealed) Error() string      { return e.said.String() }
func (e *sealed) Said() errtext.Said { return e.said }
func (e *sealed) Unwrap() error      { return e.err }

// stream is one Watch call's gate between the adapter and the caller.
type stream struct {
	a       *answer
	ctx     context.Context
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
	if st.closed || st.readied || st.refused != nil || st.ctx.Err() != nil {
		return
	}
	st.readied = true
	st.a.note(nil)
	st.ready()
}

func (st *stream) onHint(h Hint) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.closed || st.refused != nil || st.ctx.Err() != nil {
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

// check refuses a hint by the identity rule in words naming no root id:
// the id is the upstream's text, and the refusal reaches a log.
func (st *stream) check(h Hint) *SourceError {
	switch {
	case h.Gap && h.Root == nil:
		return nil
	case h.Gap:
		return st.a.refuse(errtext.New("a hint names both a root and a gap"))
	case h.Root == nil:
		return st.a.refuse(errtext.New("a hint names neither a root nor a gap"))
	case !validNativeID(h.Root.ID):
		return st.a.refuse(errtext.Errorf("a hint's root id is not 1 to %d characters of A-Z, a-z, 0-9, '.', '_', ':' and '-'", maxNativeID))
	case !st.a.caps.Serves(h.Root.Kind):
		return st.a.refuse(errtext.Errorf("a hint names kind %d, which this source does not list", h.Root.Kind))
	}
	return nil
}

// close stops every later call reaching the caller and answers the
// refusal that ended the stream, if one did.
func (st *stream) close() *SourceError {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.closed = true
	return st.refused
}
