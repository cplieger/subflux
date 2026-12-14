package settings

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/go/slogx/capture"
	"github.com/cplieger/subflux/internal/formschema"
)

func TestFailedServerSectionFailsClosed(t *testing.T) {
	type want struct {
		paths  []string
		admit  []string
		refuse []string
		level  slog.Level
	}
	cases := []struct {
		name, text string
		want       want
	}{
		{
			"a bad log_format keeps the host list", "server: {allowed_hosts: [nas.lan], log_format: yaml}\n",
			want{paths: []string{"server.log_format"}, admit: []string{"nas.lan"}},
		},
		{
			"b only an invalid entry", "server: {allowed_hosts: [http://nas.lan]}\n",
			want{paths: []string{"server.allowed_hosts[0]"}, refuse: []string{"nas.lan"}},
		},
		{
			"b a valid entry beside an invalid one", "server: {allowed_hosts: [nas.lan, http://x]}\n",
			want{paths: []string{"server.allowed_hosts[1]"}, admit: []string{"nas.lan"}, refuse: []string{"x"}},
		},
		{
			"c not a list", "server: {allowed_hosts: nas.lan}\n",
			want{paths: []string{"server.allowed_hosts"}, refuse: []string{"nas.lan"}},
		},
		{
			"c a mapping", "server: {allowed_hosts: {nas.lan: 1}}\n",
			want{paths: []string{"server.allowed_hosts"}, refuse: []string{"nas.lan"}},
		},
		{
			"e a valid level beside a bad format", "server: {log_level: debug, log_format: yaml}\n",
			want{paths: []string{"server.log_format"}, level: slog.LevelDebug},
		},
		{
			"e a bad level keeps the default", "server: {log_level: loud}\n",
			want{paths: []string{"server.log_level"}},
		},
		{
			"f empty string alone", "server: {allowed_hosts: [\"\"]}\n",
			want{paths: []string{"server.allowed_hosts[0]"}, refuse: []string{"nas.lan"}},
		},
		{
			"f blank beside a bad format", "server: {allowed_hosts: [\" \"], log_format: yaml}\n",
			want{paths: []string{"server.allowed_hosts[0]", "server.log_format"}, refuse: []string{"nas.lan"}},
		},
		{
			"f null element", "server: {allowed_hosts: [~]}\n",
			want{paths: []string{"server.allowed_hosts[0]"}},
		},
		{
			"f mapping element", "server: {allowed_hosts: [{}]}\n",
			want{paths: []string{"server.allowed_hosts[0]"}},
		},
		{
			"f blank element beside a valid one", "server: {allowed_hosts: [nas.lan, \"\"]}\n",
			want{paths: []string{"server.allowed_hosts[1]"}, admit: []string{"nas.lan"}},
		},
		{
			"f null proxy", "server: {trusted_proxies: [192.0.2.1, ~]}\n",
			want{paths: []string{"server.trusted_proxies[1]"}},
		},
		{
			"f mapping proxy", "server: {trusted_proxies: [{}]}\n",
			want{paths: []string{"server.trusted_proxies[0]"}},
		},
		{
			"server held twice", "server: {allowed_hosts: [nas.lan]}\nserver: {log_level: debug}\n",
			want{paths: []string{"server"}, refuse: []string{"nas.lan"}},
		},
		{
			"server not a mapping", "server: [nas.lan]\n",
			want{paths: []string{"server"}, refuse: []string{"nas.lan"}},
		},
		{
			"server an alias", "t: &s {allowed_hosts: [nas.lan]}\nserver: *s\n",
			want{paths: []string{"t", "server", "t"}, refuse: []string{"nas.lan"}},
		},
		{
			"allowed_hosts held twice", "server: {allowed_hosts: [nas.lan], allowed_hosts: [x]}\n",
			want{paths: []string{"server.allowed_hosts"}, refuse: []string{"nas.lan", "x"}},
		},
		{
			"unresolved host reference", "server: {allowed_hosts: [nas.lan, '${SUBFLUX_UNSET}']}\n",
			want{paths: []string{"server.allowed_hosts[1]"}, admit: []string{"nas.lan"}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := loadText(t, c.text+validLanguages)
			if got := failurePaths(t, s); !slices.Equal(got, c.want.paths) {
				t.Errorf("paths %v, want %v", got, c.want.paths)
			}
			srv, ok := s.Server()
			if ok {
				t.Error("Server() answered true for a failed section")
			}
			if !baseHosts(srv) {
				t.Error("the fail-closed value does not admit IP literals and localhost alone beside its valid entries")
			}
			for _, h := range c.want.admit {
				if !admits(srv, h) || !opsAdmits(srv, h) {
					t.Errorf("Host %s refused", h)
				}
			}
			for _, h := range c.want.refuse {
				if admits(srv, h) || opsAdmits(srv, h) {
					t.Errorf("Host %s admitted", h)
				}
			}
			if opsAdmits(srv, "192.0.2.5:8375") || opsAdmits(srv, "localhost") {
				t.Error("the fail-closed ops policy admits an IP literal or localhost from a remote peer")
			}
			if srv.LogLevel() != c.want.level || srv.LogFormat() != "json" {
				t.Errorf("log %v %s, want %v json", srv.LogLevel(), srv.LogFormat(), c.want.level)
			}
			if len(srv.TrustedProxies()) != 0 {
				t.Errorf("trusted proxies %v, want none", srv.TrustedProxies())
			}
		})
	}
	t.Run("e a valid text format is kept", func(t *testing.T) {
		srv, _ := loadText(t, "server: {log_format: text, log_level: loud}\n"+validLanguages).Server()
		if srv.LogFormat() != "text" {
			t.Errorf("format %s, want text", srv.LogFormat())
		}
	})
	t.Run("a failed section admits the auth section's hosts", func(t *testing.T) {
		srv, _ := loadText(t, "server: {allowed_hosts: [http://x]}\nauth: {passkey_origins: ['https://nas.example']}\n"+validLanguages).Server()
		if !admits(srv, "nas.example") || !baseHosts(srv) {
			t.Error("a failed server section dropped the passkey origin's host")
		}
	})
}

