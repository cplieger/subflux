package app

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/access/account"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/sqlitestore"
	sections "github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/go/ssrf/v2"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/proxytest"
	"github.com/cplieger/subflux/internal/statedb/statedbtest"
)

// clearProxyEnv sets every proxy key empty for the test, which reads as
// unset, so the ambient environment cannot decide what Run reads.
func clearProxyEnv(t *testing.T) {
	t.Helper()
	for _, k := range proxyKeys {
		t.Setenv(k, "")
	}
}

func TestBootLogsTheSetProxyKeysAndNoValue(t *testing.T) {
	clearProxyEnv(t)
	t.Setenv("https_proxy", "http://owner:PROXYSECRET@proxy.example:3128")
	t.Setenv("NO_PROXY", "nas.example")
	var logs syncBuffer
	boot(t, nil, func(c *Config) { c.LogOutput = &logs })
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

func TestBootTakesASOCKS5Proxy(t *testing.T) {
	clearProxyEnv(t)
	t.Setenv("HTTPS_PROXY", "socks5://owner:PROXYSECRET@proxy.example:1080")
	var logs syncBuffer
	boot(t, nil, func(c *Config) { c.LogOutput = &logs })
	if out := logs.String(); !strings.Contains(out, `"set":"HTTPS_PROXY"`) {
		t.Errorf("logs %q, want the outbound proxy line naming HTTPS_PROXY", out)
	}
}

func TestBootLogsNoProxyKeySet(t *testing.T) {
	clearProxyEnv(t)
	var logs syncBuffer
	boot(t, nil, func(c *Config) { c.LogOutput = &logs })
	if out := logs.String(); !strings.Contains(out, `"msg":"outbound proxy settings","set":""`) {
		t.Errorf("logs %q, want the outbound proxy line with no key set", out)
	}
}

func proxyReason(err error) string {
	if pe, ok := errors.AsType[*httpclient.ProxyError](err); ok {
		return pe.Reason.String()
	}
	if pe, ok := errors.AsType[*ssrf.ProxyError](err); ok {
		return pe.Reason.String()
	}
	return ""
}

func TestRunRefusesAProxySettingNamingTheKeyNotTheValue(t *testing.T) {
	cases := []struct {
		name, value, reason string
	}{
		{name: "no_scheme", value: "PROXYUSER:PROXYSECRET@proxy.example:46123", reason: "no_scheme"},
		{name: "unparsable", value: "http://PROXYUSER:PROXYSECRET%zz@proxy.example:46123", reason: "unparsable"},
		{name: "ftp", value: "ftp://PROXYUSER:PROXYSECRET@proxy.example:46123", reason: "unsupported_scheme"},
		{name: "no_host", value: "http://PROXYUSER:PROXYSECRET@:46123", reason: "no_host"},
		{name: "numeric_last_label", value: "http://PROXYUSER:PROXYSECRET@proxy.example.123:46123", reason: "bad_host"},
		{name: "port", value: "http://PROXYUSER:PROXYSECRET@proxy.example:99999", reason: "bad_port"},
		{name: "path", value: "http://PROXYUSER:PROXYSECRET@proxy.example:46123/PROXYPATH", reason: "has_path"},
		{name: "query", value: "http://PROXYUSER:PROXYSECRET@proxy.example:46123/?PROXYQUERY", reason: "has_query"},
		{name: "fragment", value: "http://PROXYUSER:PROXYSECRET@proxy.example:46123/#PROXYFRAGMENT", reason: "has_fragment"},
		{name: "socks5_long_login", value: "socks5://" + strings.Repeat("o", 256) + ":PROXYSECRET@proxy.example:46123", reason: "bad_userinfo"},
		{name: "http_login_colon", value: "http://PROXYUSER%3Ax:PROXYSECRET@proxy.example:46123", reason: "bad_userinfo"},
		{name: "socks5h", value: "socks5h://PROXYUSER:PROXYSECRET@proxy.example:46123", reason: "scheme_refused"},
		{name: "zoned_ipv6", value: "http://PROXYUSER:PROXYSECRET@[fe80::1%25proxy.example]:46123", reason: "invalid_url"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := dialableProxy("", c.value, ""); proxyReason(err) != c.reason {
				t.Errorf("dialableProxy refused with %q (%T), want %s", proxyReason(err), err, c.reason)
			}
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
			err = Run(ctx, Config{Paths: paths, HTTPS: ln, LogOutput: &logs})
			const refusal = "could not use the outbound proxy settings: environment variable HTTPS_PROXY: not a valid proxy setting"
			if err == nil || err.Error() != refusal {
				t.Fatalf("Run = %v, want %q", err, refusal)
			}
			if !strings.Contains(logs.String(), `"msg":"the outbound proxy settings are refused","error":"`+refusal+`"`) {
				t.Errorf("logs %q, want the refusal's ERROR holding %q", logs.String(), refusal)
			}
			for _, leak := range []string{"PROXYUSER", "PROXYSECRET", "proxy.example", ":46123", ":99999", "PROXYPATH", "PROXYQUERY", "PROXYFRAGMENT", "fe80"} {
				if strings.Contains(err.Error(), leak) || strings.Contains(logs.String(), leak) {
					t.Errorf("the refusal or the logs hold %q, a part of the value", leak)
				}
			}
			if _, statErr := os.Stat(paths.Store); !os.IsNotExist(statErr) {
				t.Errorf("the store exists after the refusal (%v); it is refused before the store opens", statErr)
			}
		})
	}
}

