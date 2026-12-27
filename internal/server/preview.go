package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/syncsched"
	"github.com/cplieger/subflux/internal/wirecodes"
	"github.com/cplieger/subflux/internal/wirespec"
)

// previews holds the preview each user watches, by owner.
type previews struct {
	open map[int64]*context.CancelCauseFunc
	mu   sync.Mutex
}

var errPreviewReplaced = errors.New("a newer preview of the same user began")

// take ends the owner's earlier preview and answers the context of the new one,
// which done gives back.
func (p *previews) take(ctx context.Context, owner int64) (_ context.Context, done func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.open == nil {
		p.open = map[int64]*context.CancelCauseFunc{}
	}
	if earlier := p.open[owner]; earlier != nil {
		(*earlier)(errPreviewReplaced)
	}
	p.open[owner] = &cancel
	return ctx, func() {
		cancel(nil)
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.open[owner] == &cancel {
			delete(p.open, owner)
		}
	}
}

func (s *server) preview(w http.ResponseWriter, r *http.Request, c httpwire.Call[wirespec.InstanceParams, wirespec.PreviewQuery, none, none]) error {
	ctx, done := s.previews.take(r.Context(), s.Caller(r.Context()).Owner)
	defer done()
	stream, contentType, found, err := s.Sync.Preview(ctx, c.Params.Instance, time.Duration(c.Query.FromMs)*time.Millisecond)
	if err == nil && !found {
		err = refused("instance_unknown", "no source has this video")
	}
	sent := false
	if err == nil {
		defer func() { _ = stream.Close() }()
		sent, err = pour(w, contentType, stream)
	}
	switch {
	case err == nil || sent:
		return err
	case errors.Is(context.Cause(ctx), errPreviewReplaced):
		err = refused("preview_replaced", "a newer preview of yours replaced this one")
	}
	return refuse(w, r, err, syncsched.Owner, mediawrite.Owner)
}

// readWithin is how long a client may leave a part of a stream unread.
const readWithin = 30 * time.Second

// pour sends each part of stream as it comes; sent says that some of it went out.
func pour(w http.ResponseWriter, contentType string, stream io.Reader) (sent bool, err error) {
	out, part := http.NewResponseController(w), make([]byte, 64<<10)
	for {
		n, err := stream.Read(part)
		if n > 0 {
			w.Header().Set("Content-Type", contentType)
			sent = true
			if e := send(out, w, part[:n]); e != nil {
				return sent, e
			}
		}
		if errors.Is(err, io.EOF) {
			return sent, nil
		}
		if err != nil {
			return sent, err
		}
	}
}

func send(out *http.ResponseController, w io.Writer, part []byte) error {
	if err := out.SetWriteDeadline(time.Now().Add(readWithin)); err != nil {
		return err
	}
	if _, err := w.Write(part); err != nil {
		return err
	}
	return out.Flush()
}

// refuse writes err's refusal, in owners' codes, in a call that writes its own
// answer; it hands an err none of them knows back.
func refuse(w http.ResponseWriter, r *http.Request, err error, owners ...*httpwire.Owner) error {
	refusal, ok := errors.AsType[*httpwire.Error](err)
	for _, o := range owners {
		for _, c := range o.Codes {
			if !ok && c.Err != nil && errors.Is(err, c.Err) {
				refusal, ok = &httpwire.Error{Code: c.Code, Message: err.Error()}, true
			}
		}
	}
	if !ok {
		return err
	}
	wirecodes.Catalog.WriteError(w, r, refusal)
	return nil
}
