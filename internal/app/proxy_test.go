package app

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/subflux/internal/proxytest"
)

// clearProxyEnv unsets every proxy key for the test, so the ambient
// environment cannot decide what Run reads.
func clearProxyEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"http_proxy", "HTTP_PROXY", "https_proxy", "HTTPS_PROXY", "no_proxy", "NO_PROXY"} {
		t.Setenv(k, "")
	}
}

func TestBootLogsTheSetProxyKeysAndNoValue(t *testing.T) {
	clearProxyEnv(t)
	t.Setenv("https_proxy", "http://owner:PROXYSECRET@proxy.example:3128")
	t.Setenv("NO_PROXY", "nas.example")
	var logs syncBuffer
	boot(t, "", func(c *Config) { c.LogOutput = &logs })
	out := logs.String()
	if !strings.Contains(out, `"set":"https_proxy, NO_PROXY"`) {
		t.Errorf("logs %q, want the outbound proxy line naming https_proxy and NO_PROXY", out)
	}
	for _, leak := range []string{"PROXYSECRET", "proxy.example", "nas.example"} {
		if strings.Contains(out, leak) {
			t.Errorf("logs hold %q, a proxy setting's value", leak)
		}
	}
}

func TestBootLogsNoProxyKeySet(t *testing.T) {
	clearProxyEnv(t)
	var logs syncBuffer
	boot(t, "", func(c *Config) { c.LogOutput = &logs })
	if out := logs.String(); !strings.Contains(out, `"msg":"outbound proxy settings","set":""`) {
		t.Errorf("logs %q, want the outbound proxy line with no key set", out)
	}
}

func TestRunRefusesAProxySettingNamingTheKeyNotTheValue(t *testing.T) {
	cases := []struct {
		name, value, reason string
	}{
		{name: "no_scheme", value: "owner:PROXYSECRET@proxy.example:3128", reason: "no_scheme"},
		{name: "path", value: "http://owner:PROXYSECRET@proxy.example:3128/PROXYPATH", reason: "has_path"},
		{name: "socks5h", value: "socks5h://owner:PROXYSECRET@proxy.example:1080", reason: "bad_scheme"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			clearProxyEnv(t)
			t.Setenv("HTTPS_PROXY", c.value)
			prev := slog.Default()
			t.Cleanup(func() { slog.SetDefault(prev) })
			ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			var logs syncBuffer
			paths := testPaths(t, t.TempDir())
			ctx, cancel := context.WithTimeout(t.Context(), waitBudget)
			defer cancel()
			err = Run(ctx, Config{Paths: paths, Listener: ln, LogOutput: &logs})
			if err == nil || !strings.Contains(err.Error(), "HTTPS_PROXY") || !strings.Contains(err.Error(), c.reason) {
				t.Fatalf("Run = %v, want a refusal naming HTTPS_PROXY and %s", err, c.reason)
			}
			if !strings.Contains(logs.String(), "HTTPS_PROXY") {
				t.Errorf("logs %q, want the refusal logged naming HTTPS_PROXY", logs.String())
			}
			for _, leak := range []string{"PROXYSECRET", "proxy.example", "PROXYPATH"} {
				if strings.Contains(err.Error(), leak) || strings.Contains(logs.String(), leak) {
					t.Errorf("the refusal or the logs hold %q, a part of the value", leak)
				}
			}
			if _, statErr := os.Stat(paths.Store); !os.IsNotExist(statErr) {
				t.Errorf("the store exists after the refusal (%v); it is refused before any boot work", statErr)
			}
		})
	}
}

// pinEmptyEnvironmentProxy has net/http read the environment's proxy now,
// with every key unset: it reads it once per process, so a client that
// follows the environment then dials direct whatever a test sets later.
func pinEmptyEnvironmentProxy(t *testing.T) {
	t.Helper()
	clearProxyEnv(t)
	if _, err := http.ProxyFromEnvironment(httptest.NewRequest(http.MethodGet, "https://203.0.113.1/", http.NoBody)); err != nil {
		t.Fatal(err)
	}
}

func TestRunSendsSourceRequestsThroughTheConfiguredProxy(t *testing.T) {
	pinEmptyEnvironmentProxy(t)
	rig := proxytest.New(t, nil)
	t.Setenv("HTTPS_PROXY", rig.URL)
	boot(t, validLanguages+"sources:\n  - {id: tv, type: sonarr, url: 'https://"+rig.Target+"', api_key: tv-key}\n", nil)
	if !eventually(func() bool { return slices.Contains(rig.Proxied(), rig.Target) }) || rig.Direct() != 0 {
		t.Errorf("proxy asked for %q and the target dialed %d times, want the Sonarr probe through the proxy only", rig.Proxied(), rig.Direct())
	}
}