// pinEmptyEnvironmentProxy has net/http read the environment's proxy now,
// with every key empty: it reads it once per process, so a client that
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
	boot(t, func(s *stores) { addSource(t, s.library, "tv", "sonarr", "https://"+rig.Target) }, nil)
	if !eventually(func() bool { return slices.Contains(rig.Proxied(), rig.Target) }) || rig.Direct() != 0 {
		t.Errorf("proxy asked for %q and the target dialed %d times, want the Sonarr probe through the proxy only", rig.Proxied(), rig.Direct())
	}
}

func TestRunSendsSignInThroughTheProxySetAtStart(t *testing.T) {
	clearProxyEnv(t)
	rig := proxytest.New(t, nil)
	t.Setenv("HTTPS_PROXY", rig.URL)
	b := boot(t, func(s *stores) {
		s.reach(t, accounts.Reach{Address: "https://subflux.example", Names: []string{}, TrustedProxies: []string{}})
		if err := s.accounts.Save(t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) error {
			_, err := s.signIn.SingleSignOn.Set(ctx, tx, "me", sections.Input[accounts.SingleSignOn]{
				Tag:     tagOf(t, tx, s.signIn.SingleSignOn),
				Value:   accounts.SingleSignOn{Enabled: true, Issuer: "https://idp.example", ClientID: "subflux", ProviderName: "Login", AllowedGroups: []string{}},
				Secrets: map[string]sections.SecretChange{"client_secret": sections.Replace(masked.NewSecret("sso"))},
			})
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}, nil)
	r := httptest.NewRequest(http.MethodPost, "https://subflux.example/", http.NoBody)
	if _, err := b.Accounts.Account().OIDCStart(account.Client{}, httptest.NewRecorder(), r, "/"); err == nil {
		t.Error("a sign-in began at a login service nobody runs")
	}
	if !eventually(func() bool { return slices.Contains(rig.Proxied(), "idp.example:443") }) {
		t.Errorf("proxy asked for %q, want OIDC discovery of idp.example:443 through it", rig.Proxied())
	}
}

// The catalogues: TVDB's, one Service whatever the
// token, and TMDB's only with a token; each sends through the deps proxy.
func TestCataloguesSendThroughTheDepsProxy(t *testing.T) {
	rig := proxytest.New(t, nil)
	path := filepath.Join(t.TempDir(), "sqlite-live")
	store := statedbtest.OpenAt(t, path)
	deps := sourceDeps(slog.New(slog.DiscardHandler), path, rig.Func(t, ""))
	cats := catalogues(newTVDB(deps, store), deps, store)
	none, token := cats(masked.Secret{}), cats(masked.NewSecret("test-token"))
	if len(none) != 1 || none[0].Scheme() != media.TVDB {
		t.Fatalf("catalogues without a token %v, want TVDB's alone", none)
	}
	if len(token) != 2 || token[0] != none[0] || token[1].Scheme() != media.TMDB {
		t.Fatalf("catalogues with a token %v, want the same TVDB catalogue and TMDB's", token)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	for _, c := range token {
		_, _, _ = c.Join(ctx, mediasource.JoinQuery{
			Episodes: []mediasource.Listed{{Season: 1, Episode: 1}},
			Source:   "sonarr",
			Root:     mediasource.NativeRef{ID: "78874", Kind: media.Episode},
			Order:    mediasource.Order{ID: "dvd", Label: "DVD Order", Catalogue: "dvd"},
			ID:       78874,
		})
	}
	if got := rig.Proxied(); !slices.Contains(got, "skyhook.sonarr.tv:443") || !slices.Contains(got, "api.themoviedb.org:443") {
		t.Errorf("proxy asked for %q, want SkyHook and TMDB through it", got)
	}
}
