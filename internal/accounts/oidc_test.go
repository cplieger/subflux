package accounts

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/access/accesstest"
	"github.com/cplieger/access/account"
)

const siteCallback = siteOrigin + callbackPath

// fakeClock is the OIDC getter's clock, moved only by the test.
type fakeClock struct {
	at time.Time
	mu sync.Mutex
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

// oidcSite is a site signing in through a fresh IdP whose discovery the
// returned discovery counts and can fail.
func oidcSite(t *testing.T, o accesstest.IdPOptions) (*site, *env, *accesstest.IdP, *discovery) {
	t.Helper()
	if o.URL == "" {
		o.URL = "https://idp.example.com"
	}
	o.Groups = []string{"media"}
	idp := accesstest.NewIdP(t, o)
	disc := &discovery{next: idp.Client().Transport}
	e := newEnv()
	e.auth = oidcSection(t, idp, siteCallback, nil)
	st := newSite(t, e, accesstest.NewMemStore(), func(d *Deps) {
		d.OIDC = &http.Client{Transport: disc, Timeout: 5 * time.Second}
	})
	createUser(t, st.s, "admin", access.RoleAdmin, testPassword)
	return st, e, idp, disc
}

// startSignIn serves the OIDC sign-in start from b.
func (b *browser) startSignIn(t *testing.T, st *site) (code int, location string) {
	t.Helper()
	w := b.send(st, http.MethodGet, st.path(t, "authOIDCStartSignIn"), "")
	return w.Code, w.Header().Get("Location")
}

// signInOIDC runs a whole OIDC sign-in from b and answers the callback's
// redirect, failing the test unless the start reached idp.
func (b *browser) signInOIDC(t *testing.T, st *site, idp *accesstest.IdP) (code int, location string) {
	t.Helper()
	code, loc := b.startSignIn(t, st)
	if code != http.StatusFound || !strings.HasPrefix(loc, idp.Issuer()) {
		t.Fatalf("sign-in start = %d %q, want a redirect to the IdP", code, loc)
	}
	w := b.send(st, http.MethodGet, authorize(t, idp, loc), "")
	return w.Code, w.Header().Get("Location")
}

func hasSession(b *browser) bool {
	for _, c := range b.jar.Cookies(b.origin) {
		if strings.HasSuffix(c.Name, "sfx_session") && c.Value != "" {
			return true
		}
	}
	return false
}

func TestOIDCProviderRetriesWithoutCaching(t *testing.T) {
	st, e, idp, disc := oidcSite(t, accesstest.IdPOptions{})
	clock := &fakeClock{at: time.Unix(1_000_000, 0)}
	st.s.oidc.now = clock.now
	// account.New built the provider at compose; a renamed provider makes
	// the next resolution rebuild it, so discovery is counted from here.
	retried := map[string]any{keyOIDCName: "Retried IdP"}
	e.set(func(e *env) { e.auth = oidcSection(t, idp, siteCallback, retried) })
	base := disc.count()
	calls := func() int { return disc.count() - base }
	unavailable := func(t *testing.T, peer string) {
		t.Helper()
		b := newBrowser(t, siteOrigin, peer)
		w := b.send(st, http.MethodGet, st.path(t, "authOIDCStartSignIn"), "")
		if w.Code != http.StatusBadRequest || codeOf(t, w) != "auth_oidc_unavailable" {
			t.Errorf("start from %s = %d %s, want 400 auth_oidc_unavailable", peer, w.Code, w.Body)
		}
	}
	disc.set(true)
	unavailable(t, "192.0.2.10")
	if got := calls(); got != 1 {
		t.Fatalf("discovery calls after a failed start = %d, want 1", got)
	}

	clock.advance(oidcRetry - time.Second)
	unavailable(t, "192.0.2.11")
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() { unavailable(t, "192.0.2."+strconv.Itoa(20+i)) })
	}
	wg.Wait()
	disc.set(false)
	unavailable(t, "192.0.2.12")
	if got := calls(); got != 1 {
		t.Errorf("discovery calls within %s of a failure = %d, want 1", oidcRetry, got)
	}

	clock.advance(time.Second)
	b := newBrowser(t, siteOrigin, "192.0.2.13")
	if code, loc := b.signInOIDC(t, st, idp); code != http.StatusFound || loc != "/" || !hasSession(b) {
		t.Errorf("sign-in after recovery = %d %q, session %v; want a signed-in redirect to /", code, loc, hasSession(b))
	}
	if got := calls(); got != 2 {
		t.Errorf("discovery calls after recovery = %d, want 2", got)
	}

	t.Run("an unchanged configuration reuses the provider", func(t *testing.T) {
		e.set(func(e *env) { e.auth = oidcSection(t, idp, siteCallback, retried) })
		if code, _ := newBrowser(t, siteOrigin, "192.0.2.14").startSignIn(t, st); code != http.StatusFound {
			t.Fatalf("start = %d, want 302", code)
		}
		if got := calls(); got != 2 {
			t.Errorf("discovery calls = %d, want 2: an unchanged configuration rebuilt the provider", got)
		}
	})
	t.Run("a changed OIDC field rebuilds it", func(t *testing.T) {
		e.set(func(e *env) { e.auth = oidcSection(t, idp, "https://nas.example:8443"+callbackPath, nil) })
		code, loc := newBrowser(t, siteOrigin, "192.0.2.15").startSignIn(t, st)
		if code != http.StatusFound || !strings.Contains(loc, url.QueryEscape("https://nas.example:8443"+callbackPath)) {
			t.Fatalf("start = %d %q, want a redirect naming the new redirect URL", code, loc)
		}
		if got := calls(); got != 3 {
			t.Errorf("discovery calls = %d, want 3", got)
		}
	})
}

