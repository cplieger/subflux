package app

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/clientaddr"
	"github.com/cplieger/subflux/internal/obs"
	"github.com/cplieger/subflux/internal/provider/providers"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/wirecodes"
)

// loaded is the snapshot settings.Load gives config text.
func loaded(t *testing.T, text string) settings.Snapshot {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return settings.Load(path, registries(providers.New(), filepath.Join(dir, "subflux.bolt")))
}

// ask sends method path from peer with host through h.
func ask(h http.Handler, peer, host, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, http.NoBody)
	req.RemoteAddr, req.Host = peer, host
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

const (
	remotePeer   = "192.0.2.7:51000"
	loopbackPeer = "127.0.0.1:51000"
)

func TestHostGate(t *testing.T) {
	listed := loaded(t, "server:\n  allowed_hosts: [nas.lan]\n"+validLanguages)
	if listed.Mode() != settings.ModeActive {
		t.Fatalf("the listed fixture is %v, want Active", listed.Mode())
	}
	failed := loaded(t, "server:\n  allowed_hosts: [nas.lan, 'bad host']\n"+validLanguages)
	if _, ok := failed.Server(); ok {
		t.Fatal("the failed fixture's server section parsed")
	}
	cases := []struct {
		snap        settings.Snapshot
		name        string
		peer, host  string
		wantAllowed bool
	}{
		{name: "listed host", snap: listed, peer: remotePeer, host: "nas.lan:8374", wantAllowed: true},
		{name: "unlisted host", snap: listed, peer: remotePeer, host: "other.lan:8374"},
		{name: "loopback peer and host", snap: listed, peer: loopbackPeer, host: "127.0.0.1:8374", wantAllowed: true},
		{name: "listed section admits an IP literal", snap: listed, peer: remotePeer, host: "192.0.2.5:8374", wantAllowed: true},
		{name: "listed section admits localhost", snap: listed, peer: remotePeer, host: "localhost:8374", wantAllowed: true},
		{name: "loopback peer naming another host", snap: listed, peer: loopbackPeer, host: "evil.example"},
		{name: "empty list admits an IP literal", snap: loaded(t, validLanguages), peer: remotePeer, host: "192.0.2.5:8374", wantAllowed: true},
		{name: "empty list admits localhost", snap: loaded(t, validLanguages), peer: remotePeer, host: "localhost:8374", wantAllowed: true},
		{name: "empty list refuses a name", snap: loaded(t, validLanguages), peer: remotePeer, host: "other.lan"},
		{name: "failed section keeps its parsed entries", snap: failed, peer: remotePeer, host: "nas.lan", wantAllowed: true},
		{name: "failed section admits an IP literal", snap: failed, peer: remotePeer, host: "192.0.2.5:8374", wantAllowed: true},
		{name: "failed section refuses an unlisted name", snap: failed, peer: remotePeer, host: "other.lan"},
		{name: "unreadable file admits an IP literal", snap: loaded(t, "- not a mapping\n"), peer: remotePeer, host: "192.0.2.5:8374", wantAllowed: true},
		{name: "unreadable file admits localhost", snap: loaded(t, "- not a mapping\n"), peer: remotePeer, host: "localhost", wantAllowed: true},
		{name: "unreadable file refuses a name", snap: loaded(t, "- not a mapping\n"), peer: loopbackPeer, host: "nas.lan"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := hostGate(func() settings.Snapshot { return c.snap })(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusTeapot)
			}))
			rec := ask(h, c.peer, c.host, "/")
			if c.wantAllowed {
				if rec.Code != http.StatusTeapot {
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
			if body.Code != httpwire.CodeHostNotAllowed || body.Message != "host not allowed" {
				t.Errorf("code %q message %q, want host_not_allowed and host not allowed", body.Code, body.Message)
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

func TestHostGateReadsSnapshotPerRequest(t *testing.T) {
	var snap atomic.Pointer[settings.Snapshot]
	listed, other := loaded(t, "server:\n  allowed_hosts: [nas.lan]\n"+validLanguages), loaded(t, "server:\n  allowed_hosts: [other.lan]\n"+validLanguages)
	snap.Store(&listed)
	h := handler(obs.New(), func() settings.Snapshot { return *snap.Load() }, noProxies, clientaddr.NewDetector(), nil)
	if code := ask(h, remotePeer, "other.lan", "/").Code; code != http.StatusForbidden {
		t.Fatalf("before the save = %d, want 403", code)
	}
	snap.Store(&other)
	if code := ask(h, remotePeer, "other.lan", "/").Code; code != http.StatusOK {
		t.Errorf("after the save listed other.lan = %d, want 200", code)
	}
}

func TestHostGateCoversEveryRoute(t *testing.T) {
	listed := loaded(t, "server:\n  allowed_hosts: [nas.lan]\n"+validLanguages)
	m := obs.New()
	h := handler(m, func() settings.Snapshot { return listed }, noProxies, clientaddr.NewDetector(), func(mux *http.ServeMux) {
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
	if !strings.Contains(rec.Body.String(), `status="403"`) {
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
	b := boot(t, "server:\n  allowed_hosts: [nas.lan]\n  log_level: warn\n"+validLanguages, func(c *Config) { c.LogOutput = out })
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+b.addr+"/", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "evil.example"
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("an unlisted Host = %d, want 403", resp.StatusCode)
	}
	refusals := 0
	for line := range strings.Lines(out.String()) {
		var rec struct{ Level, Msg, Host, Remote string }
		if json.Unmarshal([]byte(line), &rec) != nil || rec.Msg != "httpserver: host not allowed" {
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
// allowed_hosts lists nothing, admitted from the Save that lists it, with no
// restart.
func TestOpsHostsFollowSave(t *testing.T) {
	opsAddr := make(chan net.Addr, 1)
	b := boot(t, validLanguages, func(c *Config) {
		c.OpsAddr = "127.0.0.1:0"
		c.Ops = func(a net.Addr) { opsAddr <- a }
	})
	addr := (<-opsAddr).String()
	scrape := func() int {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+"/metrics", http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "subflux:8375"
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
	saveText(t, b.svc, validLanguages+"server:\n  allowed_hosts: [subflux]\n")
	if code := scrape(); code != http.StatusOK {
		t.Errorf("a scrape naming subflux after the Save listed it = %d, want 200", code)
	}
}