func TestRootFailureAdmitsOnlyIPLiteralsAndLocalhost(t *testing.T) {
	dir := t.TempDir()
	big := filepath.Join(dir, "big.yaml")
	if err := os.WriteFile(big, []byte("server: {allowed_hosts: [nas.lan]}\n#"+strings.Repeat("x", maxFileBytes)), 0o600); err != nil {
		t.Fatal(err)
	}
	roots := map[string]func(t *testing.T) Snapshot{
		"second document":  func(t *testing.T) Snapshot { return loadText(t, "server: {allowed_hosts: [nas.lan]}\n---\nx: 1\n") },
		"over 1 MiB":       func(*testing.T) Snapshot { return Load(big, Registries{}) },
		"non-mapping root": func(t *testing.T) Snapshot { return loadText(t, "[server]\n") },
		"directory":        func(*testing.T) Snapshot { return Load(dir, Registries{}) },
	}
	for name, load := range roots {
		t.Run(name, func(t *testing.T) {
			srv, ok := load(t).Server()
			if ok || !baseHosts(srv) || admits(srv, "nas.lan") {
				t.Errorf("Server() = %v; want false, admitting only IP literals and localhost", ok)
			}
			if opsAdmits(srv, "nas.lan") || opsAdmits(srv, "192.0.2.5:8375") || opsAdmits(srv, "localhost") {
				t.Error("the ops policy of a root failure admits a remote request")
			}
			if len(srv.TrustedProxies()) != 0 || srv.LogLevel() != slog.LevelInfo || srv.LogFormat() != "json" {
				t.Errorf("server %+v, want defaults and no proxy", srv)
			}
		})
	}
	t.Run("a shape refusal elsewhere keeps the server section", func(t *testing.T) {
		s := loadText(t, "server: {allowed_hosts: [nas.lan]}\nx: &a 1\n"+validLanguages)
		srv, ok := s.Server()
		if s.Mode() != Failed || !ok || !admits(srv, "nas.lan") || admits(srv, "evil.example") {
			t.Errorf("mode %v, Server() %v", s.Mode(), ok)
		}
	})
}

func TestHostRefusalLogsThroughTheLoggerInstalledAfterTheParse(t *testing.T) {
	snaps := map[string]Snapshot{
		"listed":         loadText(t, "server: {allowed_hosts: [nas.lan]}\n"+validLanguages),
		"failed section": loadText(t, "server: {allowed_hosts: [nas.lan, http://x]}\n"+validLanguages),
		"root failure":   loadText(t, "[server]\n"),
	}
	for name, snap := range snaps {
		t.Run(name, func(t *testing.T) {
			rec := capture.Default(t)
			srv, _ := snap.Server()
			w := httptest.NewRecorder()
			srv.Hosts().Middleware()(http.NotFoundHandler()).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://evil.example/", nil))
			if w.Code != http.StatusForbidden {
				t.Fatalf("= %d, want 403", w.Code)
			}
			if n := rec.CountLevel(slog.LevelWarn, "httpserver: host not allowed"); n != 1 {
				t.Errorf("%d WARN refusal lines, want 1", n)
			}
			if host, _ := rec.AttrValue("httpserver: host not allowed", "host"); host != "evil.example" {
				t.Errorf("refusal host %q, want evil.example", host)
			}
		})
	}
}

