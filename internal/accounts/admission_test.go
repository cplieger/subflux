package accounts

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/cplieger/access"
	"github.com/cplieger/access/accesshttp"
	"github.com/cplieger/access/accesstest"
	"github.com/cplieger/access/account"
)

// admissionSite is a site signing in through an IdP whose token carries
// groups (nil omits the claim), under SSOAlongside so a linked regular user
// keeps its password, with the owner admin created; over the auth section
// oidcSection builds with over.
func admissionSite(t *testing.T, groups any, over map[string]any) (*site, *accesstest.MemStore, *accesstest.IdP) {
	t.Helper()
	idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com", Groups: groups})
	store := accesstest.NewMemStore()
	if err := store.SetSSOMode(t.Context(), account.SSOAlongside); err != nil {
		t.Fatal(err)
	}
	e := newEnv()
	e.auth = oidcSection(t, idp, siteCallback, over)
	st := newSite(t, e, store, func(d *Deps) { d.OIDC = idp.Client() })
	createOwner(t, st.s, "admin")
	return st, store, idp
}

// linkTo stores the IdP's identity on name's account.
func linkTo(t *testing.T, store *accesstest.MemStore, idp *accesstest.IdP, name string) {
	t.Helper()
	u, ok, err := store.UserByUsername(t.Context(), name)
	if err != nil || !ok {
		t.Fatalf("%s not stored: %v", name, err)
	}
	u.OIDC = access.OIDCIdentity{Issuer: idp.Issuer(), Subject: accesstest.DefaultIdPSubject}
	if err := store.UpdateUser(t.Context(), u); err != nil {
		t.Fatal(err)
	}
}

// refusedAt fails unless the callback's redirect carries the not-admitted
// refusal's code.
func refusedAt(t *testing.T, what, loc string) {
	t.Helper()
	u, err := url.Parse(loc)
	if err != nil || u.Query().Get("auth_error") != string(access.CodeForbidden) {
		t.Errorf("%s callback = %q, want a redirect with auth_error=%s", what, loc, access.CodeForbidden)
	}
}

// flowURL is the IdP URL a start route answered.
func flowURL(t *testing.T, w *http.Response, body []byte) string {
	t.Helper()
	var out accesshttp.OIDCStartResponse
	if w.StatusCode != http.StatusOK || json.Unmarshal(body, &out) != nil || out.URL == "" {
		t.Fatalf("start = %d %s, want 200 with a URL", w.StatusCode, body)
	}
	return out.URL
}

