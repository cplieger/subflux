package provider

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/cplieger/go/ssrf/v2"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/proxytest"
)

type nopAdapter struct{}

func (nopAdapter) Search(context.Context, Query) ([]Candidate, error) { return nil, nil }
func (nopAdapter) Fetch(context.Context, Ref) ([]byte, error)         { return nil, nil }

// built is the Client Build makes, over proxy, for an entry reaching hosts.
func built(t *testing.T, proxy func(*http.Request) (*url.URL, error), hosts ...string) Client {
	t.Helper()
	var c Client
	e := Entry{
		ID: "scripted", Summary: "A provider the test scripts.", Hosts: hosts,
		New: func(cl Client, _ formschema.Values) (Adapter, error) {
			c = cl
			return nopAdapter{}, nil
		},
	}
	if _, err := Build(e, Config{ID: e.ID, Enabled: true}, new(Robots), proxy, nil); err != nil {
		t.Fatal(err)
	}
	return c
}

// trust makes c accept the certificate rig's tunnels present.
func trust(c Client, rig *proxytest.Rig) {
	c.rt.base.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: rig.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs, MinVersion: tls.VersionTLS12}
}

// getBody GETs url through c's http.Client, which sends it once.
func getBody(t *testing.T, c Client, url string) (string, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.httpClient(req.URL.Hostname()).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return string(b), err
}

// wantRefusedDirect fails t unless err is ssrf's direct-dial refusal of
// host's own address: a request through a proxy never gets that far.
func wantRefusedDirect(t *testing.T, err error, host string) {
	t.Helper()
	if e, ok := errors.AsType[*ssrf.Error](err); !ok || e.Kind != ssrf.KindNonPublicIP || e.Host() != host {
		t.Errorf("err = %v, want ssrf's refusal of %s's private address on a direct dial", err, host)
	}
}

func TestClientSendsThroughTheProxyItIsGiven(t *testing.T) {
	const name = "example.com" // the name httptest's certificate is for
	t.Run("HTTPS_PROXY", func(t *testing.T) {
		rig := proxytest.New(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("tunnelled")) }))
		c := built(t, rig.Func(t, ""), name)
		trust(c, rig)
		body, err := getBody(t, c, "https://"+name+"/")
		if err != nil || body != "tunnelled" {
			t.Errorf("body %q, err %v, want the proxied answer", body, err)
		}
		rig.WantProxied(t, name+":443")
	})
	t.Run("the origin's certificate is still verified through the tunnel", func(t *testing.T) {
		rig := proxytest.New(t, nil)
		_, err := getBody(t, built(t, rig.Func(t, ""), name), "https://"+name+"/")
		if _, ok := errors.AsType[*tls.CertificateVerificationError](err); !ok {
			t.Errorf("err = %v, want the untrusted certificate refused", err)
		}
		if line, want := errtext.Say("%w", err).String(), "the TLS handshake failed"; line != want {
			t.Errorf("line %q, want %q", line, want)
		}
		rig.WantProxied(t, name+":443")
	})
	t.Run("NO_PROXY naming the target dials direct", func(t *testing.T) {
		rig := proxytest.New(t, nil)
		_, err := getBody(t, built(t, rig.Func(t, rig.Host()), rig.Host()), "https://"+rig.Host()+"/")
		wantRefusedDirect(t, err, rig.Host())
		if got := rig.Proxied(); len(got) != 0 {
			t.Errorf("proxy asked for %q, want nothing", got)
		}
	})
}

func TestClientDialsDirectWithNoProxyWhateverTheEnvironment(t *testing.T) {
	if target, ok := proxytest.ChildTarget(); ok {
		host, _, _ := net.SplitHostPort(target)
		_, err := getBody(t, built(t, nil, host), "https://"+host+"/")
		wantRefusedDirect(t, err, host)
		return
	}
	rig := proxytest.New(t, nil)
	rig.RunWithEnvironmentProxy(t)
	if got := rig.Proxied(); len(got) != 0 {
		t.Errorf("proxy asked for %q, want nothing", got)
	}
}

func TestProxyFailureNamesNeitherTheProxyNorItsPassword(t *testing.T) {
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := l.Addr().String()
	_ = l.Close()
	proxyURL := &url.URL{Scheme: "http", User: url.UserPassword("owner", "hunter2"), Host: closed}
	c := built(t, func(*http.Request) (*url.URL, error) { return proxyURL, nil }, "api.example.com")
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://api.example.com/", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Do(req)
	if err == nil {
		_ = resp.Body.Close()
	}
	f, ok := errors.AsType[*Failure](err)
	if !ok {
		t.Fatalf("err = %v, want a *Failure", err)
	}
	if got := f.Msg.String(); got != "the proxy did not take the connection" {
		t.Errorf("failure %q, want the proxy's fault in fixed words", got)
	}
	for _, part := range []string{"owner", "hunter2", closed, "127.0.0.1"} {
		if strings.Contains(f.Error(), part) {
			t.Errorf("failure %q holds %q", f.Error(), part)
		}
	}
}

func TestTransportChecksAnUnlistedHostBeforeASOCKSProxy(t *testing.T) {
	proxytest.WantAddressCheckedBeforeSOCKS(t, func(proxy func(*http.Request) (*url.URL, error)) http.RoundTripper {
		return built(t, proxy, "example.com").rt.base
	})
}
