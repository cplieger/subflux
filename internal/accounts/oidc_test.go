package accounts

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/access/accesshttp"
	"github.com/cplieger/access/accesstest"
	"github.com/cplieger/access/account"
	"github.com/cplieger/access/oidc"
	"github.com/cplieger/go/slogx/capture"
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

// startSignIn serves the OIDC sign-in start from b and answers its status
// and the IdP URL its 200 body names.
func (b *browser) startSignIn(t *testing.T, st *site) (code int, flow string) {
	t.Helper()
	w := b.call(t, st, "authOIDCStartSignIn", accesshttp.RedirectRequest{})
	if w.Code != http.StatusOK {
		return w.Code, ""
	}
	return w.Code, flowURL(t, w.Result(), w.Body.Bytes())
}

// signInOIDC runs a whole OIDC sign-in from b and answers the callback's
// redirect, failing the test unless the start reached idp.
func (b *browser) signInOIDC(t *testing.T, st *site, idp *accesstest.IdP) (code int, location string) {
	t.Helper()
	code, loc := b.startSignIn(t, st)
	if code != http.StatusOK || !strings.HasPrefix(loc, idp.Issuer()) {
		t.Fatalf("sign-in start = %d %q, want the IdP's URL", code, loc)
	}
	w := b.send(st, http.MethodGet, authorize(t, idp, loc), "")
	return w.Code, w.Header().Get("Location")
}

