package app

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
	"github.com/cplieger/subflux/internal/wirespec"
)

// testCerts opens certificates under a temp directory for srv's authority
// list, closed when t ends.
func testCerts(t *testing.T, srv settings.Server) *httpserver.Certs {
	t.Helper()
	dir := t.TempDir()
	a, _ := srv.Authorities()
	certs, err := httpserver.OpenCerts(t.Context(), httpserver.CertConfig{
		Dir: filepath.Join(dir, "tls"), TrustBundleFile: filepath.Join(dir, "bundle.pem"), FixedName: tlsFixedName,
	}, a)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = certs.Close() })
	return certs
}

// bundleClient trusts the bundle b's boot wrote and sends the fixed name.
func bundleClient(t *testing.T, b *booted) *http.Client {
	t.Helper()
	data, err := os.ReadFile(b.paths.TrustBundle)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(data) {
		t.Fatalf("the bundle holds no certificate:\n%s", data)
	}
	return &http.Client{Timeout: waitBudget, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "subflux.internal", MinVersion: tls.VersionTLS12},
	}}
}

// get answers the status, headers and body of GET url with host as its
// Host ("" keeps the URL's).
func get(t *testing.T, c *http.Client, url, host string) (int, http.Header, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	if host != "" {
		req.Host = host
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header, body
}

func TestProductPortServesHTTPS(t *testing.T) {
	b := boot(t, validLanguages, nil)
	code, _, body := get(t, bundleClient(t, b), "https://"+b.addr+"/", "")
	if code != http.StatusOK || !bytes.Equal(body, placeholder) {
		t.Errorf("GET / over TLS = %d %q, want 200 and the placeholder", code, body)
	}
	code, h, body := get(t, &http.Client{Timeout: waitBudget}, "http://"+b.addr+"/", "")
	if code != http.StatusBadRequest || !strings.Contains(string(body), "Client sent an HTTP request to an HTTPS server.") {
		t.Errorf("plain GET / = %d %q, want Go's 400 for plain HTTP on a TLS port", code, body)
	}
	for _, name := range []string{"Content-Security-Policy", "X-Request-Id", "Strict-Transport-Security"} {
		if v := h.Get(name); v != "" {
			t.Errorf("the plain answer carries %s %q, want none of the app's headers", name, v)
		}
	}
	for path, want := range map[string]fs.FileMode{
		filepath.Join(b.paths.TLSDir, "root.pem"): 0o600,
		filepath.Join(b.paths.TLSDir, "leaf.pem"): 0o600,
		b.paths.TrustBundle:                       0o644,
	} {
		if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != want {
			t.Errorf("%s: %v, %v, want mode %v", filepath.Base(path), fi, err, want)
		}
	}
}

// TestHSTSOnlyOnHTTPS pins Strict-Transport-Security on every answer to a
// request that counts as HTTPS, refusals included.
func TestHSTSOnlyOnHTTPS(t *testing.T) {
	b := boot(t, "server:\n  allowed_hosts: [nas.lan]\n"+validLanguages, nil)
	c := bundleClient(t, b)
	for name, r := range map[string]struct {
		path, host string
		code       int
	}{
		"a 200":          {"/", "nas.lan", http.StatusOK},
		"a 404":          {"/nothing", "nas.lan", http.StatusNotFound},
		"a refused host": {"/", "other.lan", http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			code, h, body := get(t, c, "https://"+b.addr+r.path, r.host)
			if code != r.code {
				t.Errorf("= %d %q, want %d", code, body, r.code)
			}
			if r.code == http.StatusForbidden {
				if e := envelope(t, h, body); e.Code != httpwire.CodeHostNotAllowed {
					t.Errorf("code %q, want host_not_allowed", e.Code)
				}
			}
			if got := h.Get("Strict-Transport-Security"); got != "max-age=31536000" {
				t.Errorf("Strict-Transport-Security %q, want max-age=31536000", got)
			}
		})
	}
}

