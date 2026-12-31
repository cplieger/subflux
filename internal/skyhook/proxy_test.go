package skyhook

import (
	"bytes"
	"crypto/tls"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"

	"github.com/cplieger/go/ssrf/v2"
	"github.com/cplieger/subflux/internal/proxytest"
)

const skyhookHost = "skyhook.sonarr.tv"

// resolvePrivate makes New's transports resolve every name to a private
// address, so a direct dial is ssrf's refusal and never the network.
func resolvePrivate(t *testing.T) {
	t.Helper()
	saved := transportOptions
	t.Cleanup(func() { transportOptions = saved })
	transportOptions = []ssrf.TransportOption{ssrf.WithResolver(staticResolver{netip.MustParseAddr("10.1.2.3")})}
}

// trustRig makes c accept the certificate rig's tunnels present, which is
// httptest's, for example.com.
func trustRig(c *Client, rig *proxytest.Rig) {
	roots := rig.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	c.http.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: roots, ServerName: "example.com", MinVersion: tls.VersionTLS12}
}

// wantRefusedDirect fails t unless err is ssrf's refusal of SkyHook's
// private address on a direct dial: a request through a proxy names
// SkyHook to the proxy unresolved.
func wantRefusedDirect(t *testing.T, err error) {
	t.Helper()
	if e, ok := errors.AsType[*ssrf.Error](err); !ok || e.Kind != ssrf.KindNonPublicIP || e.Host() != skyhookHost {
		t.Errorf("err = %v, want ssrf's refusal of %s's private address on a direct dial", err, skyhookHost)
	}
}

func TestShowSendsThroughTheProxyItIsGiven(t *testing.T) {
	t.Run("HTTPS_PROXY", func(t *testing.T) {
		resolvePrivate(t)
		body := recorded(t, "78874-eng-official.json")
		rig := proxytest.New(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host != skyhookHost || r.URL.Path != "/v2/tvdb/shows/eng/78874/official" {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(body)
		}))
		c := New(nil, rig.Func(t, ""), slog.New(slog.DiscardHandler))
		trustRig(c, rig)
		if _, found, err := c.Show(t.Context(), 78874, "eng", "official"); !found || err != nil {
			t.Errorf("Show = %v, %v; want the series through the proxy", found, err)
		}
		rig.WantProxied(t, skyhookHost+":443")
	})
	t.Run("NO_PROXY naming SkyHook dials direct", func(t *testing.T) {
		resolvePrivate(t)
		rig := proxytest.New(t, nil)
		_, _, err := New(nil, rig.Func(t, skyhookHost), slog.New(slog.DiscardHandler)).Show(t.Context(), 78874, "eng", "official")
		wantRefusedDirect(t, err)
		if got := rig.Proxied(); len(got) != 0 {
			t.Errorf("proxy asked for %q, want nothing", got)
		}
	})
}

func TestShowDialsDirectWithNoProxyWhateverTheEnvironment(t *testing.T) {
	if _, ok := proxytest.ChildTarget(); ok {
		resolvePrivate(t)
		_, _, err := New(nil, nil, slog.New(slog.DiscardHandler)).Show(t.Context(), 78874, "eng", "official")
		wantRefusedDirect(t, err)
		return
	}
	rig := proxytest.New(t, nil)
	rig.RunWithEnvironmentProxy(t)
	if got := rig.Proxied(); len(got) != 0 {
		t.Errorf("proxy asked for %q, want nothing", got)
	}
}

func TestShowProxyFailureNamesNeitherTheProxyNorItsPassword(t *testing.T) {
	resolvePrivate(t)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusProxyAuthRequired)
	}))
	t.Cleanup(proxy.Close)
	host := strings.TrimPrefix(proxy.URL, "http://")
	proxyURL := &url.URL{Scheme: "http", User: url.UserPassword("owner", "hunter2"), Host: host}
	var logs bytes.Buffer
	c := New(nil, func(*http.Request) (*url.URL, error) { return proxyURL, nil },
		slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	_, _, err := c.Show(t.Context(), 78874, "eng", "official")
	if got, want := errorText(err), "SkyHook could not read series 78874: The proxy wants a login, or did not accept the one it got"; got != want {
		t.Errorf("Show error %q, want %q", got, want)
	}
	for _, part := range []string{"owner", "hunter2", host} {
		if strings.Contains(errorText(err), part) || strings.Contains(logs.String(), part) {
			t.Errorf("the error %q or the log %q holds %q", errorText(err), logs.String(), part)
		}
	}
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestTransportChecksAnUnlistedHostBeforeASOCKSProxy(t *testing.T) {
	proxytest.WantAddressCheckedBeforeSOCKS(t, func(proxy func(*http.Request) (*url.URL, error)) http.RoundTripper {
		return New(nil, proxy, slog.New(slog.DiscardHandler)).http.Transport
	})
}