func users(t *testing.T, store *accesstest.MemStore) int {
	t.Helper()
	n, err := store.UserCount(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// TestOIDCAdmissionRefusesOutsideTheGroups pins that oidc_allowed_groups
// admits every single sign-on operation, whether accounts are created on
// first sign-in or not, so a token whose groups claim is absent or holds no listed
// group is refused for sign-in, a linked sign-in, step-up and an invite,
// the owner included, and commits no user, link or session.
func TestOIDCAdmissionRefusesOutsideTheGroups(t *testing.T) {
	for name, c := range map[string]struct {
		groups any
		auto   string
	}{
		"no groups claim":                        {nil, yes},
		"an unlisted group":                      {[]string{"other"}, yes},
		"no groups claim, no accounts created":   {nil, no},
		"an unlisted group, no accounts created": {[]string{"other"}, no},
	} {
		t.Run(name, func(t *testing.T) {
			groups, auth := c.groups, map[string]any{keyAutoProvision: c.auto}
			t.Run("an unlinked sign-in provisions no one", func(t *testing.T) {
				st, store, idp := admissionSite(t, groups, auth)
				b := newBrowser(t, siteOrigin, "192.0.2.40")
				_, loc := b.signInOIDC(t, st, idp)
				refusedAt(t, "sign-in", loc)
				if hasSession(b) || users(t, store) != 1 {
					t.Errorf("session %v, users %d; want none and the owner alone", hasSession(b), users(t, store))
				}
				// The refused identity leaves no pending link to attach.
				createUser(t, st.s, "carol", access.RoleUser, testPassword)
				b.signInPassword(t, st, "carol")
				if w := b.call(t, st, "authOIDCPending", nil); w.Code != http.StatusNotFound || codeOf(t, w) != string(access.CodeNotFound) {
					t.Errorf("the pending identity after the refused callback = %d %s, want 404 %s", w.Code, w.Body, access.CodeNotFound)
				}
				carol := mustUser(t, store, "carol")
				sessions, err := store.SessionsByUserID(t.Context(), carol.ID)
				if !carol.OIDC.IsZero() || err != nil || len(sessions) != 1 || sessions[0].AuthMethod != access.MethodPassword {
					t.Errorf("carol after the link attempt: link %+v, sessions %+v, %v; want no link and the password session alone", carol.OIDC, sessions, err)
				}
			})
			for _, who := range []string{"carol", "admin"} {
				t.Run("a linked sign-in and step-up of "+who, func(t *testing.T) {
					st, store, idp := admissionSite(t, groups, auth)
					if who == "carol" {
						createUser(t, st.s, who, access.RoleUser, testPassword)
					}
					linkTo(t, store, idp, who)
					b := newBrowser(t, siteOrigin, "192.0.2.41")
					_, loc := b.signInOIDC(t, st, idp)
					refusedAt(t, "linked sign-in", loc)
					if hasSession(b) {
						t.Error("a refused linked sign-in left a session")
					}
					b.signInPassword(t, st, who)
					w := b.call(t, st, "authOIDCStartStepUp", accesshttp.RedirectRequest{})
					start := flowURL(t, w.Result(), w.Body.Bytes())
					up := b.send(st, http.MethodGet, authorize(t, idp, start), "")
					refusedAt(t, "step-up", up.Header().Get("Location"))
					sessions, err := store.SessionsByUserID(t.Context(), mustUser(t, store, who).ID)
					if err != nil || len(sessions) != 1 || sessions[0].AuthMethod != access.MethodPassword {
						t.Errorf("sessions after the refused step-up = %+v, %v; want the password session alone", sessions, err)
					}
				})
			}
			t.Run("an invite accepted by single sign-on creates no one", func(t *testing.T) {
				st, store, idp := admissionSite(t, groups, auth)
				admin := newBrowser(t, siteOrigin, "192.0.2.42")
				admin.signInPassword(t, st, "admin")
				w := admin.call(t, st, "authAdminInvite", accesshttp.InviteRequest{Username: "guest", Role: access.RoleUser})
				var tok accesshttp.TokenResponse
				if w.Code != http.StatusOK && w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &tok) != nil || tok.Token == "" {
					t.Fatalf("invite = %d %s", w.Code, w.Body)
				}
				guest := newBrowser(t, siteOrigin, "192.0.2.43")
				w = guest.call(t, st, "authInviteAcceptOIDC", accesshttp.TokenRequest{Token: tok.Token})
				start := flowURL(t, w.Result(), w.Body.Bytes())
				cb := guest.send(st, http.MethodGet, authorize(t, idp, start), "")
				refusedAt(t, "invite", cb.Header().Get("Location"))
				if hasSession(guest) || users(t, store) != 1 {
					t.Errorf("session %v, users %d; want none and the owner alone", hasSession(guest), users(t, store))
				}
			})
		})
	}
	for name, c := range map[string]struct {
		groups []string
		over   map[string]any
	}{
		"an empty list admits every linked account":           {[]string{"other"}, linkOnly},
		"a listed group is admitted with no accounts created": {[]string{"media"}, map[string]any{keyAutoProvision: no}},
	} {
		t.Run(name, func(t *testing.T) {
			st, store, idp := admissionSite(t, c.groups, c.over)
			createUser(t, st.s, "carol", access.RoleUser, testPassword)
			linkTo(t, store, idp, "carol")
			b := newBrowser(t, siteOrigin, "192.0.2.44")
			if code, loc := b.signInOIDC(t, st, idp); loc != "/" || !hasSession(b) {
				t.Errorf("linked sign-in = %d %q, session %v; want signed in", code, loc, hasSession(b))
			}
			if users(t, store) != 2 {
				t.Errorf("users = %d, want the owner and carol", users(t, store))
			}
		})
	}
}

func mustUser(t *testing.T, store *accesstest.MemStore, name string) *access.User {
	t.Helper()
	u, ok, err := store.UserByUsername(t.Context(), name)
	if err != nil || !ok {
		t.Fatalf("%s not stored: %v", name, err)
	}
	return u
}

// TestGroupsScopeAskedWithTheRule: many providers send the groups claim for
// the groups scope alone, and some refuse a scope they do not know.
func TestGroupsScopeAskedWithTheRule(t *testing.T) {
	idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com", Groups: []string{"media"}})
	e := newEnv()
	st := newSite(t, e, accesstest.NewMemStore(), func(d *Deps) { d.OIDC = idp.Client() })
	for _, c := range []struct {
		over map[string]any
		want string
	}{
		{linkOnly, "openid profile email"},
		{map[string]any{keyAutoProvision: no}, "openid profile email groups"},
		{nil, "openid profile email groups"},
	} {
		e.set(func(e *env) { e.auth = oidcSection(t, idp, siteCallback, c.over) })
		w := newBrowser(t, siteOrigin, "192.0.2.47").call(t, st, "authOIDCStartSignIn", accesshttp.RedirectRequest{})
		u, err := url.Parse(flowURL(t, w.Result(), w.Body.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		if got := u.Query().Get("scope"); got != c.want {
			t.Errorf("with %v the provider is asked for %q, want %q", c.over, got, c.want)
		}
	}
}

// TestStateNamesTheNormalizedProvider pins the provider name the sign-in
// screens read: the configured name in its RFC 8266 form, over https and
// over plain http, and a renamed provider's new name on the same service.
func TestStateNamesTheNormalizedProvider(t *testing.T) {
	const raw, want, renamed = "\uff21uthelia", "Authelia", "Keycloak"
	if got, err := access.NormalizeDisplayName(raw, maxProviderNameRunes); err != nil || got != want {
		t.Fatalf("NormalizeDisplayName(%q) = %q, %v; want %q", raw, got, err, want)
	}
	idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com", Groups: []string{"media"}})
	e := newEnv()
	e.auth = oidcSection(t, idp, siteCallback, map[string]any{keyOIDCName: raw})
	st := newSite(t, e, accesstest.NewMemStore(), func(d *Deps) { d.OIDC = idp.Client() })
	names := func(name string) {
		t.Helper()
		for _, origin := range []string{siteOrigin, "http://nas.example"} {
			w := newBrowser(t, origin, "192.0.2.46").send(st, http.MethodGet, st.path(t, "authState"), "")
			var state accesshttp.StateResponse
			if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &state) != nil {
				t.Fatalf("state at %s = %d %s", origin, w.Code, w.Body)
			}
			if state.OIDCProvider != name {
				t.Errorf("state at %s names %q, want %q", origin, state.OIDCProvider, name)
			}
		}
	}
	names(want)
	e.set(func(e *env) { e.auth = oidcSection(t, idp, siteCallback, map[string]any{keyOIDCName: renamed}) })
	names(renamed)
}

// TestPendingLinkFollowsTheRulesInForce: a pending identity's create and
// links decide on the rules in force when they run, so after its groups are
// narrowed, or the provider client that set the cookie is replaced, an
// older pending cookie commits no user, link or session. Narrowed groups
// answer not_admitted and end the pending identity; a replaced client reads
// it as absent. A link of an identity whose provider proof is not fresh
// answers confirm_required.
func TestPendingLinkFollowsTheRulesInForce(t *testing.T) {
	// pendingSite holds an identity the IdP names accesstest, which a local
	// account already takes, so the callback offers a pending creation.
	pendingSite := func(t *testing.T) (*site, *env, *accesstest.MemStore, *accesstest.IdP, *browser, string) {
		t.Helper()
		idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com", Groups: []string{"media"}})
		store := accesstest.NewMemStore()
		if err := store.SetSSOMode(t.Context(), account.SSOAlongside); err != nil {
			t.Fatal(err)
		}
		e := newEnv()
		e.auth = oidcSection(t, idp, siteCallback, nil)
		st := newSite(t, e, store, func(d *Deps) { d.OIDC = idp.Client() })
		createOwner(t, st.s, "admin")
		createUser(t, st.s, accesstest.DefaultIdPUsername, access.RoleUser, testPassword)
		b := newBrowser(t, siteOrigin, "192.0.2.50")
		if _, loc := b.signInOIDC(t, st, idp); hasSession(b) {
			t.Fatalf("the callback signed someone in (%q), want a pending creation", loc)
		}
		return st, e, store, idp, b, b.attempt(t, st)
	}
	create := func(t *testing.T, st *site, b *browser, attempt string) *httptest.ResponseRecorder {
		t.Helper()
		return b.call(t, st, "authOIDCCreatePending", accesshttp.PendingCreateRequest{Attempt: attempt, Username: "newcomer"})
	}
	refused := func(t *testing.T, what string, w *httptest.ResponseRecorder, status int, code access.Code, reason string) {
		t.Helper()
		if a := answerOf(t, w); w.Code != status || a.Code != string(code) || a.Reason != reason {
			t.Errorf("%s = %d %s, want %d %s %q", what, w.Code, w.Body, status, code, reason)
		}
	}
	nothingCommitted := func(t *testing.T, store *accesstest.MemStore, b *browser, want int, sessions map[string]access.HashKey) {
		t.Helper()
		if n := users(t, store); n != want || hasSession(b) {
			t.Errorf("users %d, session %v; want %d users and no session", n, hasSession(b), want)
		}
		if got := storedSessions(t, store); !maps.Equal(got, sessions) {
			t.Errorf("stored sessions %d changed across the refusal, want the %d before it", len(got), len(sessions))
		}
		if _, ok, err := store.UserByOIDC(t.Context(), access.OIDCIdentity{Issuer: "https://idp.example.com", Subject: accesstest.DefaultIdPSubject}); ok || err != nil {
			t.Errorf("the identity is linked (%v, %v), want no link", ok, err)
		}
	}
	t.Run("the rules unchanged create the account", func(t *testing.T) {
		st, _, store, _, b, attempt := pendingSite(t)
		if w := create(t, st, b, attempt); w.Code != http.StatusOK || !hasSession(b) || users(t, store) != 3 {
			t.Errorf("create = %d %s, session %v, users %d; want the account created and signed in", w.Code, w.Body, hasSession(b), users(t, store))
		}
	})
	t.Run("narrowed groups refuse the creation and end the pending identity", func(t *testing.T) {
		st, e, store, idp, b, attempt := pendingSite(t)
		before := storedSessions(t, store)
		e.set(func(e *env) {
			e.auth = oidcSection(t, idp, siteCallback, map[string]any{keyAllowedGroups: []string{"other"}})
		})
		refused(t, "create under narrowed groups", create(t, st, b, attempt), http.StatusForbidden, access.CodeForbidden, string(accesshttp.ReasonNotAdmitted))
		nothingCommitted(t, store, b, 2, before)
		e.set(func(e *env) { e.auth = oidcSection(t, idp, siteCallback, nil) })
		refused(t, "create once the groups are restored", create(t, st, b, attempt), http.StatusNotFound, access.CodeNotFound, "")
		nothingCommitted(t, store, b, 2, before)
	})
	t.Run("a replaced provider client reads the pending identity as absent", func(t *testing.T) {
		st, e, store, idp, b, attempt := pendingSite(t)
		before := storedSessions(t, store)
		e.set(func(e *env) {
			e.auth = oidcSection(t, idp, siteCallback, map[string]any{keyOIDCClientID: "another-client"})
		})
		refused(t, "create under another client ID", create(t, st, b, attempt), http.StatusNotFound, access.CodeNotFound, "")
		nothingCommitted(t, store, b, 2, before)
	})
	t.Run("a link needs a fresh proof and the groups in force", func(t *testing.T) {
		st, e, store, idp, _, _ := pendingSite(t)
		carol := newBrowser(t, siteOrigin, "192.0.2.51")
		createUser(t, st.s, "carol", access.RoleUser, testPassword)
		carol.signInPassword(t, st, "carol")
		if _, loc := carol.signInOIDC(t, st, idp); loc == "/" {
			t.Fatalf("carol's callback signed the identity in, want a pending link")
		}
		attempt := carol.attempt(t, st)
		link := func() *httptest.ResponseRecorder {
			return carol.call(t, st, "authOIDCLinkPending", accesshttp.PendingAttemptRequest{Attempt: attempt})
		}
		unchanged := func(what string, before map[string]access.HashKey) {
			t.Helper()
			if got := storedSessions(t, store); !maps.Equal(got, before) {
				t.Errorf("%s changed the stored sessions (%d, want the %d before it)", what, len(got), len(before))
			}
		}
		before := storedSessions(t, store)
		refused(t, "the link before a confirm", link(), http.StatusUnauthorized, access.CodeOIDCFailed, string(accesshttp.ReasonConfirmRequired))
		unchanged("the link before a confirm", before)
		attempt = carol.confirm(t, st, idp, attempt)
		before = storedSessions(t, store)
		e.set(func(e *env) {
			e.auth = oidcSection(t, idp, siteCallback, map[string]any{keyAllowedGroups: []string{"other"}})
		})
		refused(t, "the confirmed link under narrowed groups", link(), http.StatusForbidden, access.CodeForbidden, string(accesshttp.ReasonNotAdmitted))
		unchanged("the confirmed link under narrowed groups", before)
		if u := mustUser(t, store, "carol"); !u.OIDC.IsZero() {
			t.Errorf("carol links %+v after the refusals, want no link", u.OIDC)
		}
		if n := users(t, store); n != 3 {
			t.Errorf("users = %d, want admin, accesstest and carol", n)
		}
	})
}
