package app

import (
	"crypto/tls"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/obs"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/wirecodes"
)

// tlsRequest is a GET of path from peer with host, over a TLS connection.
func tlsRequest(peer, host, path string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, path, http.NoBody)
	req.RemoteAddr, req.Host, req.TLS = peer, host, &tls.ConnectionState{}
	return req
}

// ask sends a tlsRequest through h.
func ask(h http.Handler, peer, host, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, tlsRequest(peer, host, path))
	return rec
}

const (
	remotePeer   = "192.0.2.7:51000"
	loopbackPeer = "127.0.0.1:51000"
)

func TestHostGate(t *testing.T) {
	listed := accounts.Reach{Address: "https://tv.example.com", Names: []string{"nas.lan"}}
	cases := []struct {
		reach       accounts.Reach
		name        string
		peer, host  string
		wantAllowed bool
	}{
		{name: "listed host", reach: listed, peer: remotePeer, host: "nas.lan:29310", wantAllowed: true},
		{name: "its own address", reach: listed, peer: remotePeer, host: "tv.example.com", wantAllowed: true},
		{name: "unlisted host", reach: listed, peer: remotePeer, host: "other.lan:29310"},
		{name: "loopback peer and host", reach: listed, peer: loopbackPeer, host: "127.0.0.1:29310", wantAllowed: true},
		{name: "an IP literal", reach: listed, peer: remotePeer, host: "192.0.2.5:29310", wantAllowed: true},
		{name: "localhost", reach: listed, peer: remotePeer, host: "localhost:29310", wantAllowed: true},
		{name: "loopback peer naming another host", reach: listed, peer: loopbackPeer, host: "evil.example"},
		{name: "no name at all admits an IP literal", peer: remotePeer, host: "192.0.2.5:29310", wantAllowed: true},
		{name: "no name at all admits localhost", peer: remotePeer, host: "localhost:29310", wantAllowed: true},
		{name: "no name at all refuses a name", peer: remotePeer, host: "other.lan"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := ask(gatedHandler(t, obs.New(), c.reach, nil), c.peer, c.host, "/")
			if c.wantAllowed {
				if rec.Code != http.StatusOK {
					t.Errorf("= %d, want the request passed on", rec.Code)
				}
				return
			}
			if rec.Code != http.StatusForbidden {
				t.Fatalf("= %d, want 403", rec.Code)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Errorf("Content-Type %q, want JSON", ct)
			}
			body, err := httpwire.DecodeEnvelope(rec.Body.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			if body.Code != httpwire.CodeHostNotAllowed || body.Message != "host not allowed: "+httpserver.CanonicalHost(c.host) {
				t.Errorf("code %q message %q, want host_not_allowed and the host named", body.Code, body.Message)
			}
			if spec, _ := wirecodes.Catalog.Lookup(httpwire.CodeHostNotAllowed); body.Remediation != spec.Remediation {
				t.Errorf("remediation %q, want the catalog's %q", body.Remediation, spec.Remediation)
			}
			if id := rec.Header().Get(httpserver.HeaderRequestID); body.RequestID == "" || body.RequestID != id {
				t.Errorf("request_id %q, X-Request-ID %q, want one non-empty id", body.RequestID, id)
			}
		})
	}
}

// TestHostListSaveMovesCertificate: a saved name is answered for with no restart.
func TestHostListSaveMovesCertificate(t *testing.T) {
	b := boot(t, named(t, "nas.lan"), nil)
	c := bundleClient(t, b)
	if code, _, _ := get(t, c, "https://"+b.addr+"/", "other.lan"); code != http.StatusForbidden {
		t.Fatalf("before the save = %d, want 403", code)
	}
	named(t, "nas.lan", "other.lan")(b.stores)
	if !eventually(func() bool { code, _, _ := get(t, c, "https://"+b.addr+"/", "other.lan"); return code == http.StatusOK }) {
		t.Error("other.lan is refused after the save that lists it")
	}
}

func TestHostGateCoversEveryRoute(t *testing.T) {
	listed := accounts.Reach{Names: []string{"nas.lan"}}
	m := obs.New()
	h := gatedHandler(t, m, listed, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /api/probe", func(http.ResponseWriter, *http.Request) {})
	})
	for _, path := range []string{"/", "/api/probe", "/elsewhere"} {
		if code := ask(h, remotePeer, "other.lan", path).Code; code != http.StatusForbidden {
			t.Errorf("%s from an unlisted host = %d, want 403", path, code)
		}
		if code := ask(h, remotePeer, "nas.lan", path).Code; code == http.StatusForbidden {
			t.Errorf("%s from a listed host = 403", path)
		}
	}
	rec := httptest.NewRecorder()
	m.Handler()(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !strings.Contains(rec.Body.String(), `code="403",method="GET",refusal="host_not_allowed"`) {
		t.Errorf("no refusal recorded in http_requests_total:\n%s", rec.Body.String())
	}
	refused := ask(h, remotePeer, "other.lan", "/")
	body, err := httpwire.DecodeEnvelope(refused.Body.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if id := refused.Header().Get(httpserver.HeaderRequestID); id == "" || body.RequestID != id {
		t.Errorf("request_id %q, want the access log's X-Request-ID %q", body.RequestID, id)
	}
}

func TestBootSnapshotRefusalLogsThroughTheInstalledLogger(t *testing.T) {
	out := &syncBuffer{}
	b := boot(t, func(s *stores) {
		named(t, "nas.lan")(s)
		put(t, s.library.DB(), s.settings.Log, func(l *settings.Log) { l.Level = "warn" })
	}, func(c *Config) { c.LogOutput = out })
	if code, _, _ := get(t, bundleClient(t, b), "https://"+b.addr+"/", "evil.example"); code != http.StatusForbidden {
		t.Fatalf("an unlisted Host = %d, want 403", code)
	}
	refusals := 0
	for line := range strings.Lines(out.String()) {
		var rec struct{ Level, Msg, Host, Remote string }
		if json.Unmarshal([]byte(line), &rec) != nil || rec.Msg != "httpserver.host.refused" {
			continue
		}
		refusals++
		if rec.Level != "WARN" || rec.Host != "evil.example" || !strings.HasPrefix(rec.Remote, "127.0.0.1:") {
			t.Errorf("refusal line %+v, want WARN with host evil.example and the loopback remote", rec)
		}
	}
	if refusals != 1 {
		t.Errorf("%d refusal lines at log_level warn, want 1:\n%s", refusals, out.String())
	}
}

// TestOpsHostsFollowSave scrapes the ops listener by a name: refused while
// no name is listed, admitted once a save lists it, with no restart.
func TestOpsHostsFollowSave(t *testing.T) {
	opsAddr := make(chan net.Addr, 1)
	b := boot(t, nil, func(c *Config) {
		c.OpsAddr = "127.0.0.1:0"
		c.Ops = func(a net.Addr) { opsAddr <- a }
	})
	addr := (<-opsAddr).String()
	scrape := func() int {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+"/metrics", http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "subflux:29311"
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if code := scrape(); code != http.StatusForbidden {
		t.Fatalf("a scrape naming subflux with no allowed host = %d, want 403", code)
	}
	named(t, "subflux")(b.stores)
	if !eventually(func() bool { return scrape() == http.StatusOK }) {
		t.Error("a scrape naming subflux is refused after the save that lists it")
	}
}