func TestServerSection(t *testing.T) {
	t.Run("proxies stored as written, a range included", func(t *testing.T) {
		s := loadText(t, "server: {trusted_proxies: [192.0.2.7, '2001:db8::7', 198.51.100.0/24, bogus]}\n"+validLanguages)
		a, ok := s.Active()
		want := []string{"192.0.2.7", "2001:db8::7", "198.51.100.0/24", "bogus"}
		if !ok || !slices.Equal(a.Server.TrustedProxies(), want) {
			t.Errorf("Active %v, proxies %q, want %q", ok, a.Server.TrustedProxies(), want)
		}
	})
	t.Run("a blank proxy entry is skipped, as httpserver skips it", func(t *testing.T) {
		a, ok := loadText(t, "server: {trusted_proxies: [' ', 192.0.2.7]}\n"+validLanguages).Active()
		if !ok || !slices.Equal(a.Server.TrustedProxies(), []string{" ", "192.0.2.7"}) {
			t.Fatalf("Active %v, proxies %q; want the section in force as written", ok, a.Server.TrustedProxies())
		}
		if errs := proxyRefusals(t.Context(), a.Server.TrustedProxies()); slices.ContainsFunc(errs, func(e formschema.FieldError) bool {
			return e.Path == "server.trusted_proxies[0]"
		}) {
			t.Errorf("a Save refuses the blank entry: %v", errs)
		}
	})
	t.Run("pasted URL", func(t *testing.T) {
		errs, _ := loadText(t, "server: {allowed_hosts: [http://nas.lan]}\n"+validLanguages).Failure()
		if len(errs) != 1 || errs[0].Path != "server.allowed_hosts[0]" || !strings.Contains(errs[0].Message, "host name") {
			t.Errorf("Failure() = %v", errs)
		}
	})
	t.Run("allowed hosts canonical once each in file order", func(t *testing.T) {
		a, _ := loadText(t, "server: {allowed_hosts: [Nas.LAN, 198.51.100.5, 'nas.lan:8374']}\n"+validLanguages).Active()
		if got := a.Server.AllowedHosts(); !slices.Equal(got, []string{"nas.lan", "198.51.100.5"}) {
			t.Errorf("AllowedHosts() = %v", got)
		}
	})
	t.Run("accepted entries of a failed list", func(t *testing.T) {
		srv, _ := loadText(t, "server: {allowed_hosts: [nas.lan, http://x]}\n"+validLanguages).Server()
		if got := srv.AllowedHosts(); !slices.Equal(got, []string{"nas.lan"}) {
			t.Errorf("AllowedHosts() = %v, want [nas.lan]", got)
		}
	})
	for name, text := range map[string]string{"absent": "server: {}\n", "null": "server: {allowed_hosts: ~}\n", "empty": "server: {allowed_hosts: []}\n", "no section": ""} {
		t.Run(name+" list admits IP literals and localhost", func(t *testing.T) {
			a, ok := loadText(t, text+validLanguages).Active()
			if !ok || a.Server.AllowedHosts() != nil || !baseHosts(a.Server) {
				t.Errorf("Active %v, AllowedHosts %v", ok, a.Server.AllowedHosts())
			}
			if opsAdmits(a.Server, "192.0.2.5:8375") || opsAdmits(a.Server, "localhost") {
				t.Error("the ops policy of an empty list admits a remote peer")
			}
		})
	}
	const auth = "auth: {passkey_origins: ['https://nas.example'], oidc_enabled: true, oidc_issuer: 'https://idp.example', " +
		"oidc_client_id: subflux, oidc_client_secret: s3, oidc_provider_name: Login, oidc_redirect_url: 'https://sso.example/api/auth/oidc/callback'}\n"
	for name, server := range map[string]string{"an empty list": "", "a listed alias": "server: {allowed_hosts: [subflux]}\n"} {
		t.Run(name+" admits the hosts the auth section names", func(t *testing.T) {
			s := loadText(t, server+auth+validLanguages)
			a, ok := s.Active()
			if errs, _ := s.Failure(); !ok || !admits(a.Server, "nas.example") || !admits(a.Server, "sso.example:443") || !baseHosts(a.Server) {
				t.Errorf("Active %v %v; want nas.example and sso.example admitted beside IP literals and localhost", ok, errs)
			}
			if opsAdmits(a.Server, "nas.example") {
				t.Error("the ops policy admits a passkey host it does not list")
			}
		})
	}
	t.Run("a listed host is an alias beside IP literals and localhost", func(t *testing.T) {
		a, _ := loadText(t, "server: {allowed_hosts: [subflux]}\n"+validLanguages).Active()
		if !admits(a.Server, "subflux:8374") || !baseHosts(a.Server) {
			t.Error("the product policy of a listed section is not the list beside IP literals and localhost")
		}
		if !opsAdmits(a.Server, "subflux:8375") || opsAdmits(a.Server, "evil.example") || opsAdmits(a.Server, "192.0.2.5:8375") || opsAdmits(a.Server, "localhost") {
			t.Error("the ops policy of a listed section is not the list")
		}
	})
	t.Run("defaults and levels", func(t *testing.T) {
		a, _ := loadText(t, "server: {}\n"+validLanguages).Active()
		if a.Server.LogLevel() != slog.LevelInfo || a.Server.LogFormat() != "json" {
			t.Errorf("defaults %v %s", a.Server.LogLevel(), a.Server.LogFormat())
		}
		for text, want := range map[string]slog.Level{"debug": slog.LevelDebug, "info": slog.LevelInfo, "warn": slog.LevelWarn, "error": slog.LevelError} {
			a, _ := loadText(t, "server: {log_level: "+text+", log_format: text}\n").Active()
			if a.Server.LogLevel() != want || a.Server.LogFormat() != "text" {
				t.Errorf("%s: %v %s", text, a.Server.LogLevel(), a.Server.LogFormat())
			}
		}
	})
	t.Run("the zero Snapshot fails closed", func(t *testing.T) {
		var snap Snapshot
		srv, ok := snap.Server()
		if _, active := snap.Active(); ok || active || snap.Mode() != 0 || !baseHosts(srv) || admits(srv, "nas.lan") {
			t.Error("the zero Snapshot is not fail-closed")
		}
		if errs, failed := snap.Failure(); failed || errs != nil {
			t.Errorf("Failure() = %v, %v", errs, failed)
		}
	})
	t.Run("the zero Server allows every host", func(t *testing.T) {
		var srv Server
		if srv.Hosts().Active() || srv.LogLevel() != slog.LevelInfo || srv.LogFormat() != "json" || srv.TrustedProxies() != nil {
			t.Error("the zero Server is not the documented default")
		}
	})
}

