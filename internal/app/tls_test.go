package app

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/go/errcode"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/adminsock"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
	"github.com/cplieger/subflux/internal/wirecodes"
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
	return &http.Client{Timeout: waitBudget, Transport: &http.Transport{TLSClientConfig: bundleTLS(t, b, tlsFixedName)}}
}

// bundleTLS trusts the bundle b's boot wrote and sends name.
func bundleTLS(t *testing.T, b *booted, name string) *tls.Config {
	t.Helper()
	data, err := os.ReadFile(b.paths.TrustBundle)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(data) {
		t.Fatalf("the bundle holds no certificate:\n%s", data)
	}
	return &tls.Config{RootCAs: pool, ServerName: name, MinVersion: tls.VersionTLS12}
}

// servedLeaf is the certificate a new TLS handshake with b's HTTPS port
// verifies for name.
func servedLeaf(t *testing.T, b *booted, name string) *x509.Certificate {
	t.Helper()
	conn, err := (&tls.Dialer{Config: bundleTLS(t, b, name)}).DialContext(t.Context(), "tcp", b.addr)
	if err != nil {
		t.Fatalf("a handshake for %s: %v", name, err)
	}
	defer func() { _ = conn.Close() }()
	return conn.(*tls.Conn).ConnectionState().PeerCertificates[0]
}

// fingerprints is b's admin socket's fingerprint answer.
func fingerprints(t *testing.T, b *booted) adminsock.Fingerprints {
	t.Helper()
	reply, err := adminsock.Call(t.Context(), b.paths.Socket, &adminsock.Request{Command: adminsock.Fingerprint})
	if err != nil || reply.Fingerprints == nil {
		t.Fatalf("fingerprint = %+v, %v", reply.Fingerprints, err)
	}
	return *reply.Fingerprints
}

// bundleRoot is the fingerprint of the one certificate in b's bundle.
func bundleRoot(t *testing.T, b *booted) string {
	t.Helper()
	data, err := os.ReadFile(b.paths.TrustBundle)
	if err != nil {
		t.Fatal(err)
	}
	block, rest := pem.Decode(data)
	if block == nil || len(bytes.TrimSpace(rest)) != 0 {
		t.Fatalf("the bundle is not one certificate:\n%s", data)
	}
	return adminsock.FingerprintText(sha256.Sum256(block.Bytes))
}

// TestFingerprints pins the fingerprint verb: the root line is the bundle's
// root across a host-list Save and a restart, and the serving line is the
// certificate a new handshake receives, moving at that Save.
func TestFingerprints(t *testing.T) {
	b := boot(t, "server:\n  allowed_hosts: [nas.lan]\n"+validLanguages, nil)
	first := fingerprints(t, b)
	if root := bundleRoot(t, b); first.Root != root {
		t.Errorf("root line %s, want the bundle's %s", first.Root, root)
	}
	if leaf := adminsock.FingerprintText(sha256.Sum256(servedLeaf(t, b, tlsFixedName).Raw)); first.Serving != leaf {
		t.Errorf("serving line %s, want the served certificate's %s", first.Serving, leaf)
	}
	saveText(t, b.svc, "server:\n  allowed_hosts: [nas.lan, other.lan]\n"+validLanguages)
	saved := fingerprints(t, b)
	if saved.Root != first.Root {
		t.Errorf("root line after the save %s, want %s", saved.Root, first.Root)
	}
	leaf := adminsock.FingerprintText(sha256.Sum256(servedLeaf(t, b, tlsFixedName).Raw))
	if saved.Serving == first.Serving || saved.Serving != leaf {
		t.Errorf("serving line after the save %s (before %s), want the re-issued certificate's %s", saved.Serving, first.Serving, leaf)
	}
	b.cancel()
	if err := b.wait(t); err != nil {
		t.Fatalf("Run = %v", err)
	}
	again := boot(t, "", func(c *Config) { c.Paths = b.paths })
	if got := fingerprints(t, again); got.Root != first.Root {
		t.Errorf("root line after a restart %s, want %s", got.Root, first.Root)
	}
}