func TestOIDCBuildOutlivesBootContext(t *testing.T) {
	t.Run("a start after boot builds on a detached context", func(t *testing.T) {
		idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com"})
		e := newEnv()
		e.auth = oidcSection(t, idp, siteCallback, nil)
		d := e.deps()
		d.OIDC = idp.Client()
		ctx, cancel := context.WithCancel(t.Context())
		s, err := compose(ctx, &d, accesstest.NewMemStore())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.shutdown(context.Background()) })
		cancel()
		code, loc := newBrowser(t, siteOrigin, "192.0.2.10").startSignIn(t, mount(t, s))
		if code != http.StatusFound || !strings.HasPrefix(loc, idp.Issuer()) {
			t.Errorf("start after boot's context ended = %d %q, want a redirect to the IdP", code, loc)
		}
	})
	t.Run("a callback verifies after the IdP rotates its signing key", func(t *testing.T) {
		idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com", Groups: []string{"media"}})
		e := newEnv()
		e.auth = oidcSection(t, idp, siteCallback, nil)
		d := e.deps()
		d.OIDC = idp.Client()
		ctx, cancel := context.WithCancel(t.Context())
		s, err := compose(ctx, &d, accesstest.NewMemStore())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.shutdown(context.Background()) })
		cancel()
		st := mount(t, s)
		createUser(t, s, "admin", access.RoleAdmin, testPassword)
		signIn := func(when, peer string) {
			t.Helper()
			b := newBrowser(t, siteOrigin, peer)
			if code, loc := b.signInOIDC(t, st, idp); code != http.StatusFound || loc != "/" || !hasSession(b) {
				t.Errorf("sign-in %s = %d %q, session %v; want a signed-in redirect to /", when, code, loc, hasSession(b))
			}
		}
		signIn("before the rotation", "192.0.2.10")
		idp.RotateKey()
		signIn("after RotateKey", "192.0.2.11")
		idp.RetireOldKeys()
		signIn("after RetireOldKeys", "192.0.2.12")
	})
	t.Run("an IdP that never answers discovery fails within the client timeout", func(t *testing.T) {
		idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com", Discovery: accesstest.IdPEndpoint{Delay: time.Minute}})
		e := newEnv()
		e.auth = oidcSection(t, idp, siteCallback, nil)
		st := newSite(t, e, accesstest.NewMemStore(), func(d *Deps) {
			d.OIDC = &http.Client{Transport: idp.Client().Transport, Timeout: 200 * time.Millisecond}
		})
		start := time.Now()
		w := newBrowser(t, siteOrigin, "192.0.2.10").send(st, http.MethodGet, st.path(t, "authOIDCStartSignIn"), "")
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("a start waited %s on a silent IdP, want about the 200ms client timeout", took)
		}
		if codeOf(t, w) != "auth_oidc_unavailable" {
			t.Errorf("start = %d %s, want auth_oidc_unavailable", w.Code, w.Body)
		}
	})
}