// confirm runs the confirm of the pending identity b holds, named by
// attempt: the IdP signs it in again, and the callback lands on the sign-in
// page with oidc=confirmed, signing no one in. It answers the attempt
// naming the confirmed identity.
func (b *browser) confirm(t *testing.T, st *site, idp *accesstest.IdP, attempt string) string {
	t.Helper()
	w := b.call(t, st, "authOIDCStartConfirm", accesshttp.PendingAttemptRequest{Attempt: attempt})
	start := flowURL(t, w.Result(), w.Body.Bytes())
	cb := b.send(st, http.MethodGet, authorize(t, idp, start), "")
	if loc := cb.Header().Get("Location"); loc != signInPath+"?oidc=confirmed" {
		t.Fatalf("confirm callback = %d %q, want %s?oidc=confirmed", cb.Code, loc, signInPath)
	}
	return b.attempt(t, st)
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
		w := b.call(t, st, "authOIDCStartSignIn", accesshttp.RedirectRequest{})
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
		if code, _ := newBrowser(t, siteOrigin, "192.0.2.14").startSignIn(t, st); code != http.StatusOK {
			t.Fatalf("start = %d, want 200", code)
		}
		if got := calls(); got != 2 {
			t.Errorf("discovery calls = %d, want 2: an unchanged configuration rebuilt the provider", got)
		}
	})
	t.Run("a changed OIDC field rebuilds it", func(t *testing.T) {
		e.set(func(e *env) { e.auth = oidcSection(t, idp, "https://nas.example:8443"+callbackPath, nil) })
		code, loc := newBrowser(t, siteOrigin, "192.0.2.15").startSignIn(t, st)
		if code != http.StatusOK || !strings.Contains(loc, url.QueryEscape("https://nas.example:8443"+callbackPath)) {
			t.Fatalf("start = %d %q, want an IdP URL naming the new redirect URL", code, loc)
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
		if code != http.StatusOK || !strings.HasPrefix(loc, idp.Issuer()) {
			t.Errorf("start after boot's context ended = %d %q, want the IdP's URL", code, loc)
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
		w := newBrowser(t, siteOrigin, "192.0.2.10").call(t, st, "authOIDCStartSignIn", accesshttp.RedirectRequest{})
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

// TestOIDCRefusesRedirects: a 307 keeps the POST and its body, so a
// followed token-call redirect would hand the authorization code and the
// client secret to another host (RFC 9700 section 4.11).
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
		if code, _ := newBrowser(t, siteOrigin, "192.0.2.30").startSignIn(t, st); code != http.StatusOK {
			t.Fatalf("start = %d, want 200", code)
		}
		if mode, set, err := store.SSOMode(t.Context()); err != nil || !set || mode != account.SSOForLinked {
			t.Errorf("stored mode %v set %v, %v; want SSOForLinked set", mode, set, err)
		}
	})
	t.Run("an owner's stored SSOAlongside stays", func(t *testing.T) {
		idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com"})
		e := newEnv()
		e.auth = oidcSection(t, idp, siteCallback, nil)
		store := accesstest.NewMemStore()
		if err := store.SetSSOMode(t.Context(), account.SSOAlongside); err != nil {
			t.Fatal(err)
		}
		st := newSite(t, e, store, func(d *Deps) { d.OIDC = idp.Client() })
		if st.s.currentOIDC(t.Context()) == nil {
			t.Fatal("no provider with a mode stored")
		}
		if mode, set, err := store.SSOMode(t.Context()); err != nil || !set || mode != account.SSOAlongside {
			t.Errorf("stored mode %v set %v, %v; want the owner's SSOAlongside kept", mode, set, err)
		}
	})
	t.Run("no operation gets the provider while the mode is being stored", func(t *testing.T) {
		idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com"})
		e := newEnv()
		e.auth = oidcSection(t, idp, siteCallback, nil)
		store := &modeStore{MemStore: accesstest.NewMemStore(), entered: make(chan struct{}), release: make(chan struct{})}
		st := newSite(t, e, store, func(d *Deps) { d.OIDC = idp.Client() })
		first := make(chan *oidc.Provider, 1)
		go func() { first <- st.s.currentOIDC(t.Context()) }()
		<-store.entered
		if p := st.s.currentOIDC(t.Context()); p != nil {
			t.Error("an operation got the provider while MigrateSSO had not committed")
		}
		close(store.release)
		if p := <-first; p == nil {
			t.Fatal("the migrating resolution got no provider once MigrateSSO committed")
		}
		if st.s.currentOIDC(t.Context()) == nil {
			t.Error("no provider after the mode was stored")
		}
	})
	t.Run("a failed SetSSOMode admits no provider and runs again", func(t *testing.T) {
		idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com"})
		e := newEnv()
		e.auth = oidcSection(t, idp, siteCallback, nil)
		store := &modeStore{MemStore: accesstest.NewMemStore(), fail: errors.New("disk full")}
		st := newSite(t, e, store, func(d *Deps) { d.OIDC = idp.Client() })
		if st.s.currentOIDC(t.Context()) != nil {
			t.Error("a provider was admitted after SetSSOMode failed")
		}
		if _, set, _ := store.SSOMode(t.Context()); set {
			t.Error("a mode is stored after SetSSOMode failed")
		}
		store.mu.Lock()
		store.fail = nil
		store.mu.Unlock()
		if st.s.currentOIDC(t.Context()) == nil {
			t.Error("no provider once SetSSOMode works again")
		}
		if mode, set, err := store.SSOMode(t.Context()); err != nil || !set || mode != account.SSOForLinked {
			t.Errorf("stored mode %v set %v, %v; want SSOForLinked once the retry commits", mode, set, err)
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

// modeStore is a MemStore whose SetSSOMode fails with fail, or signals
// entered and waits for release when those are set.
type modeStore struct {
	*accesstest.MemStore
	fail    error
	entered chan struct{}
	release chan struct{}
	mu      sync.Mutex
}

func (m *modeStore) Update(ctx context.Context, fn func(account.Tx) error) error {
	return m.MemStore.Update(ctx, func(tx account.Tx) error { return fn(&modeTx{Tx: tx, m: m}) })
}

type modeTx struct {
	account.Tx
	m *modeStore
}

func (t *modeTx) SetSSOMode(ctx context.Context, mode account.SSOMode) error {
	t.m.mu.Lock()
	fail := t.m.fail
	t.m.mu.Unlock()
	if fail != nil {
		return fail
	}
	if t.m.entered != nil {
		close(t.m.entered)
		<-t.m.release
	}
	return t.Tx.SetSSOMode(ctx, mode)
}

// heldDiscovery is an IdP transport that holds every discovery request
// until release closes, counting them.
type heldDiscovery struct {
	next    http.RoundTripper
	release chan struct{}
	calls   atomic.Int32
}

func (h *heldDiscovery) RoundTrip(r *http.Request) (*http.Response, error) {
	if strings.HasSuffix(r.URL.Path, "/.well-known/openid-configuration") {
		h.calls.Add(1)
		select {
		case <-h.release:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	}
	return h.next.RoundTrip(r)
}

// TestStartupRunsNoDiscovery pins that building the service, whose
// account.New resolves both methods while marking the owner, never waits on
// the identity provider's discovery.
func TestStartupRunsNoDiscovery(t *testing.T) {
	idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com"})
	held := &heldDiscovery{next: idp.Client().Transport, release: make(chan struct{})}
	defer close(held.release)
	e := newEnv()
	e.auth = oidcSection(t, idp, siteCallback, nil)
	store := accesstest.NewMemStore()
	now := time.Now()
	if err := store.CreateUser(t.Context(), &access.User{Username: "admin", Role: access.RoleAdmin, Enabled: true, WebAuthnHandle: access.GenerateWebAuthnHandle(), CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	built := make(chan error, 1)
	go func() {
		d := e.deps()
		d.OIDC = &http.Client{Transport: held, Timeout: time.Minute}
		s, err := compose(context.Background(), &d, store)
		if err == nil {
			t.Cleanup(func() { _ = s.shutdown(context.Background()) })
		}
		built <- err
	}()
	select {
	case err := <-built:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("building the service waited on the held discovery")
	}
	if n := held.calls.Load(); n != 0 {
		t.Errorf("building the service made %d discovery requests, want none", n)
	}
	if u, _, _ := store.UserByUsername(t.Context(), "admin"); u == nil || !u.Owner {
		t.Error("account.New did not mark the owner")
	}
}

// TestOIDCDiscoveryCancelled pins that a discovery the caller cancelled is
// not kept as a failure: the next caller builds at once, within oidcRetry.
func TestOIDCDiscoveryCancelled(t *testing.T) {
	idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com"})
	disc := &discovery{next: idp.Client().Transport}
	clock := &fakeClock{at: time.Unix(1_000_000, 0)}
	o := &oidcProviders{
		flows: access.NewEphemeralSealer(), client: &http.Client{Transport: disc, Timeout: 5 * time.Second},
		logger: slog.New(slog.DiscardHandler), now: clock.now,
	}
	c := oidcSection(t, idp, siteCallback, linkOnly)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if p := o.get(cancelled, c); p != nil {
		t.Fatal("a cancelled discovery built a provider")
	}
	if p := o.get(t.Context(), c); p == nil {
		t.Error("the next caller after a cancelled discovery got no provider, want one built at once")
	}
}

// TestOIDCUnavailableLogNamesTheSetting pins that a failed provider build
// logs the issuer setting's name, never its value, and the HTTP status the
// discovery answered.
func TestOIDCUnavailableLogNamesTheSetting(t *testing.T) {
	idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://MARKER.invalid"})
	logger, rec := capture.New()
	o := &oidcProviders{
		flows: access.NewEphemeralSealer(), client: &http.Client{Transport: &discovery{next: idp.Client().Transport, fail: true}, Timeout: 5 * time.Second},
		logger: logger, now: time.Now,
	}
	if p := o.get(t.Context(), oidcSection(t, idp, siteCallback, nil)); p != nil {
		t.Fatal("a failed discovery built a provider")
	}
	if text := logText(rec); !strings.Contains(text, keyOIDCIssuer) || strings.Contains(strings.ToLower(text), "marker") {
		t.Errorf("logs %q, want the oidc_issuer setting named and not its value", text)
	}
	if text := logText(rec); !strings.Contains(text, "error=the OIDC provider's discovery failed: HTTP 503") || strings.Contains(text, "*") {
		t.Errorf("logs %q, want the discovery failure and its HTTP status named and no Go type name", text)
	}
}
