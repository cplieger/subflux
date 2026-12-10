package accounts

import (
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/cplieger/access"
	"github.com/cplieger/access/accesshttp"
	"github.com/cplieger/access/accesstest"
	"github.com/cplieger/subflux/internal/statedb"
)

func names(ds []accesshttp.Descriptor) []string {
	out := make([]string, len(ds))
	for i := range ds {
		out[i] = ds[i].Name
	}
	return out
}

func routeDescriptors(t *testing.T, s *Service) []accesshttp.Descriptor {
	t.Helper()
	routes, err := s.Routes(writeError)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]accesshttp.Descriptor, len(routes))
	for i := range routes {
		out[i] = routes[i].Descriptor
	}
	return out
}

func TestRoutesDropsUnmountedDescriptors(t *testing.T) {
	s, _ := memService(t, newEnv())
	all := names(accesshttp.Descriptors(descriptorConfig()))
	// The two routes subflux does not serve, written out here so a change
	// to the production table fails this test.
	if want := []string{"authOIDCStartLink", "authPasswordRemove"}; !slices.Equal(unmounted, want) {
		t.Errorf("unmounted = %v, want %v", unmounted, want)
	}
	for _, n := range unmounted {
		if !slices.Contains(all, n) {
			t.Errorf("the drop table names %s, which access does not serve", n)
		}
	}
	want := slices.DeleteFunc(slices.Clone(all), func(n string) bool { return slices.Contains(unmounted, n) })
	if got := names(routeDescriptors(t, s)); !slices.Equal(got, want) {
		t.Errorf("Routes names\n%v\nwant access's routes less the two unmounted\n%v", got, want)
	}
	if len(all)-len(want) != 2 {
		t.Errorf("Routes drops %d routes, want 2", len(all)-len(want))
	}
}

func TestDescriptorsMatchRoutes(t *testing.T) {
	s, _ := memService(t, newEnv())
	type shape struct{ name, method, path, class, scope, codes string }
	of := func(ds []accesshttp.Descriptor) []shape {
		out := make([]shape, len(ds))
		for i, d := range ds {
			out[i] = shape{d.Name, d.Method, d.Path, string(d.Class), d.Scope, fmt.Sprint(d.Codes)}
		}
		return out
	}
	if got, want := of(Descriptors()), of(routeDescriptors(t, s)); !slices.Equal(got, want) {
		t.Errorf("Descriptors()\n%v\nwant the routes Routes mounts\n%v", got, want)
	}
	t.Run("the binary links no accesstest", func(t *testing.T) {
		out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", "github.com/cplieger/subflux/cmd/subflux").Output()
		if err != nil {
			t.Fatalf("go list -deps: %v", err)
		}
		if !strings.Contains(string(out), "github.com/cplieger/subflux/internal/accounts\n") {
			t.Fatal("cmd/subflux does not link accounts, so this check proves nothing")
		}
		if strings.Contains(string(out), "github.com/cplieger/access/accesstest") {
			t.Error("cmd/subflux links accesstest")
		}
	})
}