// tokenRedirect answers the IdP's token call (its one POST) with a 307 to
// another host and counts the requests that host receives.
type tokenRedirect struct {
	next http.RoundTripper
	mu   sync.Mutex
	hits int
}

const redirectHost = "elsewhere.example"

func (r *tokenRedirect) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host == redirectHost {
		r.mu.Lock()
		r.hits++
		r.mu.Unlock()
		return &http.Response{StatusCode: http.StatusInternalServerError, Body: http.NoBody, Request: req, Header: http.Header{}}, nil
	}
	if req.Method != http.MethodPost {
		return r.next.RoundTrip(req)
	}
	h := http.Header{"Location": {"https://" + redirectHost + req.URL.Path}}
	return &http.Response{StatusCode: http.StatusTemporaryRedirect, Body: http.NoBody, Request: req, Header: h}, nil
}

func (r *tokenRedirect) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.hits
}

// TestOIDCRefusesRedirects pins FA7 (RFC 9700 section 4.11): a 307 keeps the
// POST and its body, so a followed token-call redirect would hand the
// authorization code and the client secret to another host.
func TestOIDCRefusesRedirects(t *testing.T) {
	idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com", Groups: []string{"media"}})
	rt := &tokenRedirect{next: idp.Client().Transport}
	e := newEnv()
	e.auth = oidcSection(t, idp, siteCallback, nil)
	st := newSite(t, e, accesstest.NewMemStore(), func(d *Deps) {
		d.OIDC = &http.Client{Transport: rt, Timeout: 5 * time.Second}
	})
	createUser(t, st.s, "admin", access.RoleAdmin, testPassword)
	b := newBrowser(t, siteOrigin, "192.0.2.10")
	code, loc := b.signInOIDC(t, st, idp)
	if hasSession(b) || loc == "/" {
		t.Errorf("callback over a redirected token call = %d %q, want no session", code, loc)
	}
	if n := rt.count(); n != 0 {
		t.Errorf("the redirect target got %d requests, want 0: the token call followed the redirect", n)
	}
}

func TestOIDCSetsTheStoredModeForLinked(t *testing.T) {
	t.Run("the first provider built stores SSOForLinked", func(t *testing.T) {
		idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com", Groups: []string{"media"}})
		e := newEnv()
		e.auth = oidcSection(t, idp, siteCallback, nil)
		store := accesstest.NewMemStore()
		st := newSite(t, e, store, func(d *Deps) { d.OIDC = idp.Client() })
		if code, _ := newBrowser(t, siteOrigin, "192.0.2.30").startSignIn(t, st); code != http.StatusFound {
			t.Fatalf("start = %d, want 302", code)
		}
		if mode, set, err := store.SSOMode(t.Context()); err != nil || !set || mode != account.SSOForLinked {
			t.Errorf("stored mode %v set %v, %v; want SSOForLinked set", mode, set, err)
		}
	})
	t.Run("no provider stores no mode", func(t *testing.T) {
		store := accesstest.NewMemStore()
		st := newSite(t, newEnv(), store, nil)
		createUser(t, st.s, "admin", access.RoleAdmin, testPassword)
		if _, set, err := store.SSOMode(t.Context()); err != nil || set {
			t.Errorf("stored mode set %v, %v; want none while single sign-on is off", set, err)
		}
	})
}
