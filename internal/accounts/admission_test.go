package accounts

import (
	"encoding/json"
	"net/http"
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

// TestOIDCAdmissionRefusesOutsideTheGroups pins decision D4: with
// auto-provisioning on, oidc_allowed_groups admits every single sign-on
// operation, so a token whose groups claim is absent or holds no listed
// group is refused for sign-in, a linked sign-in, step-up and an invite,
// the owner included, and commits no user, link or session.
func TestOIDCAdmissionRefusesOutsideTheGroups(t *testing.T) {
	for name, groups := range map[string]any{"no groups claim": nil, "an unlisted group": []string{"other"}} {
		t.Run(name, func(t *testing.T) {
			t.Run("an unlinked sign-in provisions no one", func(t *testing.T) {
				st, store, idp := admissionSite(t, groups, nil)
				b := newBrowser(t, siteOrigin, "192.0.2.40")
				_, loc := b.signInOIDC(t, st, idp)
				refusedAt(t, "sign-in", loc)
				if hasSession(b) || users(t, store) != 1 {
					t.Errorf("session %v, users %d; want none and the owner alone", hasSession(b), users(t, store))
				}
				// The refused identity leaves no pending link to attach.
				createUser(t, st.s, "carol", access.RoleUser, testPassword)
				b.signInPassword(t, st, "carol")
				if w := b.call(t, st, "authOIDCLinkPending", nil); w.Code == http.StatusOK {
					t.Errorf("a pending link after the refused callback = %d %s, want a refusal", w.Code, w.Body)
				}
				carol := mustUser(t, store, "carol")
				sessions, err := store.SessionsByUserID(t.Context(), carol.ID)
				if !carol.OIDC.IsZero() || err != nil || len(sessions) != 1 || sessions[0].AuthMethod != access.MethodPassword {
					t.Errorf("carol after the link attempt: link %+v, sessions %+v, %v; want no link and the password session alone", carol.OIDC, sessions, err)
				}
			})
			for _, who := range []string{"carol", "admin"} {
				t.Run("a linked sign-in and step-up of "+who, func(t *testing.T) {
					st, store, idp := admissionSite(t, groups, nil)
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
				st, store, idp := admissionSite(t, groups, nil)
				admin := newBrowser(t, siteOrigin, "192.0.2.42")
				admin.signInPassword(t, st, "admin")
				w := admin.call(t, st, "authAdminInvite", accesshttp.InviteRequest{Role: access.RoleUser})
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
	t.Run("with auto-provisioning off no groups rule applies", func(t *testing.T) {
		st, store, idp := admissionSite(t, []string{"other"}, map[string]any{keyAutoProvision: no})
		createUser(t, st.s, "carol", access.RoleUser, testPassword)
		linkTo(t, store, idp, "carol")
		b := newBrowser(t, siteOrigin, "192.0.2.44")
		if code, loc := b.signInOIDC(t, st, idp); loc != "/" || !hasSession(b) {
			t.Errorf("linked sign-in outside the groups = %d %q, session %v; want signed in", code, loc, hasSession(b))
		}
		if users(t, store) != 2 {
			t.Errorf("users = %d, want the owner and carol", users(t, store))
		}
	})
}

func mustUser(t *testing.T, store *accesstest.MemStore, name string) *access.User {
	t.Helper()
	u, ok, err := store.UserByUsername(t.Context(), name)
	if err != nil || !ok {
		t.Fatalf("%s not stored: %v", name, err)
	}
	return u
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