// TestServingCertNames pins the serving certificate's names: a Save adding
// an allowed host re-issues a certificate naming it, served from the next
// handshake, while a connection opened before the Save keeps answering.
func TestServingCertNames(t *testing.T) {
	b := boot(t, validLanguages, nil)
	if leaf := servedLeaf(t, b, tlsFixedName); slices.Contains(leaf.DNSNames, "nas.lan") {
		t.Fatalf("before the save the certificate names %v", leaf.DNSNames)
	}
	c := bundleClient(t, b)
	before := getOver(t, c, b)
	saveText(t, b.svc, "server:\n  allowed_hosts: [nas.lan]\n"+validLanguages)
	after := getOver(t, c, b)
	if !after.reused || !after.leaf.Equal(before.leaf) || after.code != http.StatusOK {
		t.Errorf("the open connection after the save: reused %v, same certificate %v, status %d; want reused, the same and 200", after.reused, after.leaf.Equal(before.leaf), after.code)
	}
	leaf := servedLeaf(t, b, "nas.lan")
	for _, name := range []string{tlsFixedName, "localhost", "nas.lan"} {
		if !slices.Contains(leaf.DNSNames, name) {
			t.Errorf("the re-issued certificate's names %v lack %s", leaf.DNSNames, name)
		}
	}
	for _, ip := range []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.IPv6Loopback()} {
		if !slices.ContainsFunc(leaf.IPAddresses, func(a net.IP) bool { got, _ := netip.AddrFromSlice(a); return got.Unmap() == ip }) {
			t.Errorf("the re-issued certificate's addresses %v lack %s", leaf.IPAddresses, ip)
		}
	}
}

// answer is one request's status, its connection's certificate, and
// whether the connection was an open one.
type answer struct {
	leaf   *x509.Certificate
	code   int
	reused bool
}

// getOver is GET / on b's HTTPS port through c.
func getOver(t *testing.T, c *http.Client, b *booted) answer {
	t.Helper()
	var a answer
	ctx := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{GotConn: func(i httptrace.GotConnInfo) { a.reused = i.Reused }})
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+b.addr+"/", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		t.Fatal(err)
	}
	a.code, a.leaf = resp.StatusCode, resp.TLS.PeerCertificates[0]
	return a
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
// request that counts as HTTPS, refusals included, and on no other: a direct
// TLS request, or the trusted proxy's with one X-Forwarded-Proto: https.
func TestHSTSOnlyOnHTTPS(t *testing.T) {
	b := boot(t, plainConfig, nil)
	c := bundleClient(t, b)
	forwarded := http.Header{"X-Forwarded-Proto": {"https"}}
	t.Run("the HTTPS port", func(t *testing.T) {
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
	})
	t.Run("the HTTP port", func(t *testing.T) {
		for name, r := range map[string]struct {
			ask  plainAsk
			code int
			hsts bool
		}{
			"the proxy's HTTPS 200":         {plainAsk{path: "/", host: "nas.lan", from: proxyPeer, header: forwarded}, http.StatusOK, true},
			"the proxy's HTTPS 404":         {plainAsk{path: "/nothing", host: "nas.lan", from: proxyPeer, header: forwarded}, http.StatusNotFound, true},
			"the proxy's HTTPS 403":         {plainAsk{path: "/", host: "other.lan", from: proxyPeer, header: forwarded}, http.StatusForbidden, true},
			"the proxy with no proto":       {plainAsk{path: "/", host: "nas.lan", from: proxyPeer}, http.StatusBadRequest, false},
			"a direct redirect":             {plainAsk{path: "/", host: "nas.lan"}, http.StatusPermanentRedirect, false},
			"an untrusted peer claiming it": {plainAsk{path: "/", host: "nas.lan", header: forwarded}, http.StatusPermanentRedirect, false},
			"a direct write":                {plainAsk{method: http.MethodPost, path: "/", host: "nas.lan", body: []byte("{}")}, http.StatusForbidden, false},
			"a direct refused host":         {plainAsk{path: "/", host: "other.lan"}, http.StatusForbidden, false},
		} {
			t.Run(name, func(t *testing.T) {
				a := r.ask.send(t, b)
				code, h, body := a.code, a.header, a.body
				if code != r.code {
					t.Errorf("= %d %q, want %d", code, body, r.code)
				}
				if got, want := h.Get("Strict-Transport-Security"), map[bool]string{true: "max-age=31536000"}[r.hsts]; got != want {
					t.Errorf("Strict-Transport-Security %q, want %q", got, want)
				}
			})
		}
	})
}

