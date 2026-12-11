package arr

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/ssrf/v2"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/proxytest"
)

const (
	cdnHost  = "cdn.example"
	publicIP = "1.1.1.1"
)

type staticResolver []netip.Addr

func (r staticResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return r, nil
}

// resolveCDN makes the public leg resolve every name to addr.
func resolveCDN(t *testing.T, addr string) {
	t.Helper()
	saved := publicOptions
	t.Cleanup(func() { publicOptions = saved })
	publicOptions = []ssrf.TransportOption{ssrf.WithResolver(staticResolver{netip.MustParseAddr(addr)})}
}

// redirectingArr is a loopback arr answering every request with a redirect
// to https://cdn.example/poster.jpg; httpclient.ProxyFunc never proxies it.
func redirectingArr(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://"+cdnHost+"/poster.jpg", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/MediaCover/1/poster.jpg"
}

// trustRig makes p's public leg accept the certificate rig's tunnels
// present, which is httptest's, for example.com.
func trustRig(p *Poster, rig *proxytest.Rig) {
	roots := rig.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	p.public.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: roots, ServerName: "example.com", MinVersion: tls.VersionTLS12}
}

// wantRefusedDirect fails t unless err is ssrf's refusal, on a direct dial,
// of the private address cdn.example resolves to.
func wantRefusedDirect(t *testing.T, err error) {
	t.Helper()
	if e, ok := errors.AsType[*ssrf.Error](err); !ok || e.Kind != ssrf.KindNonPublicIP || e.Host() != cdnHost {
		t.Errorf("err = %v, want ssrf's refusal of %s's private address on a direct dial", err, cdnHost)
	}
}

func fetchAt(t *testing.T, p *Poster, rawURL string) error {
	t.Helper()
	body, _, _, err := p.Fetch(t.Context(), rawURL, "test-key-arr")
	if body != nil {
		_ = body.Close()
	}
	return err
}

func TestPosterSendsThroughTheProxyItIsGiven(t *testing.T) {
	t.Run("HTTPS_PROXY on the arr leg", func(t *testing.T) {
		rig := proxytest.New(t, nil)
		_ = fetchAt(t, NewPoster(nil, rig.Func(t, "")), "https://"+rig.Target+"/MediaCover/1/poster.jpg")
		rig.WantProxied(t, rig.Target)
	})
	t.Run("NO_PROXY naming arr dials direct", func(t *testing.T) {
		rig := proxytest.New(t, nil)
		_ = fetchAt(t, NewPoster(nil, rig.Func(t, rig.Host())), "https://"+rig.Target+"/MediaCover/1/poster.jpg")
		rig.WantDirect(t)
	})
	t.Run("HTTPS_PROXY on the public leg tunnels to the checked address", func(t *testing.T) {
		resolveCDN(t, publicIP)
		rig := proxytest.New(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("png"))
		}))
		p := NewPoster(nil, rig.Func(t, ""))
		trustRig(p, rig)
		body, ctype, found, err := p.Fetch(t.Context(), redirectingArr(t), "test-key-arr")
		if err != nil || !found || ctype != "image/png" {
			t.Fatalf("Fetch = %v %q %v, want the CDN's png through the proxy", found, ctype, err)
		}
		_ = body.Close()
		rig.WantProxied(t, publicIP+":443")
	})
	t.Run("NO_PROXY naming the CDN dials the public leg direct", func(t *testing.T) {
		resolveCDN(t, "10.1.2.3")
		rig := proxytest.New(t, nil)
		wantRefusedDirect(t, fetchAt(t, NewPoster(nil, rig.Func(t, cdnHost)), redirectingArr(t)))
		if got := rig.Proxied(); len(got) != 0 {
			t.Errorf("proxy asked for %q, want nothing", got)
		}
	})
}

func TestPosterPublicLegRefusesAPrivateAddressThroughTheProxy(t *testing.T) {
	resolveCDN(t, "10.1.2.3")
	rig := proxytest.New(t, nil)
	err := fetchAt(t, NewPoster(nil, rig.Func(t, "")), redirectingArr(t))
	if se, ok := errors.AsType[*mediasource.SourceError](err); !ok || se.Cause != mediasource.Protocol {
		t.Errorf("Fetch = %v, want protocol", err)
	}
	if e, ok := errors.AsType[*ssrf.Error](err); !ok || e.Kind != ssrf.KindNonPublicIP {
		t.Errorf("Fetch = %v, want ssrf's refusal of the private address", err)
	}
	if got := rig.Proxied(); len(got) != 0 {
		t.Errorf("proxy asked for %q, want nothing", got)
	}
}

func TestPosterDialsDirectWithNoProxyWhateverTheEnvironment(t *testing.T) {
	if target, ok := proxytest.ChildTarget(); ok {
		_ = fetchAt(t, NewPoster(nil, nil), "https://"+target+"/MediaCover/1/poster.jpg")
		resolveCDN(t, "10.1.2.3")
		wantRefusedDirect(t, fetchAt(t, NewPoster(nil, nil), redirectingArr(t)))
		return
	}
	rig := proxytest.New(t, nil)
	rig.RunWithEnvironmentProxy(t)
	rig.WantDirect(t)
}

func TestPosterProxyFailureNamesNeitherTheProxyNorItsPassword(t *testing.T) {
	resolveCDN(t, publicIP)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusProxyAuthRequired)
	}))
	t.Cleanup(proxy.Close)
	host := strings.TrimPrefix(proxy.URL, "http://")
	proxyURL := (&url.URL{Scheme: "http", User: url.UserPassword("owner", "hunter2"), Host: host}).String()
	proxyFunc, err := httpclient.ProxyFunc(proxyURL, proxyURL, "")
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	err = fetchAt(t, NewPoster(nil, proxyFunc), redirectingArr(t))
	if se, ok := errors.AsType[*mediasource.SourceError](err); !ok || se.Cause != mediasource.Unreachable {
		t.Errorf("Fetch = %v, want unreachable", err)
	}
	if got, want := errText(err), "the proxy asked for credentials or refused them"; !strings.Contains(got, want) {
		t.Errorf("Fetch error %q, want it to say %q", got, want)
	}
	for _, part := range []string{"owner", "hunter2", host} {
		if strings.Contains(errText(err), part) || strings.Contains(logs.String(), part) {
			t.Errorf("the error %q or the log %q holds %q", errText(err), logs.String(), part)
		}
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestPosterPublicLegChecksTheAddressBeforeASOCKSProxy(t *testing.T) {
	proxytest.WantAddressCheckedBeforeSOCKS(t, func(proxy func(*http.Request) (*url.URL, error)) http.RoundTripper {
		return NewPoster(nil, proxy).public.Transport
	})
}