func TestHostsAdmitLoopbackFromAnyPeer(t *testing.T) {
	served := func(srv Server, peer, host string) bool {
		h := srv.Hosts().Middleware()(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
		r := httptest.NewRequest(http.MethodGet, "http://"+host+"/", nil)
		r.RemoteAddr = peer
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code == http.StatusNoContent
	}
	for _, tc := range []struct{ name, text string }{
		{"a parsed list", "server: {allowed_hosts: [nas.lan]}\n" + validLanguages},
		{"only an invalid entry", "server: {allowed_hosts: [http://nas.lan]}\n" + validLanguages},
		{"not a list", "server: {allowed_hosts: nas.lan}\n" + validLanguages},
		{"a blank element", "server: {allowed_hosts: [\"\"]}\n" + validLanguages},
		{"a second document", "server: {allowed_hosts: [nas.lan]}\n---\nx: 1\n"},
		{"a non-mapping root", "[server]\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := loadText(t, tc.text).Server()
			for _, peer := range []string{"127.0.0.1:50000", "[::1]:50000", "192.0.2.7:50000"} {
				for _, host := range []string{"127.0.0.1:8374", "[::1]:8374", "localhost"} {
					if !served(srv, peer, host) {
						t.Errorf("peer %s naming %s refused", peer, host)
					}
				}
				if served(srv, peer, "evil.example") {
					t.Errorf("peer %s naming evil.example served", peer)
				}
			}
		})
	}
}

// opsAdmits reports whether s's ops policy admits a request naming host from
// a LAN peer.
func opsAdmits(s Server, host string) bool {
	return s.OpsHosts().Allows(httptest.NewRequest(http.MethodGet, "http://"+host+"/", nil))
}