// TestHostListApply pins apply's two outcomes on a changed alias list: a
// persist error leaves the old list and serving certificate live, and a
// persist that stores publishes the new list with a re-issued certificate.
func TestHostListApply(t *testing.T) {
	st, err := status.New(t.Context(), statustest.NewMemPersister())
	if err != nil {
		t.Fatal(err)
	}
	before, _ := loaded(t, "server:\n  allowed_hosts: [nas.lan]\n"+validLanguages).Server()
	after, _ := loaded(t, "server:\n  allowed_hosts: [nas.lan, other.lan]\n"+validLanguages).Server()
	certs := testCerts(t, before)
	hosts := newHostList(certs, st, before)
	served := certs.ServingFingerprint()
	refused := errors.New("persist refused")
	if err := hosts.apply(after, func() error { return refused }); !errors.Is(err, refused) {
		t.Errorf("apply with a failing persist = %v, want its error", err)
	}
	if a, _ := before.Authorities(); certs.Authorities() != a || certs.ServingFingerprint() != served {
		t.Error("a failed persist changed the live list or the serving certificate")
	}
	persisted := false
	if err := hosts.apply(after, func() error { persisted = true; return nil }); err != nil || !persisted {
		t.Fatalf("apply = %v with persist run %v, want nil and run", err, persisted)
	}
	if a, _ := after.Authorities(); certs.Authorities() != a || certs.ServingFingerprint() == served {
		t.Error("a stored persist left the old list or serving certificate live")
	}
	runs := 0
	if err := hosts.apply(after, func() error { runs++; return nil }); err != nil || runs != 1 || certs.Authorities() == nil {
		t.Errorf("apply of the live list = %v with %d persist runs, want nil and one", err, runs)
	}
}

// TestGateCredentialNamesCoverTable pins the gates' credential names to the
// API table's schemes: each cookie a scheme carries a key in is one the
// gates test for, and a mutual-TLS scheme sets EveryWrite.
func TestGateCredentialNamesCoverTable(t *testing.T) {
	names := gateConfig(nil, nil).CredentialNames()
	for _, s := range wirespec.Table().Schemes {
		switch s.Kind {
		case httpwire.SchemeAPIKeyCookie:
			if !slices.Contains(names.Cookies, s.Param) {
				t.Errorf("scheme %s's cookie %q is not a gate credential %v", s.Name, s.Param, names.Cookies)
			}
		case httpwire.SchemeMutualTLS:
			if !names.EveryWrite {
				t.Errorf("scheme %s is mutual TLS and EveryWrite is unset", s.Name)
			}
		default:
		}
	}
}

// TestRunRefusesUnloadableRoot pins a root file that does not load: Run
// returns before serving, its log line names the file, and the store is
// closed.
func TestRunRefusesUnloadableRoot(t *testing.T) {
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })
	paths := testPaths(t, t.TempDir())
	if err := os.MkdirAll(paths.TLSDir, 0o700); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(paths.TLSDir, "root.pem")
	if err := os.WriteFile(root, []byte("not a certificate\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var logs syncBuffer
	err := Run(t.Context(), Config{Paths: paths, LogOutput: &logs})
	if err == nil || !strings.Contains(err.Error(), "could not open the TLS certificates") || strings.Contains(err.Error(), root) {
		t.Errorf("Run = %v, want the certificates' refusal with no path", err)
	}
	var line struct{ Msg, File, Error string }
	for l := range strings.Lines(logs.String()) {
		if json.Unmarshal([]byte(l), &line) == nil && line.Msg == "could not open the TLS certificates" {
			break
		}
	}
	if line.File != "root.pem" || line.Error == "" || line.Error == "an unexpected error" {
		t.Errorf("the refusal line names file %q and error %q, want root.pem and the refusal's sentence:\n%s", line.File, line.Error, logs.String())
	}
	storeReleased(t, paths)
}
