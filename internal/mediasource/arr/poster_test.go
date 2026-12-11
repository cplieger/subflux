package arr_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/arr"
)

func servePoster(size int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(bytes.Repeat([]byte{0xff}, size))
	}
}

func TestPosterOverCapRefused(t *testing.T) {
	u := newUpstream(t)
	u.on("/big.jpg", servePoster(3<<20))
	u.on("/ok.jpg", servePoster(1<<20))
	p := arr.NewPoster(nil, nil)
	_, _, _, err := p.Fetch(t.Context(), u.srv.URL+"/big.jpg", testKey)
	if got := classifiedCause(err); got != mediasource.Protocol {
		t.Errorf("a 3 MiB poster: %v, want protocol", err)
	}
	body, ctype, ok, err := p.Fetch(t.Context(), u.srv.URL+"/ok.jpg", testKey)
	if err != nil || !ok || ctype != "image/jpeg" {
		t.Fatalf("a 1 MiB poster = %v %q %v", ok, ctype, err)
	}
	defer body.Close()
	if b, _ := io.ReadAll(body); len(b) != 1<<20 {
		t.Errorf("read %d bytes, want the whole 1 MiB body", len(b))
	}
	if got := u.keys(); got[0].key != testKey {
		t.Errorf("the arr leg sent key %q, want the configured key", got[0].key)
	}
}

func TestPoster404False(t *testing.T) {
	u := newUpstream(t)
	u.on("/none.jpg", http.NotFound)
	u.on("/err.jpg", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
	p := arr.NewPoster(&http.Client{}, nil)
	if body, _, ok, err := p.Fetch(t.Context(), u.srv.URL+"/none.jpg", testKey); ok || err != nil || body != nil {
		t.Errorf("a 404 poster = %v %v, want false with no error", ok, err)
	}
	if _, _, _, err := p.Fetch(t.Context(), u.srv.URL+"/err.jpg", testKey); classifiedCause(err) != mediasource.Unreachable {
		t.Errorf("a 503 poster = %v, want unreachable", err)
	}
}

func TestPosterArrLegLoopNamed(t *testing.T) {
	u := newUpstream(t)
	u.on("/loop.jpg", redirectTo("/loop.jpg"))
	_, _, ok, err := arr.NewPoster(nil, nil).Fetch(t.Context(), u.srv.URL+"/loop.jpg", testKey)
	if ok || classifiedCause(err) != mediasource.Protocol || !strings.Contains(err.Error(), "redirect loop") {
		t.Errorf("a same-origin redirect loop = %v %v, want protocol naming the loop", ok, err)
	}
	se, _ := errors.AsType[*mediasource.SourceError](err)
	if se == nil {
		t.Fatalf("Fetch = %v, want a *SourceError", err)
	}
	_, said := errors.AsType[errtext.Sentence](se.Err)
	refused, isRefusal := errors.AsType[*httpclient.RedirectRefusedError](se)
	if got, want := errtext.Line(se.Err), "redirects too many times; check url for a redirect loop"; got != want || said || !isRefusal || refused.Reason != httpclient.RedirectTooMany {
		t.Errorf("loop line %q, Sentence %v, refusal %v; want %q over httpclient's hop-cap refusal", got, said, isRefusal, want)
	}
}

func TestPosterPublicLegRefusesPrivate(t *testing.T) {
	for _, loc := range []string{"https://10.0.0.1/p.jpg", "https://localhost/p.jpg", "http://cdn.example/p.jpg"} {
		u := newUpstream(t)
		u.on("/poster.jpg", redirectTo(loc))
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		_, _, ok, err := arr.NewPoster(nil, nil).Fetch(ctx, u.srv.URL+"/poster.jpg", testKey)
		cancel()
		if ok || classifiedCause(err) != mediasource.Protocol {
			t.Errorf("a redirect to %s = %v %v, want protocol and nothing fetched", loc, ok, err)
		}
	}
}

// hung is an upstream that accepts every request and never answers.
type hung struct{}

func (hung) RoundTrip(r *http.Request) (*http.Response, error) {
	<-r.Context().Done()
	return nil, r.Context().Err()
}

func TestPosterUndeadlinedFetchBounded(t *testing.T) {
	cases := map[string]struct {
		budget time.Duration
		want   time.Duration
	}{
		"no deadline":     {want: 30 * time.Second},
		"caller deadline": {budget: time.Minute, want: time.Minute},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				if tc.budget > 0 {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, tc.budget)
					defer cancel()
				}
				start := time.Now()
				_, _, ok, err := arr.NewPoster(&http.Client{Transport: hung{}}, nil).Fetch(ctx, "http://arr.example/poster.jpg", testKey)
				if ok || classifiedCause(err) != mediasource.Unreachable || time.Since(start) != tc.want {
					t.Errorf("Fetch = %v %v after %v, want unreachable after %v", ok, err, time.Since(start), tc.want)
				}
			})
		})
	}
}

func classifiedCause(err error) mediasource.Cause {
	se, ok := err.(*mediasource.SourceError) //nolint:errorlint // Fetch answers a *SourceError itself
	if !ok {
		return 0
	}
	return se.Cause
}

// keyEchoTransport fails every request with cause, wrapped in a message that
// carries the request's key, as a proxy or a custom transport might.
type keyEchoTransport struct{ cause error }

func (t keyEchoTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return nil, fmt.Errorf("upstream echoed %s: %w", r.Header.Get("X-Api-Key"), t.cause)
}

func TestPosterKeyInTransportErrorKeepsCause(t *testing.T) {
	for _, tc := range []struct {
		cause error
		name  string
		want  mediasource.Cause
	}{
		{name: "a refused redirect", cause: &httpclient.RedirectRefusedError{Reason: httpclient.RedirectTooMany}, want: mediasource.Protocol},
		{name: "a cut answer", cause: io.ErrUnexpectedEOF, want: mediasource.Unreachable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := arr.NewPoster(&http.Client{Transport: keyEchoTransport{cause: tc.cause}}, nil)
			_, _, _, err := p.Fetch(t.Context(), "http://arr.invalid/cover.jpg", testKey)
			if got := classifiedCause(err); got != tc.want {
				t.Errorf("cause = %v, want %v: %v", got, tc.want, err)
			}
			if err == nil {
				t.Fatal("Fetch answered no error")
			}
			for _, e := range chain(err) {
				if strings.Contains(e.Error(), testKey) || strings.Contains(fmt.Sprintf("%+v", e), testKey) {
					t.Errorf("%T in the error chain holds the key: %+v", e, e)
				}
			}
		})
	}
}

func chain(err error) []error {
	all := []error{err}
	switch u := err.(type) { //nolint:errorlint // walks the chain itself
	case interface{ Unwrap() error }:
		if next := u.Unwrap(); next != nil {
			all = append(all, chain(next)...)
		}
	case interface{ Unwrap() []error }:
		for _, next := range u.Unwrap() {
			all = append(all, chain(next)...)
		}
	}
	return all
}