func TestServerEqual(t *testing.T) {
	server := func(text string) Server {
		t.Helper()
		s, ok := loadText(t, validLanguages+"server:\n"+text).Server()
		if !ok {
			t.Fatalf("server section %q did not parse", text)
		}
		return s
	}
	base := "  trusted_proxies: [192.0.2.7]\n  allowed_hosts: [nas.lan]\n  log_level: info\n  log_format: json\n"
	if !server(base).Equal(server(base)) {
		t.Error("two loads of one section differ")
	}
	for name, text := range map[string]string{
		"trusted_proxies": "  trusted_proxies: [192.0.2.8]\n  allowed_hosts: [nas.lan]\n  log_level: info\n  log_format: json\n",
		"allowed_hosts":   "  trusted_proxies: [192.0.2.7]\n  allowed_hosts: [nas.home]\n  log_level: info\n  log_format: json\n",
		"log_level":       "  trusted_proxies: [192.0.2.7]\n  allowed_hosts: [nas.lan]\n  log_level: warn\n  log_format: json\n",
		"log_format":      "  trusted_proxies: [192.0.2.7]\n  allowed_hosts: [nas.lan]\n  log_level: info\n  log_format: text\n",
	} {
		if server(base).Equal(server(text)) {
			t.Errorf("a changed %s reads as equal", name)
		}
	}
}

func TestServerAuthorities(t *testing.T) {
	aliases := func(s Server) []string {
		t.Helper()
		a, refused := s.Authorities()
		if a == nil || len(refused.Aliases) != 0 || len(refused.PublicURLs) != 0 {
			t.Fatalf("Authorities() = %v, %+v; want a list with no refusal", a, refused)
		}
		return s.AuthorityAliases()
	}
	t.Run("one alias for each allowed host", func(t *testing.T) {
		a, _ := loadText(t, "server: {allowed_hosts: [nas.lan, 192.0.2.10, 'nas.lan:8374', '::1']}\n"+validLanguages).Active()
		if got, want := aliases(a.Server), []string{"https://nas.lan", "https://192.0.2.10", "https://[::1]"}; !slices.Equal(got, want) {
			t.Errorf("AuthorityAliases() = %q, want %q", got, want)
		}
	})
	t.Run("the auth section's hosts follow", func(t *testing.T) {
		const auth = "auth: {passkey_origins: ['https://nas.example'], oidc_enabled: true, oidc_issuer: 'https://idp.example', " +
			"oidc_client_id: subflux, oidc_client_secret: s3, oidc_provider_name: Login, oidc_redirect_url: 'https://sso.example/api/auth/oidc/callback'}\n"
		a, ok := loadText(t, "server: {allowed_hosts: [nas.lan]}\n"+auth+validLanguages).Active()
		if got, want := aliases(a.Server), []string{"https://nas.lan", "https://nas.example", "https://sso.example"}; !ok || !slices.Equal(got, want) {
			t.Errorf("Active %v, AuthorityAliases() = %q, want %q", ok, got, want)
		}
	})
	snaps := map[string]func(t *testing.T) Server{
		"an empty list": func(t *testing.T) Server {
			a, _ := loadText(t, "server: {}\n"+validLanguages).Active()
			return a.Server
		},
		"a root failure":  func(t *testing.T) Server { s, _ := loadText(t, "[server]\n").Server(); return s },
		"the zero Server": func(*testing.T) Server { return Server{} },
	}
	for name, server := range snaps {
		t.Run(name+" has no alias", func(t *testing.T) {
			if got := aliases(server(t)); len(got) != 0 {
				t.Errorf("AuthorityAliases() = %q, want none", got)
			}
		})
	}
	t.Run("a failed section keeps its accepted hosts' aliases", func(t *testing.T) {
		srv, _ := loadText(t, "server: {allowed_hosts: [nas.lan, http://x]}\n"+validLanguages).Server()
		if got := aliases(srv); !slices.Equal(got, []string{"https://nas.lan"}) {
			t.Errorf("AuthorityAliases() = %q, want [https://nas.lan]", got)
		}
	})
}

// TestAllowedHostAliasRefused pins that an entry CanonicalHost accepts and
// the authority list refuses is a field error at its index.
func TestAllowedHostAliasRefused(t *testing.T) {
	for _, entry := range []string{"nas_lan", "nas.123", "nas-.lan"} {
		t.Run(entry, func(t *testing.T) {
			errs, _ := loadText(t, "server: {allowed_hosts: [nas.lan, '"+entry+"']}\n"+validLanguages).Failure()
			if len(errs) != 1 || errs[0].Path != "server.allowed_hosts[1]" || !strings.Contains(errs[0].Message, "host name") {
				t.Errorf("Failure() = %v, want one error at server.allowed_hosts[1]", errs)
			}
		})
	}
}
