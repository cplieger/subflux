package arr

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/cplieger/go/ssrf/v2"
	"github.com/cplieger/subflux/internal/mediasource"
)

// cdn is an in-memory public origin at https://cdn.example: /hop/<n>
// redirects to /hop/<n-1>, /hop/0 answers the image; it records each
// request's key header.
type cdn struct {
	mu   sync.Mutex
	keys []string
}

func (c *cdn) RoundTrip(r *http.Request) (*http.Response, error) {
	c.mu.Lock()
	c.keys = append(c.keys, r.Header.Get("X-Api-Key"))
	c.mu.Unlock()
	rec := httptest.NewRecorder()
	n, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/hop/"))
	if n > 0 {
		http.Redirect(rec, r, "https://cdn.example/hop/"+strconv.Itoa(n-1), http.StatusFound)
	} else {
		rec.Header().Set("Content-Type", "image/png")
		_, _ = io.WriteString(rec, "png")
	}
	resp := rec.Result()
	resp.Request = r
	return resp, nil
}

func TestPosterCDNRedirectRefetchedWithoutKey(t *testing.T) {
	var mu sync.Mutex
	var arrKeys []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		arrKeys = append(arrKeys, r.Header.Get("X-Api-Key"))
		mu.Unlock()
		switch r.URL.Path {
		case "/same":
			http.Redirect(w, r, "/cover?"+r.URL.RawQuery, http.StatusFound)
		default:
			http.Redirect(w, r, "https://cdn.example"+r.URL.Query().Get("to"), http.StatusFound)
		}
	}))
	defer srv.Close()
	fetch := func(t *testing.T, to string) (*cdn, error) {
		c := &cdn{}
		p := NewPoster(nil, nil)
		p.public.Transport = c
		body, ctype, ok, err := p.Fetch(t.Context(), srv.URL+"/same?to="+to, "test-key-arr")
		if err == nil && (!ok || ctype != "image/png") {
			t.Errorf("Fetch = %v %q, want the CDN's png", ok, ctype)
		}
		if body != nil {
			_ = body.Close()
		}
		return c, err
	}
	t.Run("within the hop cap", func(t *testing.T) {
		c, err := fetch(t, "/hop/3")
		if err != nil {
			t.Fatalf("Fetch over 5 hops = %v, want the poster", err)
		}
		for _, k := range c.keys {
			if k != "" {
				t.Errorf("the public leg sent key %q", k)
			}
		}
		mu.Lock()
		last := arrKeys[len(arrKeys)-1]
		mu.Unlock()
		if len(c.keys) != 4 || last != "test-key-arr" {
			t.Errorf("%d public requests and arr key %q, want 4 and the key on the arr leg", len(c.keys), last)
		}
	})
	t.Run("past the hop cap", func(t *testing.T) {
		_, err := fetch(t, "/hop/4")
		se, ok := err.(*mediasource.SourceError) //nolint:errorlint // Fetch answers a *SourceError itself
		if !ok || se.Cause != mediasource.Protocol {
			t.Errorf("Fetch over 6 hops = %v, want protocol", err)
		}
	})
}

// echoCDN is a public origin at https://cdn.example that records each
// request's URL; /bounce redirects to next.
type echoCDN struct {
	next string
	mu   sync.Mutex
	urls []string
}

func (c *echoCDN) RoundTrip(r *http.Request) (*http.Response, error) {
	c.mu.Lock()
	c.urls = append(c.urls, r.URL.String())
	c.mu.Unlock()
	rec := httptest.NewRecorder()
	if r.URL.Path == "/bounce" {
		rec.Header().Set("Location", c.next)
		rec.WriteHeader(http.StatusFound)
	} else {
		rec.Header().Set("Content-Type", "image/png")
		_, _ = io.WriteString(rec, "png")
	}
	resp := rec.Result()
	resp.Request = r
	return resp, nil
}

func TestPosterRefusesKeyReflectedIntoPublicAddress(t *testing.T) {
	const key = "test-key-arr"
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", r.URL.Query().Get("to"))
		w.WriteHeader(http.StatusFound)
	}))
	defer srv.Close()
	for _, tc := range []struct {
		name, to, next string
		public         int
	}{
		{name: "in the path", to: "https://cdn.example/k/" + key + ".png"},
		{name: "in the query", to: "https://cdn.example/img?sig=" + key},
		{name: "percent-encoded in the query", to: "https://cdn.example/img?sig=%74est-key-arr&x=%zz"},
		{name: "in the userinfo", to: "https://" + key + "@cdn.example/img"},
		{name: "in the fragment", to: "https://cdn.example/img#" + key},
		{name: "in the hostname", to: "https://" + key + ".cdn.example/img"},
		{name: "on a later public hop", to: "https://cdn.example/bounce", next: "https://cdn.example/img?sig=" + key, public: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs.Reset()
			c := &echoCDN{next: tc.next}
			p := NewPoster(nil, nil)
			p.public.Transport = c
			body, _, _, err := p.Fetch(t.Context(), srv.URL+"/cover?to="+url.QueryEscape(tc.to), key)
			if body != nil {
				_ = body.Close()
			}
			se, ok := err.(*mediasource.SourceError) //nolint:errorlint // Fetch answers a *SourceError itself
			if !ok || se.Cause != mediasource.Protocol {
				t.Fatalf("Fetch = %v, want protocol", err)
			}
			if len(c.urls) != tc.public {
				t.Errorf("public requests %q, want %d", c.urls, tc.public)
			}
			for _, u := range c.urls {
				if strings.Contains(u, key) {
					t.Errorf("a public request carried the key: %s", u)
				}
			}
			for e := error(se); e != nil; e = errors.Unwrap(e) {
				if strings.Contains(e.Error(), key) || strings.Contains(fmt.Sprintf("%+v", e), key) {
					t.Errorf("%T in the error chain holds the key: %+v", e, e)
				}
			}
			if strings.Contains(logs.String(), key) {
				t.Errorf("the log holds the key: %s", logs.String())
			}
		})
	}
}

// lookupFailed fails every request as ssrf's transport does when the
// resolver is down.
type lookupFailed struct{}

func (lookupFailed) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, ssrf.NewError(ssrf.KindDNSFailed, "dial: DNS lookup failed", &net.DNSError{Err: "server misbehaving", IsTemporary: true})
}

func TestPosterPublicLegLookupUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://cdn.example/img.png", http.StatusFound)
	}))
	defer srv.Close()
	p := NewPoster(nil, nil)
	p.public.Transport = lookupFailed{}
	_, _, _, err := p.Fetch(t.Context(), srv.URL+"/cover", "test-key-arr")
	if se, ok := err.(*mediasource.SourceError); !ok || se.Cause != mediasource.Unreachable { //nolint:errorlint // Fetch answers a *SourceError itself
		t.Errorf("Fetch = %v, want unreachable", err)
	}
}

func TestCarriesKeyKeepsUnrelatedSignedURL(t *testing.T) {
	u, err := url.Parse("https://cdn.example/img.png?X-Amz-Signature=abc123&X-Amz-Credential=other%2Fkey")
	if err != nil {
		t.Fatal(err)
	}
	if carriesKey(u, "test-key-arr") {
		t.Error("a signed URL without the key was refused")
	}
	if carriesKey(u, "") {
		t.Error("an empty key matched")
	}
}