func TestPasswordLoginGateWhileAuthUnparsed(t *testing.T) {
	login := func(t *testing.T, st *site, peer string) (int, string) {
		t.Helper()
		w := newBrowser(t, siteOrigin, peer).call(t, st, routeLoginPassword, accesshttp.LoginRequest{Username: "admin", Password: testPassword})
		return w.Code, codeOf(t, w)
	}
	t.Run("a broken auth section", func(t *testing.T) {
		e := newEnv()
		st := newSite(t, e, accesstest.NewMemStore(), nil)
		createUser(t, st.s, "admin", access.RoleAdmin, testPassword)
		e.set(func(e *env) { e.authOK = false })
		if code, answer := login(t, st, "203.0.113.7"); code != http.StatusForbidden || answer != string(access.CodePasswordLoginDisabled) {
			t.Errorf("public sign-in = %d %s, want 403 %s", code, answer, access.CodePasswordLoginDisabled)
		}
		for name, ds := range map[string][]accesshttp.Descriptor{"Descriptors": Descriptors(), "Routes": routeDescriptors(t, st.s)} {
			i := slices.IndexFunc(ds, func(d accesshttp.Descriptor) bool { return d.Name == routeLoginPassword })
			if i < 0 || !slices.Contains(ds[i].Codes, access.CodePasswordLoginDisabled) {
				t.Errorf("%s: the password sign-in descriptor does not list %s, which the gate answers", name, access.CodePasswordLoginDisabled)
			}
		}
		select {
		case ev := <-st.s.audit.events:
			if ev.Kind != "login.failure" || ev.IP != "203.0.113.7" || ev.Reason != "password_login_disabled" {
				t.Errorf("audit event = %+v, want a login.failure from 203.0.113.7", ev)
			}
		default:
			t.Error("the refusal queued no audit event")
		}
		for _, peer := range []string{"127.0.0.1", "192.168.1.5"} {
			if code, answer := login(t, st, peer); code != http.StatusOK {
				t.Errorf("sign-in from %s = %d %s, want 200", peer, code, answer)
			}
		}
		const proxy, bridge = "10.0.0.2", "172.17.0.1"
		e.set(func(e *env) {
			e.trusted = []netip.Prefix{netip.MustParsePrefix(proxy + "/32")}
			e.forwarders = []netip.Addr{netip.MustParseAddr(bridge)}
		})
		viaProxy := func(hdr http.Header) *httptest.ResponseRecorder {
			hdr.Set("X-Forwarded-For", "192.168.1.9")
			return newBrowser(t, siteOrigin, proxy).sendWith(st, http.MethodPost, st.path(t, routeLoginPassword),
				`{"username":"admin","password":"`+testPassword+`"}`, hdr)
		}
		if w := viaProxy(http.Header{"X-Forwarded-Proto": {"https"}}); w.Code != http.StatusForbidden || codeOf(t, w) != string(access.CodePasswordLoginDisabled) {
			t.Errorf("sign-in of a private client through the listed proxy = %d %s, want 403 %s", w.Code, w.Body, access.CodePasswordLoginDisabled)
		}
		for len(st.s.audit.events) > 0 {
			<-st.s.audit.events
		}
		if w := viaProxy(http.Header{}); w.Code != http.StatusForbidden || codeOf(t, w) != string(access.CodeHTTPSRequired) {
			t.Errorf("sign-in through the listed proxy over plain http = %d %s, want 403 %s", w.Code, w.Body, access.CodeHTTPSRequired)
		}
		for len(st.s.audit.events) > 0 {
			if ev := <-st.s.audit.events; ev.Reason == "password_login_disabled" {
				t.Errorf("the plain sign-in queued %+v, want no password_login_disabled event", ev)
			}
		}
		if code, answer := login(t, st, bridge); code != http.StatusForbidden || answer != string(access.CodePasswordLoginDisabled) {
			t.Errorf("sign-in from the host's forwarder %s = %d %s, want 403 %s", bridge, code, answer, access.CodePasswordLoginDisabled)
		}
	})
	t.Run("password sign-in parsed off beside another broken key", func(t *testing.T) {
		e := newEnv()
		st := newSite(t, e, accesstest.NewMemStore(), nil)
		createUser(t, st.s, "admin", access.RoleAdmin, testPassword)
		e.set(func(e *env) { e.auth = parsed(t, map[string]any{keyPasswordLogin: no}) })
		for _, peer := range []string{"127.0.0.1", "203.0.113.7"} {
			if code, answer := login(t, st, peer); code != http.StatusUnauthorized || answer != string(access.CodeInvalidCredentials) {
				t.Errorf("sign-in from %s = %d %s, want 401 %s: password login off verifies only a temporary password", peer, code, answer, access.CodeInvalidCredentials)
			}
		}
	})
}

