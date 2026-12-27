package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cplieger/go/errcode"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/slogx/capture"
	"github.com/cplieger/subflux/internal/clientaddr"
	"github.com/cplieger/subflux/internal/obs"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
	"github.com/cplieger/subflux/internal/wirecodes"
)

// noProxies is a trusted set that trusts no proxy.
func noProxies() []netip.Prefix { return nil }

// gatedHandler is the HTTPS port's handler over snap's server section: its
// gate over certificates for the section's authority list and a proxy set
// over its trusted_proxies, both closed when t ends.
func gatedHandler(t *testing.T, m *obs.Metrics, snap settings.Snapshot, routes func(*http.ServeMux)) http.Handler {
	t.Helper()
	st, err := status.New(t.Context(), statustest.NewMemPersister())
	if err != nil {
		t.Fatal(err)
	}
	srv, _ := snap.Server()
	p := newProxySet(t.Context(), srv.TrustedProxies(), st)
	t.Cleanup(func() { _ = p.close() })
	gate, err := httpserver.HTTPSGate(gateConfig(testCerts(t, srv), p.set))
	if err != nil {
		t.Fatal(err)
	}
	return handler(m, gate, p.live, clientaddr.NewDetector(), productMux(routes))
}

// chainRig is the HTTPS port's handler over a snapshot with a 200, a
// panicking and a large JSON test route, and a stream and a video route.
func chainRig(t *testing.T, snap settings.Snapshot, seen func(*http.Request)) http.Handler {
	t.Helper()
	return gatedHandler(t, obs.New(), snap, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /api/ok", func(w http.ResponseWriter, r *http.Request) {
			if seen != nil {
				seen(r)
			}
			w.WriteHeader(http.StatusOK)
		})
		mux.HandleFunc("GET /api/panic", func(http.ResponseWriter, *http.Request) { panic("test route") })
		mux.HandleFunc("GET /api/big", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"pad":%q}`, strings.Repeat("a", 2048))
		})
		for path, typ := range map[string]string{"/api/stream": "text/event-stream", "/api/video": "video/mp4"} {
			mux.HandleFunc("GET "+path, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", typ)
				_, _ = w.Write(bytes.Repeat([]byte("a"), 4096))
			})
		}
	})
}

// envelope decodes an error body, which must carry its X-Request-Id.
func envelope(t *testing.T, h http.Header, body []byte) httpwire.Envelope {
	t.Helper()
	e, err := httpwire.DecodeEnvelope(body)
	if err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	if id := h.Get(httpserver.HeaderRequestID); e.RequestID == "" || e.RequestID != id {
		t.Errorf("request_id %q, X-Request-Id %q; want one id", e.RequestID, id)
	}
	return e
}

// markRemediations swaps wirecodes.Catalog for t's span with one giving each
// code a marker remediation, and answers the markers by code. The catalog
// never changes once built, so the swap is the only way to tell its words
// from a writer's own.
func markRemediations(t *testing.T, codes ...errcode.Code) map[errcode.Code]string {
	t.Helper()
	set := map[errcode.Code]httpwire.Spec{}
	markers := map[errcode.Code]string{}
	for _, code := range codes {
		was, ok := wirecodes.Catalog.Lookup(code)
		if !ok {
			t.Fatalf("%s is not in the catalog", code)
		}
		markers[code] = "marker for " + string(code)
		set[code] = httpwire.Spec{Status: was.Status, NoEffect: was.NoEffect, PreLookup: wirecodes.Catalog.PreLookup(code), Remediation: markers[code]}
	}
	c, err := httpwire.NewCatalog(set)
	if err != nil {
		t.Fatal(err)
	}
	was := wirecodes.Catalog
	wirecodes.Catalog = c
	t.Cleanup(func() { wirecodes.Catalog = was })
	return markers
}

// up is a check that always passes.
var up = []health.Check{{Signal: health.SignalFunc(func() bool { return true }), Reason: "up"}}

// serveOps runs opsConfig's listener on a loopback port until t ends, over
// settings that list no allowed host.
func serveOps(t *testing.T, healthz, readyz []health.Check) string {
	t.Helper()
	snap := loaded(t, validLanguages)
	ops, err := httpserver.ListenOps(t.Context(), opsConfig("127.0.0.1:0", obs.New(), func() settings.Snapshot { return snap }, healthz, readyz))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	done := make(chan error, 1)
	go func() { done <- httpserver.RunWithOps(ctx, ops) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("RunWithOps: %v", err)
		}
	})
	return ops.Addr().String()
}

// statusOf answers the status GET path gets from addr.
func statusOf(t *testing.T, addr, path string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+path, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestRefusalsUseCatalog(t *testing.T) {
	markers := markRemediations(t, httpwire.CodeHostNotAllowed, httpwire.CodeInternalError, httpwire.CodeNotFound, httpwire.CodeNonCanonicalPath)
	hostMarker, internalMarker, notFoundMarker := markers[httpwire.CodeHostNotAllowed], markers[httpwire.CodeInternalError], markers[httpwire.CodeNotFound]
	h := chainRig(t, loaded(t, "server:\n  allowed_hosts: [nas.lan]\n"+validLanguages), nil)

	t.Run("a refused host", func(t *testing.T) {
		rec := ask(h, remotePeer, "other.lan", "/api/ok")
		if e := envelope(t, rec.Header(), rec.Body.Bytes()); rec.Code != http.StatusForbidden || e.Code != httpwire.CodeHostNotAllowed || e.Remediation != hostMarker {
			t.Errorf("= %d %+v, want 403 host_not_allowed with the catalog's remediation", rec.Code, e)
		}
	})
	t.Run("a non-canonical path", func(t *testing.T) {
		for _, path := range []string{"/api/%2e%2e/api/ok", "//api/ok", "/api/./ok"} {
			rec := ask(h, remotePeer, "nas.lan", path)
			if e := envelope(t, rec.Header(), rec.Body.Bytes()); rec.Code != http.StatusBadRequest || e.Code != httpwire.CodeNonCanonicalPath || e.Remediation != markers[httpwire.CodeNonCanonicalPath] {
				t.Errorf("%s = %d %+v, want 400 non_canonical_path with the catalog's remediation", path, rec.Code, e)
			}
		}
	})
	t.Run("a refused host on a non-canonical path", func(t *testing.T) {
		if rec := ask(h, remotePeer, "other.lan", "//api/ok"); rec.Code != http.StatusForbidden {
			t.Errorf("= %d, want 403: the host check runs first", rec.Code)
		}
	})
	t.Run("a recovered panic", func(t *testing.T) {
		rec := ask(h, remotePeer, "nas.lan", "/api/panic")
		if e := envelope(t, rec.Header(), rec.Body.Bytes()); rec.Code != http.StatusInternalServerError || e.Code != httpwire.CodeInternalError || e.Remediation != internalMarker {
			t.Errorf("= %d %+v, want 500 internal_error with the catalog's remediation", rec.Code, e)
		}
	})
	t.Run("an unknown path on the ops listener", func(t *testing.T) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+serveOps(t, up, up)+"/nothing", http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if e := envelope(t, resp.Header, body); resp.StatusCode != http.StatusNotFound || e.Code != httpwire.CodeNotFound || e.Remediation != notFoundMarker {
			t.Errorf("= %d %+v, want 404 not_found with the catalog's remediation", resp.StatusCode, e)
		}
	})
}

func TestEveryAnswerCarriesHeaders(t *testing.T) {
	h := chainRig(t, loaded(t, "server:\n  allowed_hosts: [nas.lan]\n"+validLanguages), nil)
	for name, c := range map[string]struct {
		host, path string
		code       int
	}{
		"a refused host":     {"other.lan", "/api/ok", http.StatusForbidden},
		"a recovered panic":  {"nas.lan", "/api/panic", http.StatusInternalServerError},
		"an unknown path":    {"nas.lan", "/api/nothing", http.StatusNotFound},
		"a test route's 200": {"nas.lan", "/api/ok", http.StatusOK},
	} {
		t.Run(name, func(t *testing.T) {
			rec := ask(h, remotePeer, c.host, c.path)
			if rec.Code != c.code {
				t.Errorf("= %d, want %d", rec.Code, c.code)
			}
			hd := rec.Header()
			if csp := hd.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") {
				t.Errorf("Content-Security-Policy %q, want script-src 'self' and frame-ancestors 'none'", csp)
			}
			for header, want := range map[string]string{
				"X-Content-Type-Options": "nosniff",
				"Referrer-Policy":        "no-referrer",
				"Cache-Control":          "no-store",
			} {
				if got := hd.Get(header); got != want {
					t.Errorf("%s %q, want %q", header, got, want)
				}
			}
		})
	}
}

// TestProxiedClientOneAddress pins the access log's and a handler's read of a
// proxied client; accounts' TestClientIsTheMiddlewares pins the limiter key
// and the session's LastIP.
func TestProxiedClientOneAddress(t *testing.T) {
	logger, rec := capture.New()
	capture.SwapDefault(t, logger)
	var inner string
	h := chainRig(t, loaded(t, "server:\n  trusted_proxies: [192.0.2.7]\n  allowed_hosts: [nas.lan]\n"+validLanguages), func(r *http.Request) {
		if a, ok := clientaddr.From(r.Context()); ok {
			inner = a.IP().String()
		}
	})
	req := tlsRequest(remotePeer, "nas.lan", "/api/ok")
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	req.Header.Set("X-Forwarded-Proto", "https")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if inner != "203.0.113.9" {
		t.Errorf("the handler read %q, want the forwarded client 203.0.113.9", inner)
	}
	var logged []string
	for _, r := range rec.Records() {
		r.Attrs(func(a slog.Attr) bool {
			if a.Key == "client_ip" {
				logged = append(logged, a.Value.String())
			}
			return true
		})
	}
	if len(logged) != 1 || logged[0] != "203.0.113.9" {
		t.Errorf("the access log's client_ip %v, want one line naming 203.0.113.9", logged)
	}
}

// TestForwardedClientByNetwork: the peer's X-Forwarded-For is believed when a listed
// network holds it, and only then.
func TestForwardedClientByNetwork(t *testing.T) {
	for entry, want := range map[string]string{"192.0.2.0/24": "203.0.113.9", "198.51.100.0/24": "192.0.2.7", "0.0.0.0/0": "192.0.2.7"} {
		t.Run(entry, func(t *testing.T) {
			var inner string
			h := chainRig(t, loaded(t, "server:\n  trusted_proxies: ["+entry+"]\n  allowed_hosts: [nas.lan]\n"+validLanguages), func(r *http.Request) {
				if a, ok := clientaddr.From(r.Context()); ok {
					inner = a.IP().String()
				}
			})
			req := tlsRequest(remotePeer, "nas.lan", "/api/ok")
			req.Header.Set("X-Forwarded-For", "203.0.113.9")
			req.Header.Set("X-Forwarded-Proto", "https")
			h.ServeHTTP(httptest.NewRecorder(), req)
			if inner != want {
				t.Errorf("the handler read %q, want %s", inner, want)
			}
		})
	}
}

func TestGzipSkipsStreams(t *testing.T) {
	h := chainRig(t, loaded(t, "server:\n  allowed_hosts: [nas.lan]\n"+validLanguages), nil)
	for path, want := range map[string]string{"/api/big": "gzip", "/api/stream": "", "/api/video": ""} {
		req := tlsRequest(remotePeer, "nas.lan", path)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if got := rec.Header().Get("Content-Encoding"); got != want {
			t.Errorf("%s Content-Encoding %q, want %q", path, got, want)
		}
	}
}

// TestReadyzAnswersVerdict pins /readyz over readyChecks through a verdict's
// life: 503 before Run sets it, 200 once set, 503 again from the drain on.
// Run serves the ops listener before it sets the verdict, so the boot gap
// answers the first state.
func TestReadyzAnswersVerdict(t *testing.T) {
	verdict := health.NewStatus()
	addr := serveOps(t, up, readyChecks(verdict))
	get := func() int { return statusOf(t, addr, "/readyz") }
	if code := get(); code != http.StatusServiceUnavailable {
		t.Errorf("before the verdict is set = %d, want 503", code)
	}
	verdict.Set(true)
	if code := get(); code != http.StatusOK {
		t.Errorf("once the verdict is set = %d, want 200", code)
	}
	verdict.BeginDrain()
	if code := get(); code != http.StatusServiceUnavailable {
		t.Errorf("once the drain begins = %d, want 503", code)
	}
}

// TestReadyzIgnoresFailedSettings pins the split between the two verdicts: a
// settings file that did not load fails /healthz and leaves /readyz at 200.
func TestReadyzIgnoresFailedSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("languages: 7\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	snap := settings.Load(path, settings.Registries{})
	if snap.Mode() != settings.Failed {
		t.Fatal("the fixture did not load Failed")
	}
	svc := settings.NewService(path, settings.Registries{}, snap, nil, nil, nil)
	verdict := health.NewStatus()
	verdict.Set(true)
	addr := serveOps(t, healthChecks(verdict, svc), readyChecks(verdict))
	if code := statusOf(t, addr, "/healthz"); code != http.StatusServiceUnavailable {
		t.Errorf("/healthz = %d, want 503", code)
	}
	if code := statusOf(t, addr, "/readyz"); code != http.StatusOK {
		t.Errorf("/readyz = %d, want 200", code)
	}
}
