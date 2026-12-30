package app

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/proxytest"
)

// signInCallAt sends the breached-password and OIDC client's GET to
// https://target, whatever it answers.
func signInCallAt(t *testing.T, target string, proxy proxyFunc) {
	t.Helper()
	resp, err := authClient(proxy).Get("https://" + target + "/.well-known/openid-configuration")
	if err == nil {
		_ = resp.Body.Close()
	}
}

func TestAuthClientSendsThroughTheProxyItIsGiven(t *testing.T) {
	t.Run("HTTPS_PROXY", func(t *testing.T) {
		rig := proxytest.New(t, nil)
		signInCallAt(t, rig.Target, rig.Func(t, ""))
		rig.WantProxied(t, rig.Target)
	})
	t.Run("NO_PROXY naming the target dials direct", func(t *testing.T) {
		rig := proxytest.New(t, nil)
		signInCallAt(t, rig.Target, rig.Func(t, rig.Host()))
		rig.WantDirect(t)
	})
}

func TestAuthClientDialsDirectWithNoProxyWhateverTheEnvironment(t *testing.T) {
	if target, ok := proxytest.ChildTarget(); ok {
		signInCallAt(t, target, nil)
		return
	}
	rig := proxytest.New(t, nil)
	rig.RunWithEnvironmentProxy(t)
	rig.WantDirect(t)
}

// lineThrough is errtext's line for an auth call through the proxy at addr,
// whose URL carries a user and password, failing t on any part of the
// proxy's URL or the request's in it.
func lineThrough(t *testing.T, addr string) string {
	t.Helper()
	proxy, err := httpclient.ProxyFunc("", "http://owner:hunter2@"+addr, "")
	if err != nil {
		t.Fatal(err)
	}
	resp, err := authClient(proxy).Get("https://10.1.2.3/.well-known/openid-configuration?state=MARKER")
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("the call through a failing proxy succeeded")
	}
	line := errtext.Line(err)
	for _, leak := range []string{"owner", "hunter2", addr, "10.1.2.3", "openid", "MARKER"} {
		if strings.Contains(line, leak) {
			t.Errorf("line %q holds %q", line, leak)
		}
	}
	return line
}

func TestAuthClientProxyFailureNamesNeitherTheProxyNorItsPassword(t *testing.T) {
	t.Run("a proxy taking no connection", func(t *testing.T) {
		ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		closed := ln.Addr().String()
		_ = ln.Close()
		if line, want := lineThrough(t, closed), "The proxy could not be reached"; line != want {
			t.Errorf("line %q, want %q", line, want)
		}
	})
	t.Run("a proxy refusing the tunnel", func(t *testing.T) {
		refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusProxyAuthRequired)
		}))
		t.Cleanup(refusing.Close)
		if line, want := lineThrough(t, refusing.Listener.Addr().String()), "The proxy wants a login, or did not accept the one it got"; line != want {
			t.Errorf("line %q, want %q", line, want)
		}
	})
}