// proxyPeer is the trusted proxy's one address in the HTTP port's tests;
// every other plain request comes from 127.0.0.1, a direct client.
const proxyPeer = "127.0.0.2"

// plainConfig trusts proxyPeer and lists nas.lan.
const plainConfig = "server:\n  trusted_proxies: [" + proxyPeer + "]\n  allowed_hosts: [nas.lan]\n" + validLanguages

// plainClient follows no redirect and dials from the loopback address from.
func plainClient(from string) *http.Client {
	d := &net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(from)}}
	return &http.Client{
		Timeout:       waitBudget,
		Transport:     &http.Transport{DialContext: d.DialContext},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// plainAsk is one request to the HTTP port: method, path, Host, headers and a
// body (nil for none).
type plainAsk struct {
	header             http.Header
	method, path, host string
	from               string
	body               []byte
}

// plainAnswer is the HTTP port's answer to one plainAsk; closed reports a
// Connection: close, which Go's client takes out of header.
type plainAnswer struct {
	header http.Header
	body   []byte
	code   int
	closed bool
}

// send answers a on b's HTTP port.
func (a plainAsk) send(t *testing.T, b *booted) plainAnswer {
	t.Helper()
	var body io.Reader = http.NoBody
	if a.body != nil {
		body = bytes.NewReader(a.body)
	}
	method, from := cmp.Or(a.method, http.MethodGet), cmp.Or(a.from, "127.0.0.1")
	req, err := http.NewRequestWithContext(t.Context(), method, "http://"+b.plainAddr+a.path, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = a.host
	maps.Copy(req.Header, a.header)
	resp, err := plainClient(from).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return plainAnswer{header: resp.Header, body: got, code: resp.StatusCode, closed: resp.Close}
}

// TestHTTPPortServesTwoThings pins the HTTP port: a redirect to the HTTPS
// port for a credential-free direct read, the trusted proxy's HTTPS request
// served, and every other request refused before any route or body read.
func TestHTTPPortServesTwoThings(t *testing.T) {
	b := boot(t, plainConfig, nil)
	_, httpsPort, _ := net.SplitHostPort(b.addr)
	const secret = "SECRETVALUE"
	cookie := func(name string) http.Header { return http.Header{"Cookie": {name + "=" + secret}} }
	t.Run("redirects", func(t *testing.T) {
		for name, c := range map[string]struct {
			ask  plainAsk
			want string
		}{
			"an IP literal":      {plainAsk{path: "/setup?x=1", host: "192.0.2.10"}, "https://192.0.2.10:" + httpsPort + "/setup?x=1"},
			"a listed host":      {plainAsk{path: "/setup?x=1", host: "nas.lan"}, "https://nas.lan:" + httpsPort + "/setup?x=1"},
			"another cookie":     {plainAsk{path: "/", host: "nas.lan", header: cookie("theme")}, "https://nas.lan:" + httpsPort + "/"},
			"an untrusted claim": {plainAsk{path: "/", host: "nas.lan", header: http.Header{"X-Forwarded-Proto": {"https"}}}, "https://nas.lan:" + httpsPort + "/"},
		} {
			t.Run(name, func(t *testing.T) {
				a := c.ask.send(t, b)
				code, h, body := a.code, a.header, a.body
				if code != http.StatusPermanentRedirect || h.Get("Location") != c.want {
					t.Errorf("= %d to %q %q, want 308 to %s", code, h.Get("Location"), body, c.want)
				}
			})
		}
	})
	t.Run("refusals", func(t *testing.T) {
		big := bytes.Repeat([]byte("a"), 70<<10)
		for name, c := range map[string]struct {
			ask   plainAsk
			code  int
			want  errcode.Code
			close bool
		}{
			"an unlisted host":        {plainAsk{path: "/", host: "evil.example"}, http.StatusForbidden, httpwire.CodeHostNotAllowed, false},
			"an Authorization header": {plainAsk{path: "/", host: "nas.lan", header: http.Header{"Authorization": {"Bearer " + secret}}}, http.StatusForbidden, httpwire.CodeAuthHTTPSRequired, true},
			"the session cookie":      {plainAsk{path: "/", host: "nas.lan", header: cookie("__Host-sfx_session")}, http.StatusForbidden, httpwire.CodeAuthHTTPSRequired, true},
			"the device cookie":       {plainAsk{path: "/", host: "nas.lan", header: cookie("__Host-sfx_session_device")}, http.StatusForbidden, httpwire.CodeAuthHTTPSRequired, true},
			"a write over its limit": {
				plainAsk{method: http.MethodPost, path: "/api/auth/setup/password", host: "nas.lan", body: big},
				http.StatusForbidden, httpwire.CodeAuthHTTPSRequired, true,
			},
			"the proxy with no X-Forwarded-Proto": {plainAsk{path: "/", host: "nas.lan", from: proxyPeer}, http.StatusBadRequest, httpwire.CodeForwardedProtoRequired, true},
		} {
			t.Run(name, func(t *testing.T) {
				a := c.ask.send(t, b)
				code, h, body := a.code, a.header, a.body
				if code != c.code {
					t.Errorf("= %d %q, want %d", code, body, c.code)
				}
				if e := envelope(t, h, body); e.Code != c.want {
					t.Errorf("code %q, want %s", e.Code, c.want)
				}
				if spec, _ := wirecodes.Catalog.Lookup(c.want); !strings.Contains(string(body), spec.Remediation) {
					t.Errorf("body %q, want the catalog's remediation %q", body, spec.Remediation)
				}
				if a.closed != c.close {
					t.Errorf("Connection: close %v, want %v", a.closed, c.close)
				}
				if strings.Contains(string(body), secret) || strings.Contains(fmt.Sprint(h), secret) {
					t.Errorf("the answer echoes the credential: %v %q", h, body)
				}
			})
		}
	})
	t.Run("the proxy's HTTPS request", func(t *testing.T) {
		a := plainAsk{path: "/", host: "nas.lan", from: proxyPeer, header: http.Header{"X-Forwarded-Proto": {"https"}}}.send(t, b)
		if a.code != http.StatusOK || !bytes.Equal(a.body, placeholder) {
			t.Errorf("= %d %q, want 200 and the placeholder", a.code, a.body)
		}
	})
}

// TestHTTPPortRefusalsInCatalog pins the HTTP port's two transport refusals
// to wirecodes.Catalog: each answers the catalog's status and remediation.
func TestHTTPPortRefusalsInCatalog(t *testing.T) {
	markers := markRemediations(t, httpwire.CodeAuthHTTPSRequired, httpwire.CodeForwardedProtoRequired)
	b := boot(t, plainConfig, nil)
	for code, ask := range map[errcode.Code]plainAsk{
		httpwire.CodeAuthHTTPSRequired:      {method: http.MethodPost, path: "/", host: "nas.lan", body: []byte("{}")},
		httpwire.CodeForwardedProtoRequired: {path: "/", host: "nas.lan", from: proxyPeer},
	} {
		t.Run(string(code), func(t *testing.T) {
			spec, ok := wirecodes.Catalog.Lookup(code)
			if !ok {
				t.Fatalf("%s is not in the catalog", code)
			}
			a := ask.send(t, b)
			if e := envelope(t, a.header, a.body); a.code != spec.Status || e.Code != code || e.Remediation != markers[code] {
				t.Errorf("= %d %+v, want %d %s with the catalog's remediation", a.code, e, spec.Status, code)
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

// TestHostListApplyLeafUnwritten pins a serving certificate file write that
// fails after persist stored the list: apply returns nil, the new list is
// live and the store records the unwritten file.
func TestHostListApplyLeafUnwritten(t *testing.T) {
	st, err := status.New(t.Context(), statustest.NewMemPersister())
	if err != nil {
		t.Fatal(err)
	}
	before, _ := loaded(t, "server:\n  allowed_hosts: [nas.lan]\n"+validLanguages).Server()
	after, _ := loaded(t, "server:\n  allowed_hosts: [nas.lan, other.lan]\n"+validLanguages).Server()
	dir := filepath.Join(t.TempDir(), "tls")
	a, _ := before.Authorities()
	certs, err := httpserver.OpenCerts(t.Context(), httpserver.CertConfig{
		Dir: dir, TrustBundleFile: filepath.Join(filepath.Dir(dir), "bundle.pem"), FixedName: tlsFixedName,
	}, a)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = certs.Close() })
	leaf := filepath.Join(dir, "leaf.pem")
	if err := os.Remove(leaf); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(leaf, "block"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := newHostList(certs, st, before).apply(after, func() error { return nil }); err != nil {
		t.Fatalf("apply = %v, want nil", err)
	}
	if want, _ := after.Authorities(); certs.Authorities() != want {
		t.Error("the new list is not live after the leaf file write failed")
	}
	if certs.Facts().LeafFileUnwrittenSince.IsZero() {
		t.Error("Facts().LeafFileUnwrittenSince is zero after the leaf file write failed")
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
// returns before serving, in subflux's words and with no path, its log line
// names the file, and the store is closed.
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
	runRefusesRoot(t, paths, "root.pem", "root.pem in the TLS directory does not load; it must be a regular file, not a link, owned by subflux's user at mode 0600 and holding the root, so fix its owner or mode, or restore your copy of it")
}

// TestRunRefusesCandidateWithoutRoot pins a staged candidate whose root
// file is gone: Run refuses to start, saying how to recover, and its log
// line names the candidate file.
func TestRunRefusesCandidateWithoutRoot(t *testing.T) {
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })
	paths := testPaths(t, t.TempDir())
	a, _ := httpserver.NewAuthorities(nil, nil)
	certs, err := httpserver.OpenCerts(t.Context(), httpserver.CertConfig{Dir: paths.TLSDir, TrustBundleFile: paths.TrustBundle, FixedName: tlsFixedName}, a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := certs.StageRoot(); err != nil {
		t.Fatal(err)
	}
	if err := certs.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(paths.TLSDir, "root.pem")); err != nil {
		t.Fatal(err)
	}
	runRefusesRoot(t, paths, "root.candidate.pem", "root.pem is gone while a candidate root is staged; restore your copy of root.pem, or rename root.candidate.pem to root.pem if it loads, or remove it for a new root; either of the last two costs every proxy and client a re-pin")
}

// runRefusesRoot runs over paths and requires the TLS certificates'
// refusal: words in Run's error with no path, the same words and file in
// its log line, and the store closed.
func runRefusesRoot(t *testing.T, paths Paths, file, words string) {
	t.Helper()
	var logs syncBuffer
	err := Run(t.Context(), Config{Paths: paths, LogOutput: &logs})
	if want := "could not open the TLS certificates: " + words; err == nil || err.Error() != want {
		t.Errorf("Run = %v, want %q", err, want)
	}
	var line struct {
		Msg, Error string
		Refusal    adminsock.RootRefusal
	}
	for l := range strings.Lines(logs.String()) {
		if json.Unmarshal([]byte(l), &line) == nil && line.Msg == "could not open the TLS certificates" {
			break
		}
	}
	if line.Refusal.File != file || line.Error != words {
		t.Errorf("the refusal line names file %q and error %q, want %s and %q:\n%s", line.Refusal.File, line.Error, file, words, logs.String())
	}
	storeReleased(t, paths)
}
