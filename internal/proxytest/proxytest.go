// Package proxytest runs an HTTP proxy beside a TLS target on a
// non-loopback address, so a test can tell whether a client sent its
// request through the proxy it was given, or dialed the target direct.
// httpclient.ProxyFunc never proxies a loopback host, so a loopback target
// would read as direct whatever the client does.
package proxytest

import (
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/ssrf/v2"
	"github.com/cplieger/subflux/internal/testchild"
)

// targetKey hands a child started by RunWithEnvironmentProxy its target.
const targetKey = "SUBFLUX_PROXYTEST_TARGET"

// quiet drops the servers' log of the handshakes an untrusting client
// fails.
var quiet = log.New(io.Discard, "", 0)

// Rig is a proxy and a target. The proxy answers each request itself with
// the rig's handler, a CONNECT tunnel through TLS with httptest's
// certificate, and records the host it was asked for; the target answers
// direct dials with the same handler and counts them.
type Rig struct {
	srv *httptest.Server
	// URL is the proxy's http URL, on loopback.
	URL string
	// Target is the target's host:port, on a non-loopback address.
	Target  string
	proxied []string
	direct  atomic.Int64
	mu      sync.Mutex
}

// New serves h, nil answering 404, at a proxy and a target until t ends.
// It fails t when the host has no non-loopback IPv4 address.
func New(t testing.TB, h http.Handler) *Rig {
	t.Helper()
	if h == nil {
		h = http.NotFoundHandler()
	}
	r := &Rig{}
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", net.JoinHostPort(hostAddress(t), "0"))
	if err != nil {
		t.Fatalf("proxytest: listen: %v", err)
	}
	r.srv = httptest.NewUnstartedServer(h)
	r.srv.Listener = &counted{Listener: ln, n: &r.direct}
	r.srv.Config.ErrorLog = quiet
	r.srv.StartTLS()
	t.Cleanup(r.srv.Close)
	r.Target = ln.Addr().String()

	tunnels := &chanListener{conns: make(chan net.Conn), done: make(chan struct{}), addr: ln.Addr()}
	inner := &http.Server{Handler: h, ErrorLog: quiet} // #nosec G112 -- test server, closed with the test
	go func() { _ = inner.Serve(tunnels) }()
	t.Cleanup(func() { _ = inner.Close() })

	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.record(req.Host)
		if req.Method != http.MethodConnect {
			h.ServeHTTP(w, req)
			return
		}
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		if _, err := conn.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n")); err != nil {
			_ = conn.Close()
			return
		}
		tunnels.push(tls.Server(conn, r.srv.TLS.Clone()))
	}))
	t.Cleanup(proxy.Close)
	r.URL = proxy.URL
	return r
}

// Func is the proxy function an app builds from HTTP_PROXY and HTTPS_PROXY
// naming the rig's proxy and NO_PROXY set to noProxy.
func (r *Rig) Func(t testing.TB, noProxy string) func(*http.Request) (*url.URL, error) {
	t.Helper()
	fn, err := httpclient.ProxyFunc(r.URL, r.URL, noProxy)
	if err != nil {
		t.Fatalf("proxytest: ProxyFunc: %v", err)
	}
	return fn
}

// Host is the target's address without its port, for a NO_PROXY entry.
func (r *Rig) Host() string {
	h, _, _ := net.SplitHostPort(r.Target)
	return h
}

// Client trusts the certificate the target and the proxy's tunnels present.
func (r *Rig) Client() *http.Client { return r.srv.Client() }

func (r *Rig) record(host string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.proxied = append(r.proxied, host)
}

// Proxied is every host the proxy was asked for, in order.
func (r *Rig) Proxied() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.proxied)
}

// Direct counts the connections the target accepted.
func (r *Rig) Direct() int { return int(r.direct.Load()) }

// WantProxied fails t unless the proxy was asked for want and the target
// accepted no connection.
func (r *Rig) WantProxied(t testing.TB, want string) {
	t.Helper()
	if got := r.Proxied(); !slices.Contains(got, want) || r.Direct() != 0 {
		t.Errorf("proxy asked for %q and the target dialed %d times, want %q through the proxy and no direct dial", got, r.Direct(), want)
	}
}

// WantDirect fails t unless the target accepted a connection and the proxy
// was asked for nothing.
func (r *Rig) WantDirect(t testing.TB) {
	t.Helper()
	if got := r.Proxied(); len(got) != 0 || r.Direct() == 0 {
		t.Errorf("proxy asked for %q and the target dialed %d times, want a direct dial and nothing through the proxy", got, r.Direct())
	}
}