func TestSignInBusyAnswers503(t *testing.T) {
	e := newEnv()
	puts := &atomic.Int64{}
	st := newSite(t, e, failureCounting{MemStore: accesstest.NewMemStore(), puts: puts}, nil)
	createUser(t, st.s, "admin", access.RoleAdmin, testPassword)
	var permits []*access.HashPermit
	for range 4 {
		p, err := st.s.hasher.h.Reserve(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		permits = append(permits, p)
	}
	w := newBrowser(t, siteOrigin, "192.0.2.10").call(t, st, routeLoginPassword, accesshttp.LoginRequest{Username: "admin", Password: "not the password at all"})
	if w.Code != http.StatusServiceUnavailable || codeOf(t, w) != string(access.CodeBusy) {
		t.Errorf("sign-in with every permit held = %d %s, want 503 %s", w.Code, w.Body, access.CodeBusy)
	}
	if got := puts.Load(); got != 0 {
		t.Errorf("failure records written by a busy sign-in = %d, want 0", got)
	}
	w = newBrowser(t, siteOrigin, "127.0.0.1").call(t, st, "authSetupPassword", accesshttp.SetupPasswordRequest{Username: "bob", Password: testPassword})
	if w.Code != http.StatusConflict {
		t.Errorf("setup after setup with every permit held = %d %s, want 409", w.Code, w.Body)
	}
	for _, p := range permits {
		p.Release()
	}

	var wg sync.WaitGroup
	var ok atomic.Int64
	for i := range 16 {
		wg.Go(func() {
			w := newBrowser(t, siteOrigin, "10.0.0."+strconv.Itoa(i+1)).call(t, st, routeLoginPassword, accesshttp.LoginRequest{Username: "admin", Password: testPassword})
			switch {
			case w.Code == http.StatusOK:
				ok.Add(1)
			case w.Code == http.StatusServiceUnavailable && codeOf(t, w) == string(access.CodeBusy):
			default:
				t.Errorf("concurrent sign-in %d = %d %s, want 200 or 503 %s", i, w.Code, w.Body, access.CodeBusy)
			}
		})
	}
	wg.Wait()
	if ok.Load() == 0 {
		t.Error("no concurrent sign-in succeeded")
	}
}

// storeSite is a site over a fresh state store signing in through idp.
func storeSite(t *testing.T, idp *accesstest.IdP, auth Config) (*site, *statedb.Store) {
	t.Helper()
	db := openStore(t)
	e := newEnv()
	e.auth = auth
	st := newSite(t, e, db.Accounts(), func(d *Deps) { d.Store, d.OIDC = db.Accounts(), idp.Client() })
	createOwner(t, st.s, "admin")
	return st, db
}

func commits(t *testing.T, db *statedb.Store) uint64 {
	t.Helper()
	in, err := db.Inspect(t.Context(), statedb.InspectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return in.Commits
}

func TestOIDCStartsWriteNothing(t *testing.T) {
	idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com", Groups: []string{"media"}})
	st, db := storeSite(t, idp, oidcSection(t, idp, siteCallback, nil))
	long := "/" + strings.Repeat("a", 3<<10)
	// The first resolution stores the SSO mode, the one commit before any
	// start is counted.
	if st.s.currentOIDC(t.Context()) == nil {
		t.Fatal("no provider")
	}

	before := commits(t, db)
	for i := range 1_000 {
		peer := "10.1." + strconv.Itoa(i/250) + "." + strconv.Itoa(i%250+1)
		if code, _ := newBrowser(t, siteOrigin, peer).startSignIn(t, st); code != http.StatusFound {
			t.Fatalf("start %d = %d, want 302", i, code)
		}
	}
	if after := commits(t, db); after != before {
		t.Errorf("store commits across 1,000 starts = %d, want 0", after-before)
	}

	t.Run("a sign-in start with a 3 KiB redirect", func(t *testing.T) {
		b := newBrowser(t, siteOrigin, "192.0.2.10")
		w := b.send(st, http.MethodGet, st.path(t, "authOIDCStartSignIn")+"?redirect="+url.QueryEscape(long), "")
		if w.Code != http.StatusFound {
			t.Fatalf("start = %d %s, want 302", w.Code, w.Body)
		}
		for _, c := range w.Result().Cookies() {
			if len(c.Value) > 1<<10 {
				t.Errorf("flow cookie %s is %d bytes: the redirect was sealed into it", c.Name, len(c.Value))
			}
		}
		cb := b.send(st, http.MethodGet, authorize(t, idp, w.Header().Get("Location")), "")
		if loc := cb.Header().Get("Location"); cb.Code != http.StatusFound || loc != "/" {
			t.Errorf("callback = %d %q, want a redirect to /", cb.Code, loc)
		}
	})
	t.Run("a step-up start with a 3 KiB redirect", func(t *testing.T) {
		b := newBrowser(t, siteOrigin, "127.0.0.1")
		b.signInPassword(t, st, "admin")
		w := b.call(t, st, "authOIDCStartStepUp", accesshttp.RedirectRequest{Redirect: long})
		if w.Code != http.StatusBadRequest || codeOf(t, w) != string(access.CodeBadRequest) {
			t.Errorf("step-up start = %d %s, want 400 %s", w.Code, w.Body, access.CodeBadRequest)
		}
	})
}

// TestOIDCLinkBoundToBrowser pins a pending identity to the browser session
// its callback ran in: one found while signed out ends at that browser's
// next sign-in, another browser holds none, and one found while signed in as
// carol links to carol once confirmed in that session. No redirect carries
// any cookie value either browser held or was set at any hop.
func TestOIDCLinkBoundToBrowser(t *testing.T) {
	idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com"})
	st, db := storeSite(t, idp, oidcSection(t, idp, siteCallback, linkOnly))
	carol := createUser(t, st.s, "carol", access.RoleUser, testPassword)
	var locations []string
	record := func(w *httptest.ResponseRecorder) *httptest.ResponseRecorder {
		if loc := w.Header().Get("Location"); loc != "" {
			locations = append(locations, loc)
		}
		return w
	}
	pending := func(b *browser) string {
		code, loc := b.startSignIn(t, st)
		locations = append(locations, loc)
		if code != http.StatusFound {
			t.Fatalf("start = %d", code)
		}
		record(b.send(st, http.MethodGet, authorize(t, idp, loc), ""))
		return b.attempt(t, st)
	}
	link := func(b *browser, attempt string) *httptest.ResponseRecorder {
		return record(b.call(t, st, "authOIDCLinkPending", accesshttp.PendingAttemptRequest{Attempt: attempt}))
	}
	notFound := func(what string, w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != http.StatusNotFound || codeOf(t, w) != string(access.CodeNotFound) {
			t.Errorf("%s = %d %s, want 404 %s", what, w.Code, w.Body, access.CodeNotFound)
		}
	}

	a := newBrowser(t, siteOrigin, "192.0.2.10")
	attempt := pending(a)
	a.signInPassword(t, st, "carol")
	notFound("the link after a sign-in in the browser that found the identity", link(a, attempt))
	other := newBrowser(t, siteOrigin, "192.0.2.11")
	other.signInPassword(t, st, "carol")
	notFound("another browser's link", link(other, attempt))

	attempt = pending(a)
	if a := answerOf(t, link(a, attempt)); a.Code != string(access.CodeOIDCFailed) || a.Reason != string(accesshttp.ReasonConfirmRequired) {
		t.Errorf("carol's session's link before a confirm = %+v, want %s %s", a, access.CodeOIDCFailed, accesshttp.ReasonConfirmRequired)
	}
	attempt = a.confirm(t, st, idp, attempt)
	i := slices.IndexFunc(a.jar.Cookies(a.origin), func(c *http.Cookie) bool { return strings.HasSuffix(c.Name, "_oidc_pending") })
	if i < 0 {
		t.Fatal("the confirm left no pending cookie in carol's browser")
	}
	other.jar.SetCookies(other.origin, a.jar.Cookies(a.origin)[i:i+1])
	before := storedSessions(t, db.Accounts())
	notFound("another session's link with the confirmed pending cookie", link(other, attempt))
	if got := storedSessions(t, db.Accounts()); !maps.Equal(got, before) {
		t.Errorf("another session's refused link changed the stored sessions (%d, want the %d before it)", len(got), len(before))
	}
	if u := mustUserIn(t, db, "carol"); !u.OIDC.IsZero() {
		t.Errorf("carol links %+v after another session's refused link, want no link", u.OIDC)
	}
	if w := link(a, attempt); w.Code != http.StatusOK {
		t.Fatalf("carol's session's link once confirmed = %d %s, want 200", w.Code, w.Body)
	}
	if u, ok, err := db.Accounts().UserByOIDC(t.Context(), access.OIDCIdentity{Issuer: idp.Issuer(), Subject: accesstest.DefaultIdPSubject}); err != nil || !ok || u.ID != carol.ID {
		t.Errorf("the link is stored on %+v, %v, %v; want carol's account, ID %d", u, ok, err, carol.ID)
	}
	for _, loc := range locations {
		for _, b := range []*browser{a, other} {
			for value, name := range b.seen {
				if len(value) >= 16 && strings.Contains(loc, value) {
					t.Errorf("redirect %q carries cookie %s", loc, name)
				}
			}
		}
		if strings.Contains(strings.ToLower(loc), "token") {
			t.Errorf("redirect %q names a token", loc)
		}
	}
}

func TestOIDCMaxLengthFieldsSignIn(t *testing.T) {
	issuer := "https://idp.example.com/"
	issuer += strings.Repeat("r", 255-len(issuer))
	host := "nas.example"
	for len(host) < 255-len("https://")-len(callbackPath) {
		host = "h" + host
		if n := strings.IndexByte(host, '.'); n == 63 {
			host = "h." + host[1:]
		}
	}
	redirect := "https://" + host + callbackPath
	clientID := strings.Repeat("c", 255)
	for name, n := range map[string]int{"issuer": len(issuer), "redirect": len(redirect), "client id": len(clientID)} {
		if n != 255 {
			t.Fatalf("%s is %d bytes, want 255", name, n)
		}
	}
	idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: issuer, ClientID: clientID, Groups: []string{"media"}})
	st, _ := storeSite(t, idp, oidcSection(t, idp, redirect, nil))
	b := newBrowser(t, "https://"+host, "192.0.2.10")
	if code, loc := b.signInOIDC(t, st, idp); code != http.StatusFound || loc != "/" || !hasSession(b) {
		t.Errorf("sign-in at the longest issuer, client id and redirect = %d %q, session %v; want signed in", code, loc, hasSession(b))
	}
}

