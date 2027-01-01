package arrtest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/arr"
)

// Posters checks kind's Poster for ref against the recording in dir, its
// entry at base and its cover served at the request path cover: a poster
// up to arr.MaxPosterBytes is read whole, a larger one is Protocol, a 404
// is not found, a 503 is Unreachable, and a read that never answers ends
// Unreachable at the caller's deadline or, with none, inside two minutes,
// the bound the adapters' client options set.
func Posters(t *testing.T, kind mediasource.AdapterKind, dir, base, cover string, ref mediasource.NativeRef) {
	t.Helper()
	r := &posterRig{kind: kind, dir: dir, base: base, cover: cover, ref: ref}
	for _, c := range []posterCase{
		{name: "a poster at the cap is read whole", h: image(arr.MaxPosterBytes), size: arr.MaxPosterBytes, found: true},
		{name: "a poster over the cap is protocol", h: image(arr.MaxPosterBytes + 1), cause: mediasource.Protocol},
		{name: "a missing poster is not found", h: http.NotFound},
		{name: "an unavailable server is unreachable", h: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }, cause: mediasource.Unreachable},
	} {
		t.Run(c.name, func(t *testing.T) { synctest.Test(t, func(t *testing.T) { r.answer(t, c) }) })
	}
	t.Run("a hung read ends at the caller's deadline", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			if took := r.hung(t, time.Minute); took != time.Minute {
				t.Errorf("Poster answered after %v, want the caller's 1m", took)
			}
		})
	})
	t.Run("a hung read with no deadline ends inside two minutes", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			if took := r.hung(t, 0); took >= 2*time.Minute {
				t.Errorf("Poster answered after %v, want inside 2m", took)
			}
		})
	})
}

type posterRig struct {
	dir, base, cover string
	ref              mediasource.NativeRef
	kind             mediasource.AdapterKind
}

type posterCase struct {
	h     http.HandlerFunc
	name  string
	size  int
	found bool
	cause mediasource.Cause
}

func image(size int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(bytes.Repeat([]byte{0xff}, size))
	}
}

func (r *posterRig) open(t *testing.T, hc *http.Client) mediasource.Adapter {
	t.Helper()
	a, err := r.kind.New(Config(r.kind.Type, r.base, ""), mediasource.Deps{HTTP: hc})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func (r *posterRig) answer(t *testing.T, c posterCase) {
	t.Helper()
	srv := Load(t, r.dir)
	srv.Handle(r.cover, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("X-Application-Version", srv.Version())
		c.h(w, req)
	})
	body, ct, found, err := r.open(t, srv.Client()).Poster(t.Context(), r.ref, false)
	if found != c.found || causeOf(err) != c.cause {
		t.Fatalf("Poster = %v %v, want found %v and cause %v", found, err, c.found, c.cause)
	}
	if !found {
		if body != nil {
			t.Error("Poster answered a body with nothing found")
		}
		return
	}
	b, _ := io.ReadAll(body)
	_ = body.Close()
	if len(b) != c.size || ct != "image/jpeg" {
		t.Errorf("Poster = %d bytes as %q, want %d as image/jpeg", len(b), ct, c.size)
	}
}

// hung reads the poster, inside budget when it is above 0, from a server
// that never answers it and returns how long Poster took, failing t unless
// it found nothing, Unreachable.
func (r *posterRig) hung(t *testing.T, budget time.Duration) time.Duration {
	t.Helper()
	ctx := t.Context()
	if budget > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, budget)
		defer cancel()
	}
	srv := Load(t, r.dir)
	start := time.Now()
	_, _, found, err := r.open(t, &http.Client{Transport: hangAt{next: srv.Client().Transport, path: r.cover}}).Poster(ctx, r.ref, false)
	if found || causeOf(err) != mediasource.Unreachable {
		t.Errorf("Poster = %v %v, want unreachable", found, err)
	}
	return time.Since(start)
}

// hangAt answers a request for path only when its context ends, and every
// other request through next.
type hangAt struct {
	next http.RoundTripper
	path string
}

func (h hangAt) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path != h.path {
		return h.next.RoundTrip(r)
	}
	<-r.Context().Done()
	return nil, r.Context().Err()
}

func causeOf(err error) mediasource.Cause {
	se, ok := errors.AsType[*mediasource.SourceError](err)
	if !ok {
		return 0
	}
	return se.Cause
}