// ChildTarget is the target a parent's RunWithEnvironmentProxy handed this
// process, and whether this process is such a child.
func ChildTarget() (string, bool) {
	target := os.Getenv(targetKey)
	return target, target != ""
}

// RunWithEnvironmentProxy runs t's test again in a child of the test
// binary whose every proxy key names r's proxy, with no NO_PROXY, and whose
// ChildTarget is r's target; it fails t when the child fails. net/http
// reads the environment's proxy once per process, so only a fresh process
// is sure to see the keys.
func (r *Rig) RunWithEnvironmentProxy(t *testing.T) {
	t.Helper()
	parts := strings.Split(t.Name(), "/")
	for i, p := range parts {
		parts[i] = "^" + regexp.QuoteMeta(p) + "$"
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run="+strings.Join(parts, "/"), "-test.count=1") // #nosec G204 G702 -- the test binary itself
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return slices.Contains([]string{"http_proxy", "HTTP_PROXY", "https_proxy", "HTTPS_PROXY", "no_proxy", "NO_PROXY", "GORACE", targetKey}, k)
	})
	env = append(env, "http_proxy="+r.URL, "HTTP_PROXY="+r.URL, "https_proxy="+r.URL, "HTTPS_PROXY="+r.URL,
		"GORACE="+testchild.GORACE(), targetKey+"="+r.Target)
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("proxytest: child: %v\n%s", err, out)
	}
}

// WantAddressCheckedBeforeSOCKS fails t unless the transport build makes
// over a socks5:// proxy refuses a private target with ssrf's address check
// before dialing the proxy, and sends a public one to the proxy. net/http's
// own SOCKS dial would hand the proxy the target unchecked.
func WantAddressCheckedBeforeSOCKS(t *testing.T, build func(proxy func(*http.Request) (*url.URL, error)) http.RoundTripper) {
	t.Helper()
	for _, tc := range []struct {
		name, target string
		private      bool
	}{
		{"a private target is refused before the proxy", "10.1.2.3", true},
		{"a public target is sent to the proxy", "1.1.1.1", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proxy, dialed := socks5(t)
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+tc.target+"/", http.NoBody)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := build(proxy).RoundTrip(req)
			if err == nil {
				_ = resp.Body.Close()
				t.Fatal("the request succeeded, want it refused or failed at the proxy")
			}
			e, refused := errors.AsType[*ssrf.Error](err)
			switch {
			case tc.private && (!refused || e.Kind != ssrf.KindNonPublicIP || dialed() != 0):
				t.Errorf("err = %v with the proxy dialed %d times, want ssrf's refusal of the private address and no dial", err, dialed())
			case !tc.private && dialed() == 0:
				t.Errorf("err = %v with the proxy never dialed, want the public target sent to the proxy", err)
			}
		})
	}
}

// socks5 is the proxy function httpclient.ProxyFunc builds from a
// socks5:// setting naming a loopback listener, which closes every
// connection unanswered, and a count of the connections it accepted.
func socks5(t *testing.T) (proxy func(*http.Request) (*url.URL, error), dialed func() int) {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("proxytest: listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	var n atomic.Int64
	go func() {
		for {
			c, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			n.Add(1)
			_ = c.Close()
		}
	}()
	u := "socks5://" + ln.Addr().String()
	fn, err := httpclient.ProxyFunc(u, u, "")
	if err != nil {
		t.Fatalf("proxytest: ProxyFunc: %v", err)
	}
	return fn, func() int { return int(n.Load()) }
}

// hostAddress is this host's first non-loopback, non-link-local IPv4
// address.
func hostAddress(t testing.TB) string {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatalf("proxytest: interface addresses: %v", err)
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
			return n.IP.String()
		}
	}
	t.Fatal("proxytest: this host has no non-loopback IPv4 address to serve the target on")
	return ""
}

// counted counts the connections its Listener accepts.
type counted struct {
	net.Listener
	n *atomic.Int64
}

func (l *counted) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err == nil {
		l.n.Add(1)
	}
	return c, err
}

// chanListener hands the proxy's tunnels to an http.Server.
type chanListener struct {
	conns chan net.Conn
	done  chan struct{}
	addr  net.Addr
	once  sync.Once
}

func (l *chanListener) push(c net.Conn) {
	select {
	case l.conns <- c:
	case <-l.done:
		_ = c.Close()
	}
}

func (l *chanListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *chanListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *chanListener) Addr() net.Addr { return l.addr }
