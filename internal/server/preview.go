package server

import (
	"cmp"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/subsync"
	"github.com/cplieger/subflux/internal/syncsched"
	"github.com/cplieger/subflux/internal/wirecodes"
	"github.com/cplieger/subflux/internal/wirespec"
)

// previews lets each user watch one preview at a time.
type previews struct {
	users map[int64]*watcher
	mu    sync.Mutex
}

// watcher is one user: slot is full while a preview of theirs runs, and cancel
// ends the last one that was asked for.
type watcher struct {
	slot   chan struct{}
	cancel context.CancelCauseFunc
}

var errPreviewReplaced = errors.New("a newer preview of the same user began")

// take ends the owner's earlier preview, waits until it has given back all it
// held, and answers the context of the new one, which done ends.
func (p *previews) take(ctx context.Context, owner int64) (_ context.Context, done func(), err error) {
	ctx, cancel := context.WithCancelCause(ctx)
	p.mu.Lock()
	if p.users == nil {
		p.users = map[int64]*watcher{}
	}
	u := p.users[owner]
	if u == nil {
		u = &watcher{slot: make(chan struct{}, 1)}
		p.users[owner] = u
	}
	if u.cancel != nil {
		u.cancel(errPreviewReplaced)
	}
	u.cancel = cancel
	p.mu.Unlock()
	select {
	case u.slot <- struct{}{}:
		return ctx, func() { cancel(nil); <-u.slot }, nil
	case <-ctx.Done():
		cancel(nil)
		return ctx, nil, context.Cause(ctx)
	}
}

func (s *server) preview(w http.ResponseWriter, r *http.Request, c httpwire.Call[wirespec.InstanceParams, wirespec.PreviewQuery, none, none]) error {
	ctx, done, err := s.previews.take(r.Context(), s.Caller(r.Context()).Owner)
	if err == nil {
		defer done()
		err = s.watch(ctx, w, c.Params.Instance, time.Duration(c.Query.FromMs)*time.Millisecond)
	}
	switch {
	case err == nil:
		return nil
	case errors.Is(context.Cause(ctx), errPreviewReplaced):
		err = refused("preview_replaced", "a newer preview of yours replaced this one")
	case r.Context().Err() != nil:
		panic(http.ErrAbortHandler) // nobody is there to read an answer
	}
	return refuse(w, r, err, syncsched.Owner, mediawrite.Owner)
}

// watch sends inst's video from from on. An error it returns came before
// anything was sent, but for a failure of the video itself; a client that left,
// or a newer preview, ends one under way without a word in the log.
func (s *server) watch(ctx context.Context, w http.ResponseWriter, inst statedb.InstanceID, from time.Duration) error {
	stream, contentType, found, err := s.Sync.Preview(ctx, inst, from)
	switch {
	case err != nil:
		return err
	case !found:
		return refused(noInstance, "no source has this video")
	}
	defer func() { _ = stream.Close() }()
	p := &pouring{w: w, out: http.NewResponseController(w)}
	err = p.pour(ctx, contentType, stream)
	if p.release != nil {
		p.release()
	}
	switch {
	case p.sent && (p.left || ctx.Err() != nil):
		panic(http.ErrAbortHandler)
	case p.sent:
		return err
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil:
		s.log().Warn("preview.piece.failed", "instance_id", inst, "error", errtext.Line(err), "", errtext.Detail(err))
		return refused("video_unreadable", "ffmpeg could not read the video")
	}
	return refused("preview_range", "the video ends before this point")
}

func (s *server) log() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

// readWithin is how long a client may leave a part of a stream unread.
const readWithin = 30 * time.Second

// pouring sends a stream part by part. sent says that some of it went out, left
// that the client took no more.
type pouring struct {
	w          http.ResponseWriter
	out        *http.ResponseController
	release    func() // set with sent
	sent, left bool
}

// endWith ends a write that waits for the client when ctx ends; the function it
// answers takes that back. Before anything was sent it must not run: over HTTP/2 a
// passed deadline resets the stream, and with it the refusal still to come.
func (p *pouring) endWith(ctx context.Context) func() {
	ended := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(ended)
		_ = p.out.SetWriteDeadline(time.Now())
	})
	return func() {
		if !stop() {
			<-ended
		}
	}
}

func (p *pouring) pour(ctx context.Context, contentType string, stream io.Reader) error {
	part := make([]byte, 64<<10)
	for {
		n, err := stream.Read(part)
		if n > 0 {
			if !p.sent {
				p.w.Header().Set("Content-Type", contentType)
				p.sent, p.release = true, p.endWith(ctx)
			}
			if e := p.send(ctx, part[:n]); e != nil {
				p.left = true
				return e
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (p *pouring) send(ctx context.Context, part []byte) error {
	if err := p.out.SetWriteDeadline(time.Now().Add(readWithin)); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil { // endWith's deadline may have come before this one
		return err
	}
	if _, err := p.w.Write(part); err != nil {
		return err
	}
	return p.out.Flush()
}

// refuse writes err's refusal, in owners' codes, in a call that writes its own
// answer; it hands an err none of them knows back.
func refuse(w http.ResponseWriter, r *http.Request, err error, owners ...*httpwire.Owner) error {
	refusal, ok := refusalOf(err, owners...)
	if !ok {
		return err
	}
	wirecodes.Catalog.WriteError(w, r, refusal)
	return nil
}

// refusalOf is err in owners' codes, false when none of them knows it.
func refusalOf(err error, owners ...*httpwire.Owner) (*httpwire.Error, bool) {
	if refusal, ok := errors.AsType[*httpwire.Error](err); ok {
		return refusal, true
	}
	for _, o := range owners {
		for _, c := range o.Codes {
			if c.Err != nil && errors.Is(err, c.Err) {
				return &httpwire.Error{Code: c.Code, Message: err.Error()}, true
			}
		}
	}
	return nil, false
}

func (s *server) speech(ctx context.Context, c httpwire.Call[wirespec.InstanceParams, wirespec.SpeechQuery, none, none]) (doc wirespec.SpeechDoc, err error) {
	length := time.Duration(c.Query.LengthMs) * time.Millisecond
	spans, found, err := s.Sync.Heard(ctx, c.Params.Instance, time.Duration(c.Query.FromMs)*time.Millisecond, cmp.Or(length, syncsched.MaxHeard))
	switch {
	case err != nil:
		return doc, err
	case !found:
		return doc, refused(noInstance, "no source has this video")
	}
	doc.Spans = each(spans, func(x *subsync.Span) wirespec.SpokenDoc {
		return wirespec.SpokenDoc{StartMs: wirespec.AtMs(x.StartMs), EndMs: wirespec.AtMs(x.EndMs)}
	})
	return doc, nil
}