// TestPlainLoopbackRefusedAtTheHandlers pins that dev.21's transport rule
// holds at the mounted handlers, loopback included: with every setting
// https, a passkey ceremony and a single sign-on callback reaching
// subflux over plain http from 127.0.0.1 answer auth_https_required and
// sign no one in.
func TestPlainLoopbackRefusedAtTheHandlers(t *testing.T) {
	const plainOrigin = "http://127.0.0.1:8374"
	t.Run("a passkey ceremony", func(t *testing.T) {
		st := passkeySite(t, newEnv(), siteOrigin)
		owner := newBrowser(t, siteOrigin, "127.0.0.1")
		owner.signInPassword(t, st, "admin")
		dev := accesstest.NewPasskeyDevice(t)
		owner.enrol(t, st, dev)
		plain := newBrowser(t, plainOrigin, "127.0.0.1")
		if _, code, answer := plain.ceremony(t, st, "authLoginPasskeyBegin"); code != http.StatusForbidden || answer != string(access.CodeHTTPSRequired) {
			t.Errorf("begin over plain http = %d %s, want 403 %s", code, answer, access.CodeHTTPSRequired)
		}
		c, code, answer := newBrowser(t, siteOrigin, "127.0.0.1").ceremony(t, st, "authLoginPasskeyBegin")
		if code != http.StatusOK {
			t.Fatalf("begin over https = %d %s", code, answer)
		}
		dev.Origin = siteOrigin
		if code, answer := plain.finish(t, st, "authLoginPasskeyFinish", c, dev.Assert(c.PublicKey)); code != http.StatusForbidden || answer != string(access.CodeHTTPSRequired) {
			t.Errorf("finish over plain http = %d %s, want 403 %s", code, answer, access.CodeHTTPSRequired)
		}
		if hasSession(plain) {
			t.Error("a plain http ceremony signed in")
		}
	})
	t.Run("a single sign-on callback", func(t *testing.T) {
		idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com", Groups: []string{"media"}})
		st, db := storeSite(t, idp, oidcSection(t, idp, siteCallback, nil))
		b := newBrowser(t, siteOrigin, "127.0.0.1")
		_, loc := b.startSignIn(t, st)
		callback := strings.Replace(authorize(t, idp, loc), siteOrigin, plainOrigin, 1)
		hdr := http.Header{}
		for _, c := range b.jar.Cookies(b.origin) {
			hdr.Add("Cookie", c.Name+"="+c.Value)
		}
		w := b.sendWith(st, http.MethodGet, callback, "", hdr)
		if w.Code != http.StatusForbidden || codeOf(t, w) != string(access.CodeHTTPSRequired) || w.Header().Get("Location") != "" {
			t.Errorf("callback over plain http = %d %q %s, want 403 %s and no redirect", w.Code, w.Header().Get("Location"), w.Body, access.CodeHTTPSRequired)
		}
		for _, c := range w.Result().Cookies() {
			if strings.HasSuffix(c.Name, "sfx_session") && c.Value != "" {
				t.Errorf("the plain callback set session cookie %s", c.Name)
			}
		}
		if n, err := db.Accounts().UserCount(t.Context()); err != nil || n != 1 {
			t.Errorf("users after the plain callback = %d, %v; want the owner alone", n, err)
		}
	})
}
