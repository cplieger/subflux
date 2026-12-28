package accounts

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/access/accesshttp"
	"github.com/cplieger/access/accesstest"
	"github.com/cplieger/access/account"
	"github.com/cplieger/subflux/internal/accountdb"
	"go.yaml.in/yaml/v4"
)

// recordingStore records, per Update, the writes its transaction made.
type recordingStore struct {
	*accesstest.MemStore
	mu      sync.Mutex
	updates [][]string
	// failures are the failure records the transactions wrote.
	failures []account.FailureRef
}

func (s *recordingStore) Update(ctx context.Context, fn func(account.Tx) error) error {
	s.mu.Lock()
	s.updates = append(s.updates, nil)
	n := len(s.updates) - 1
	s.mu.Unlock()
	return s.MemStore.Update(ctx, func(tx account.Tx) error { return fn(&recordingTx{Tx: tx, s: s, n: n}) })
}

func (s *recordingStore) record(n int, op string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.updates[n] = append(s.updates[n], op)
}

func (s *recordingStore) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.updates = nil
}

type recordingTx struct {
	account.Tx
	s *recordingStore
	n int
}

func (t *recordingTx) UpdateUser(ctx context.Context, u *access.User) error {
	t.s.record(t.n, "UpdateUser")
	return t.Tx.UpdateUser(ctx, u)
}

func (t *recordingTx) DeleteUserSessions(ctx context.Context, id int64, except string) ([]string, error) {
	t.s.record(t.n, "DeleteUserSessions")
	return t.Tx.DeleteUserSessions(ctx, id, except)
}

func (t *recordingTx) SetTemporaryPassword(ctx context.Context, rec access.TemporaryPassword) error {
	t.s.record(t.n, "SetTemporaryPassword")
	return t.Tx.SetTemporaryPassword(ctx, rec)
}

func (t *recordingTx) PutAuthFailure(ctx context.Context, f account.FailureCount) error {
	t.s.mu.Lock()
	t.s.failures = append(t.s.failures, f.FailureRef)
	t.s.mu.Unlock()
	return t.Tx.PutAuthFailure(ctx, f)
}

func (t *recordingTx) DeleteAuthFailures(ctx context.Context, name string, methods []access.Method) error {
	t.s.record(t.n, "DeleteAuthFailures")
	return t.Tx.DeleteAuthFailures(ctx, name, methods)
}

// eventService composes a service over e and a recording MemStore whose
// account events the returned func answers.
func eventService(t *testing.T, e *env) (*Service, *recordingStore, func() []account.Event) {
	t.Helper()
	var (
		mu     sync.Mutex
		events []account.Event
	)
	swap(t, &newAccount, func(ctx context.Context, c account.Config) (*account.Service, error) {
		c.OnEvent = func(e account.Event) {
			mu.Lock()
			defer mu.Unlock()
			events = append(events, e)
		}
		return account.New(ctx, c)
	})
	store := &recordingStore{MemStore: accesstest.NewMemStore()}
	d := e.deps()
	s, err := compose(t.Context(), &d, store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.shutdown(context.Background()) })
	return s, store, func() []account.Event {
		mu.Lock()
		defer mu.Unlock()
		out := slices.Clone(events)
		events = nil
		return out
	}
}

// actedAsSocket fails unless events holds kind with the admin socket as its
// actor.
func actedAsSocket(t *testing.T, events []account.Event, kind account.EventKind) {
	t.Helper()
	for _, e := range events {
		if e.Kind == kind {
			if e.Actor.OutOfBand != adminSocket {
				t.Errorf("%s actor = %+v, want the %s channel", kind, e.Actor, adminSocket)
			}
			return
		}
	}
	t.Errorf("no %s event; got %v", kind, events)
}

func authenticates(s *Service, with func(*http.Request)) bool {
	r := httptest.NewRequest(http.MethodGet, "https://127.0.0.1:8374/api/session", nil)
	r.RemoteAddr = "127.0.0.1:40000"
	with(r)
	_, err := s.authn.Authenticate(r)
	return err == nil
}

// factorRefs are the failure records seedFactors writes: each counted
// method in both trust contexts.
func factorRefs(username string) []account.FailureRef {
	key := newEnv().deps().Secrets.FailureKey
	mac := hmac.New(sha256.New, key[:])
	mac.Write([]byte(username))
	name := hex.EncodeToString(mac.Sum(nil))
	var refs []account.FailureRef
	for _, m := range []access.Method{access.MethodPassword, access.MethodTOTP, access.MethodRecoveryCode} {
		for _, trusted := range []bool{false, true} {
			refs = append(refs, account.FailureRef{Name: name, Method: m, Trusted: trusted})
		}
	}
	return refs
}

// seedFactors gives u an authenticator app, a recovery code and a locked
// failure record for each of factorRefs, and checks that a wrong password
// is counted under the name factorRefs computes.
func seedFactors(t *testing.T, s *Service, store *recordingStore, u *access.User) {
	t.Helper()
	hash, err := s.hasher.Hash(t.Context(), "recovery-code")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetTOTP(t.Context(), access.TOTP{UserID: u.ID, Sealed: "sealed", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetRecoveryCode(t.Context(), access.RecoveryCode{UserID: u.ID, Hash: access.NewHash(hash), CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	refs := factorRefs(u.Username)
	if _, err := s.account.PasswordLogin(t.Context(), clientAt("127.0.0.1"), account.Credentials{Username: u.Username, Password: access.NewSecret("not the password")}); err == nil {
		t.Fatal("a wrong password signed in")
	}
	if len(store.failures) == 0 || store.failures[len(store.failures)-1].Name != refs[0].Name {
		t.Fatalf("the wrong password's record = %v, want it under %s", store.failures, refs[0].Name)
	}
	for _, ref := range refs {
		locked := account.FailureCount{FailureRef: ref, Count: 100, Locked: true, LockedAt: time.Now()}
		if err := store.MemStore.Update(t.Context(), func(tx account.Tx) error { return tx.PutAuthFailure(t.Context(), locked) }); err != nil {
			t.Fatal(err)
		}
	}
}

// factorsHeld fails unless u's authenticator app and recovery code are
// present as want says, and each failure record of factorRefs is present
// as kept says of its method.
func factorsHeld(t *testing.T, store *recordingStore, u *access.User, want bool, kept func(access.Method) bool) {
	t.Helper()
	if _, found, err := store.TOTPByUserID(t.Context(), u.ID); err != nil || found != want {
		t.Errorf("%s's authenticator app: found %v, %v; want %v", u.Username, found, err, want)
	}
	if _, found, err := store.RecoveryCodeByUserID(t.Context(), u.ID); err != nil || found != want {
		t.Errorf("%s's recovery code: found %v, %v; want %v", u.Username, found, err, want)
	}
	for _, ref := range factorRefs(u.Username) {
		if _, found, err := store.AuthFailure(t.Context(), ref); err != nil || found != kept(ref.Method) {
			t.Errorf("%s's %s failure record (trusted %v): found %v, %v; want %v", u.Username, ref.Method, ref.Trusted, found, err, kept(ref.Method))
		}
	}
}

func TestCommandsActAsAdminSocket(t *testing.T) {
	t.Run("temporary-password clears the password and ends sessions, keys and locks in one transaction", func(t *testing.T) {
		s, store, events := eventService(t, newEnv())
		createOwner(t, s, "alice")
		in, err := s.account.PasswordLogin(t.Context(), clientAt("127.0.0.1"), account.Credentials{Username: "alice", Password: access.NewSecret(testPassword)})
		if err != nil {
			t.Fatal(err)
		}
		key, err := s.CreateKey(t.Context(), "alice", "ci", nil)
		if err != nil {
			t.Fatal(err)
		}
		cfg := s.authn.Cookie()
		cookie := func(r *http.Request) {
			r.AddCookie(&http.Cookie{Name: cfg.CookieName(), Value: in.SignedIn.Token.Reveal()})
		}
		keyed := func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+key.Secret) }
		if !authenticates(s, cookie) || !authenticates(s, keyed) {
			t.Fatal("the session or key does not authenticate before the issue")
		}
		if _, err := s.account.PasswordLogin(t.Context(), clientAt("127.0.0.1"), account.Credentials{Username: "alice", Password: access.NewSecret("not the password")}); err == nil {
			t.Fatal("a wrong password signed in")
		}
		if len(store.failures) == 0 {
			t.Fatal("the wrong password wrote no failure record")
		}
		lock := store.failures[len(store.failures)-1]
		locked := account.FailureCount{FailureRef: lock, Count: 100, Locked: true, LockedAt: time.Now()}
		if err := store.MemStore.Update(t.Context(), func(tx account.Tx) error { return tx.PutAuthFailure(t.Context(), locked) }); err != nil {
			t.Fatal(err)
		}
		if f, found, err := store.AuthFailure(t.Context(), lock); err != nil || !found || !f.Locked {
			t.Fatalf("the seeded failure record = %+v, %v, %v; want it locked", f, found, err)
		}
		store.reset()
		events()
		issued, err := s.TemporaryPassword(t.Context(), "Alice")
		temp := issued.Secret
		if err != nil || temp == "" {
			t.Fatalf("TemporaryPassword = %+v, %v", issued, err)
		}
		if issued.Dormant || issued.PasswordKept || !issued.ExpiresAt.After(time.Now().Add(23*time.Hour)) {
			t.Errorf("issue = %+v; want an ordinary password for 24 hours", issued)
		}
		if len(store.updates) != 1 {
			t.Fatalf("TemporaryPassword ran %d Updates, want 1", len(store.updates))
		}
		for _, op := range []string{"UpdateUser", "DeleteUserSessions", "DeleteAuthFailures", "SetTemporaryPassword"} {
			if !slices.Contains(store.updates[0], op) {
				t.Errorf("the issue's Update made no %s; it made %v", op, store.updates[0])
			}
		}
		if _, found, err := store.AuthFailure(t.Context(), lock); err != nil || found {
			t.Errorf("the failure record after the issue: found %v, %v; want it deleted", found, err)
		}
		if authenticates(s, cookie) {
			t.Error("the session still authenticates after the issue")
		}
		if authenticates(s, keyed) {
			t.Error("the key still authenticates after the issue")
		}
		ev := events()
		actedAsSocket(t, ev, account.EventTemporaryPasswordSet)
		actedAsSocket(t, ev, account.EventKeyRevoked)
		if _, err := s.account.PasswordLogin(t.Context(), clientAt("127.0.0.1"), account.Credentials{Username: "alice", Password: access.NewSecret(testPassword)}); err == nil {
			t.Error("the cleared password still signs in")
		}
		got, err := s.account.PasswordLogin(t.Context(), clientAt("127.0.0.1"), account.Credentials{Username: "alice", Password: access.NewSecret(temp)})
		if err != nil || got.Pending == nil || got.Pending.Next != account.NextSetCredential {
			t.Errorf("the temporary password's sign-in = %+v, %v; want a pending sign-in that asks for a credential", got, err)
		}
		if again, err := s.account.PasswordLogin(t.Context(), clientAt("127.0.0.1"), account.Credentials{Username: "alice", Password: access.NewSecret(temp)}); !errors.Is(err, account.ErrInvalidCredentials) {
			t.Errorf("the temporary password's second sign-in = %+v, %v; want ErrInvalidCredentials", again, err)
		}
	})
	t.Run("temporary-password with password sign-in off enrols a passkey", func(t *testing.T) {
		db := openStore(t)
		e := newEnv()
		e.auth = parsed(t, map[string]any{keyPasswordLogin: "false", keyPasskeyOrigins: []string{siteOrigin}})
		if err := db.Activate(t.Context(), MethodRecord(e.auth), func(context.Context, account.Tx, accountdb.AuthMethodState, bool, accountdb.AuthMethodState) error {
			return nil
		}, func(context.Context) error { return nil }); err != nil {
			t.Fatal(err)
		}
		d := e.deps()
		s, err := compose(t.Context(), &d, db.Accounts())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.shutdown(context.Background()) })
		createOwner(t, s, "root")
		createUser(t, s, "alice", access.RoleUser, testPassword)
		issued, err := s.TemporaryPassword(t.Context(), "alice")
		if err != nil || issued.Dormant {
			t.Fatalf("issue = %+v, %v; want an ordinary password", issued, err)
		}
		client := clientAt("127.0.0.1")
		got, err := s.account.PasswordLogin(t.Context(), client, account.Credentials{Username: "alice", Password: access.NewSecret(issued.Secret)})
		if err != nil || got.Pending == nil || got.Pending.Next != account.NextSetCredential || !slices.Equal(got.Pending.Methods, []access.Method{access.MethodPasskey}) {
			t.Fatalf("the temporary password's sign-in = %+v, %v; want a pending sign-in that enrols a passkey", got, err)
		}
		origin, err := access.ParseOrigin(siteOrigin)
		if err != nil {
			t.Fatal(err)
		}
		c, err := s.account.SetCredentialPasskeyBegin(t.Context(), client, got.Pending.Ticket, origin)
		if err != nil {
			t.Fatalf("SetCredentialPasskeyBegin: %v", err)
		}
		dev := accesstest.NewPasskeyDevice(t)
		in, err := s.account.SetCredentialPasskeyFinish(t.Context(), client, c.ID, bytes.NewReader(dev.Register(c.Options)))
		if err != nil || in.User == nil {
			t.Fatalf("SetCredentialPasskeyFinish = %+v, %v; want the credential set", in, err)
		}
		if n, err := db.Accounts().PasskeysByUserID(t.Context(), mustUserIn(t, db, "alice").ID); err != nil || len(n) != 1 {
			t.Errorf("alice's passkeys = %d, %v; want the one enrolled", len(n), err)
		}
	})
	t.Run("temporary-password under SSOOnly keeps a regular user's password, factors and locks, and links", func(t *testing.T) {
		idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com"})
		e := newEnv()
		e.auth = oidcSection(t, idp, siteCallback, linkOnly)
		store := &recordingStore{MemStore: accesstest.NewMemStore()}
		s := newSite(t, e, store, func(d *Deps) { d.OIDC = idp.Client() }).s
		createOwner(t, s, "root")
		alice := createUser(t, s, "alice", access.RoleUser, testPassword)
		seedFactors(t, s, store, alice)
		if err := store.SetSSOMode(t.Context(), account.SSOOnly); err != nil {
			t.Fatal(err)
		}
		issued, err := s.TemporaryPassword(t.Context(), "alice")
		if err != nil || !issued.Dormant || !issued.PasswordKept {
			t.Errorf("issue = %+v, %v; want a dormant issue that kept the password", issued, err)
		}
		if u, _, _ := store.UserByUsername(t.Context(), "alice"); u == nil || u.PasswordHash.IsZero() {
			t.Error("the issue cleared the dormant user's password")
		}
		factorsHeld(t, store, alice, true, func(access.Method) bool { return true })
	})
	t.Run("create-user normalises the name, takes the role and issues a temporary password", func(t *testing.T) {
		s, store, events := eventService(t, newEnv())
		createOwner(t, s, "root")
		events()
		issued, err := s.CreateUser(t.Context(), "Carol", "admin")
		if err != nil {
			t.Fatal(err)
		}
		created := events()
		actedAsSocket(t, created, account.EventUserCreated)
		actedAsSocket(t, created, account.EventTemporaryPasswordSet)
		got, err := s.account.PasswordLogin(t.Context(), clientAt("127.0.0.1"), account.Credentials{Username: "carol", Password: access.NewSecret(issued.Secret)})
		if err != nil || got.Pending == nil || got.Pending.Next != account.NextSetCredential || issued.Dormant {
			t.Errorf("carol's sign-in with %+v = %+v, %v; want a pending sign-in that sets a credential", issued, got, err)
		}
		u, ok, err := store.UserByUsername(t.Context(), "carol")
		if err != nil || !ok {
			t.Fatalf("carol not stored: %v", err)
		}
		if u.Role != access.RoleAdmin {
			t.Errorf("role = %q, want admin", u.Role)
		}
		if _, err := s.CreateUser(t.Context(), "dave", ""); err != nil {
			t.Fatal(err)
		}
		if d, _, _ := store.UserByUsername(t.Context(), "dave"); d == nil || d.Role != access.RoleUser {
			t.Errorf("an empty role did not create a regular user: %+v", d)
		}
		if _, err := s.CreateUser(t.Context(), "erin", "owner"); !errors.Is(err, ErrUnknownRole) {
			t.Errorf("role owner: %v, want ErrUnknownRole", err)
		}
	})
	t.Run("create-key answers the key once, under the configured scopes", func(t *testing.T) {
		s, _, events := eventService(t, newEnv())
		createUser(t, s, "alice", access.RoleAdmin, testPassword)
		key, err := s.CreateKey(t.Context(), "alice", "backup", []string{scopeRead})
		if err != nil {
			t.Fatal(err)
		}
		actedAsSocket(t, events(), account.EventKeyMinted)
		if p := bearer(t, s, access.NewSecret(key.Secret)); !slices.Equal(p.Scopes, []string{scopeRead}) {
			t.Errorf("key scopes = %v, want [read]", p.Scopes)
		}
		if _, err := s.CreateKey(t.Context(), "alice", "x", []string{"everything"}); !errors.Is(err, account.ErrUnknownScope) {
			t.Errorf("unknown scope: %v, want ErrUnknownScope", err)
		}
	})
	t.Run("reset-second-factor deletes both factors and their locks and ends sessions, keeping the password, its locks and keys", func(t *testing.T) {
		s, store, events := eventService(t, newEnv())
		createOwner(t, s, "root")
		alice := createUser(t, s, "alice", access.RoleUser, testPassword)
		signIn(t, s, "alice")
		seedFactors(t, s, store, alice)
		key, err := s.CreateKey(t.Context(), "alice", "ci", []string{scopeRead})
		if err != nil {
			t.Fatal(err)
		}
		events()
		if id, err := s.ResetSecondFactor(t.Context(), "Alice"); err != nil || id != alice.ID {
			t.Fatalf("ResetSecondFactor = %d, %v; want alice's ID", id, err)
		}
		actedAsSocket(t, events(), account.EventSecondFactorReset)
		factorsHeld(t, store, alice, false, func(m access.Method) bool { return m == access.MethodPassword })
		if u, _, err := store.UserByID(t.Context(), alice.ID); err != nil || u == nil || !u.PasswordHash.Equal(alice.PasswordHash) {
			t.Errorf("alice after the reset = %+v, %v; want her password kept", u, err)
		}
		if got, err := store.SessionsByUserID(t.Context(), alice.ID); err != nil || len(got) != 0 {
			t.Errorf("alice's sessions after the reset = %d, %v; want none", len(got), err)
		}
		if bearer(t, s, access.NewSecret(key.Secret)).User == nil {
			t.Error("alice's key no longer authenticates after the reset")
		}
		if _, err := s.ResetSecondFactor(t.Context(), "alice"); !errors.Is(err, ErrNoSecondFactor) {
			t.Errorf("a second reset = %v, want ErrNoSecondFactor", err)
		}
	})
	t.Run("relink-oidc removes the link and issues a temporary password in one transaction", func(t *testing.T) {
		idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com"})
		e := newEnv()
		e.auth = oidcSection(t, idp, siteCallback, linkOnly)
		s, store, events := eventService(t, e)
		createOwner(t, s, "root")
		createUser(t, s, "alice", access.RoleUser, testPassword)
		alice := mustUser(t, store.MemStore, "alice")
		alice.OIDC = access.OIDCIdentity{Issuer: idp.Issuer(), Subject: "lost"}
		if err := store.UpdateUser(t.Context(), alice); err != nil {
			t.Fatal(err)
		}
		if err := store.SetSSOMode(t.Context(), account.SSOAlongside); err != nil {
			t.Fatal(err)
		}
		signIn(t, s, "alice")
		store.reset()
		events()
		issued, err := s.RelinkOIDC(t.Context(), "Alice")
		if err != nil || issued.Secret == "" || issued.Dormant || issued.Owner {
			t.Fatalf("RelinkOIDC = %+v, %v; want an ordinary temporary password", issued, err)
		}
		if len(store.updates) != 1 {
			t.Errorf("RelinkOIDC ran %d Updates, want 1", len(store.updates))
		}
		ev := events()
		actedAsSocket(t, ev, account.EventOIDCUnlinked)
		actedAsSocket(t, ev, account.EventTemporaryPasswordSet)
		if u := mustUser(t, store.MemStore, "alice"); !u.OIDC.IsZero() {
			t.Errorf("alice still links %+v after the relink", u.OIDC)
		}
		if got, err := store.SessionsByUserID(t.Context(), alice.ID); err != nil || len(got) != 0 {
			t.Errorf("alice's sessions after the relink = %d, %v; want none", len(got), err)
		}
		got, err := s.account.PasswordLogin(t.Context(), clientAt("127.0.0.1"), account.Credentials{Username: "alice", Password: access.NewSecret(issued.Secret)})
		if err != nil || got.Pending == nil || got.Pending.Next != account.NextSetCredential {
			t.Errorf("the temporary password's sign-in = %+v, %v; want a pending sign-in that sets a credential", got, err)
		}
		if _, err := s.RelinkOIDC(t.Context(), "alice"); !errors.Is(err, ErrNotLinked) {
			t.Errorf("a relink of the unlinked alice = %v, want ErrNotLinked", err)
		}
	})
	t.Run("relink-oidc under SSOOnly lands the recovery's new identity on the account", func(t *testing.T) {
		idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com"})
		e := newEnv()
		e.auth = oidcSection(t, idp, siteCallback, linkOnly)
		store := accesstest.NewMemStore()
		st := newSite(t, e, store, func(d *Deps) { d.OIDC = idp.Client() })
		createOwner(t, st.s, "root")
		createUser(t, st.s, "alice", access.RoleUser, testPassword)
		alice := mustUser(t, store, "alice")
		alice.OIDC = access.OIDCIdentity{Issuer: idp.Issuer(), Subject: "lost"}
		if err := store.UpdateUser(t.Context(), alice); err != nil {
			t.Fatal(err)
		}
		if err := store.SetSSOMode(t.Context(), account.SSOOnly); err != nil {
			t.Fatal(err)
		}
		issued, err := st.s.RelinkOIDC(t.Context(), "alice")
		if err != nil || !issued.Dormant {
			t.Fatalf("RelinkOIDC under SSOOnly = %+v, %v; want a dormant issue", issued, err)
		}
		b := newBrowser(t, siteOrigin, "192.0.2.61")
		w := b.call(t, st, "authOIDCStartRecover", nil)
		b.send(st, http.MethodGet, authorize(t, idp, flowURL(t, w.Result(), w.Body.Bytes())), "")
		linkReq := accesshttp.PendingLinkByAdminRequest{Attempt: b.attempt(t, st), Username: "alice", TemporaryPassword: issued.Secret}
		if w := b.call(t, st, "authOIDCLinkByAdmin", linkReq); w.Code != http.StatusOK {
			t.Fatalf("the admin link after the relink = %d %s, want 200", w.Code, w.Body)
		}
		u, ok, err := store.UserByOIDC(t.Context(), access.OIDCIdentity{Issuer: idp.Issuer(), Subject: accesstest.DefaultIdPSubject})
		if err != nil || !ok || u.ID != alice.ID {
			t.Errorf("the new identity is stored on %+v, %v, %v; want alice's account, ID %d", u, ok, err, alice.ID)
		}
	})
	t.Run("relink-oidc is refused before anything is written", func(t *testing.T) {
		idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com"})
		e := newEnv()
		e.auth = oidcSection(t, idp, siteCallback, map[string]any{keyAutoProvision: no, keyAllowedGroups: []string{}, keyPasswordLogin: no})
		s, store, _ := eventService(t, e)
		createOwner(t, s, "root")
		createUser(t, s, "alice", access.RoleUser, testPassword)
		alice := mustUser(t, store.MemStore, "alice")
		alice.OIDC = access.OIDCIdentity{Issuer: idp.Issuer(), Subject: "lost"}
		if err := store.UpdateUser(t.Context(), alice); err != nil {
			t.Fatal(err)
		}
		if err := store.SetSSOMode(t.Context(), account.SSOAlongside); err != nil {
			t.Fatal(err)
		}
		if _, err := s.RelinkOIDC(t.Context(), "alice"); !errors.Is(err, ErrNoRecoveryMethod) {
			t.Errorf("a relink no sign-in could finish = %v, want ErrNoRecoveryMethod", err)
		}
		alice.Enabled = false
		if err := store.UpdateUser(t.Context(), alice); err != nil {
			t.Fatal(err)
		}
		if _, err := s.RelinkOIDC(t.Context(), "alice"); !errors.As(err, new(*account.PolicyError)) {
			t.Errorf("a relink of the disabled alice = %v, want a policy refusal", err)
		}
		if u := mustUser(t, store.MemStore, "alice"); u.OIDC.IsZero() || !u.PasswordHash.Equal(alice.PasswordHash) {
			t.Errorf("alice after the refusals = %+v; want her link and password kept", u)
		}
	})
	t.Run("an unknown user is not found", func(t *testing.T) {
		s, _, _ := eventService(t, newEnv())
		for name, call := range map[string]func() error{
			"temporary-password":  func() error { _, err := s.TemporaryPassword(t.Context(), "nobody"); return err },
			"reset-second-factor": func() error { _, err := s.ResetSecondFactor(t.Context(), "nobody"); return err },
			"relink-oidc":         func() error { _, err := s.RelinkOIDC(t.Context(), "nobody"); return err },
			"create-key":          func() error { _, err := s.CreateKey(t.Context(), "nobody", "", nil); return err },
		} {
			if err := call(); !errors.Is(err, account.ErrNotFound) {
				t.Errorf("%s: %v, want account.ErrNotFound", name, err)
			}
		}
		if _, err := s.TemporaryPassword(t.Context(), " \x00"); !errors.Is(err, access.ErrUsernameInvalid) && !errors.Is(err, access.ErrUsernameEmpty) {
			t.Errorf("an invalid username: %v, want the username rule's error", err)
		}
	})
}

// TestTemporaryPasswordRefusedBeforeClearing pins recoverable: an issue no
// sign-in could finish, and one access would make under the unset mode for
// a linked user SSOForLinked keeps on single sign-on, are refused with the
// password, sessions and records untouched; the owner and a stored
// SSOAlongside still recover.
func TestTemporaryPasswordRefusedBeforeClearing(t *testing.T) {
	untouched := func(t *testing.T, store account.Store, u *access.User, sessions int) {
		t.Helper()
		got, _, err := store.UserByID(t.Context(), u.ID)
		if err != nil || got == nil || !got.PasswordHash.Equal(u.PasswordHash) {
			t.Errorf("%s after the refusal = %+v, %v; want its password kept", u.Username, got, err)
		}
		if _, found, err := store.TemporaryPasswordByUserID(t.Context(), u.ID); err != nil || found {
			t.Errorf("a temporary password is stored for %s: %v, %v", u.Username, found, err)
		}
		if got, err := store.SessionsByUserID(t.Context(), u.ID); err != nil || len(got) != sessions {
			t.Errorf("%s's sessions after the refusal = %d, %v; want %d", u.Username, len(got), err, sessions)
		}
	}
	t.Run("password sign-in off with no passkey origin, then on", func(t *testing.T) {
		e := newEnv()
		e.auth = parsed(t, map[string]any{keyPasswordLogin: "false"})
		s, store, _ := eventService(t, e)
		createOwner(t, s, "root")
		alice := createUser(t, s, "alice", access.RoleUser, testPassword)
		_, err := s.TemporaryPassword(t.Context(), "alice")
		if !errors.Is(err, ErrNoRecoveryMethod) || !strings.Contains(err.Error(), "enable-password-login") || !strings.Contains(err.Error(), keyPasskeyOrigins) {
			t.Errorf("TemporaryPassword = %v, want ErrNoRecoveryMethod naming enable-password-login and %s", err, keyPasskeyOrigins)
		}
		untouched(t, store, alice, 0)
		e.set(func(e *env) { e.auth = parsed(t, map[string]any{keyPasswordLogin: "true"}) })
		issued, err := s.TemporaryPassword(t.Context(), "alice")
		if err != nil {
			t.Fatalf("TemporaryPassword with password sign-in on: %v", err)
		}
		got, err := s.account.PasswordLogin(t.Context(), clientAt("127.0.0.1"), account.Credentials{Username: "alice", Password: access.NewSecret(issued.Secret)})
		if err != nil || got.Pending == nil || got.Pending.Next != account.NextSetCredential || !slices.Contains(got.Pending.Methods, access.MethodPassword) {
			t.Fatalf("the temporary password's sign-in = %+v, %v; want a pending sign-in that sets a password", got, err)
		}
		const chosen = "a new password of alice's own 7"
		set, err := s.account.SetCredentialPassword(t.Context(), clientAt("127.0.0.1"), got.Pending.Ticket, access.NewSecret(chosen))
		if err != nil || set.CredentialSet == nil || set.CredentialSet.User.ID != alice.ID || set.SignedIn.Token.Reveal() != "" {
			t.Fatalf("SetCredentialPassword = %+v, %v; want alice's credential set and no session", set, err)
		}
		if _, err := s.account.PasswordLogin(t.Context(), clientAt("127.0.0.1"), account.Credentials{Username: "alice", Password: access.NewSecret(chosen)}); err != nil {
			t.Errorf("the chosen password's sign-in: %v", err)
		}
	})
	t.Run("an owner with password sign-in off and a passkey origin", func(t *testing.T) {
		e := newEnv()
		e.auth = parsed(t, map[string]any{keyPasswordLogin: "false", keyPasskeyOrigins: []string{siteOrigin}})
		s, store, _ := eventService(t, e)
		root := createOwner(t, s, "root")
		key, err := s.CreateKey(t.Context(), "root", "ci", nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = s.TemporaryPassword(t.Context(), "root")
		if !errors.Is(err, ErrNoRecoveryMethod) || !strings.Contains(err.Error(), "enable-password-login") {
			t.Errorf("TemporaryPassword = %v, want ErrNoRecoveryMethod naming enable-password-login", err)
		}
		untouched(t, store, root, 0)
		if bearer(t, s, access.NewSecret(key.Secret)).User == nil {
			t.Error("the refused issue revoked the owner's key")
		}
	})
	t.Run("a linked user while setting the mode fails", func(t *testing.T) {
		idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com"})
		e := newEnv()
		e.auth = oidcSection(t, idp, siteCallback, nil)
		store := &modeStore{MemStore: accesstest.NewMemStore(), fail: errors.New("disk full")}
		st := newSite(t, e, store, func(d *Deps) { d.OIDC = idp.Client() })
		createOwner(t, st.s, "root")
		createUser(t, st.s, "carol", access.RoleUser, testPassword)
		linked := map[string]*access.User{}
		for _, name := range []string{"root", "carol"} {
			u := mustUser(t, store.MemStore, name)
			u.OIDC = access.OIDCIdentity{Issuer: idp.Issuer(), Subject: name}
			if err := store.UpdateUser(t.Context(), u); err != nil {
				t.Fatal(err)
			}
			linked[name] = u
		}
		signIn(t, st.s, "carol")
		if _, err := st.s.TemporaryPassword(t.Context(), "carol"); !errors.Is(err, account.ErrSSOLinked) {
			t.Errorf("TemporaryPassword(carol) = %v, want account.ErrSSOLinked", err)
		}
		untouched(t, store, linked["carol"], 1)
		if issued, err := st.s.TemporaryPassword(t.Context(), "root"); err != nil || issued.Secret == "" {
			t.Errorf("the owner's TemporaryPassword = %+v, %v; want it issued", issued, err)
		}
		if err := store.SetSSOMode(t.Context(), account.SSOAlongside); err != nil {
			t.Fatal(err)
		}
		if issued, err := st.s.TemporaryPassword(t.Context(), "carol"); err != nil || issued.Dormant {
			t.Errorf("TemporaryPassword(carol) under a stored SSOAlongside = %+v, %v; want an ordinary issue", issued, err)
		}
	})
	t.Run("a linked user while the auth section failed to load and no mode is stored", func(t *testing.T) {
		idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com"})
		e := newEnv()
		e.authOK = false
		store := accesstest.NewMemStore()
		st := newSite(t, e, store, func(d *Deps) { d.OIDC = idp.Client() })
		createOwner(t, st.s, "root")
		createUser(t, st.s, "carol", access.RoleUser, testPassword)
		carol := mustUser(t, store, "carol")
		carol.OIDC = access.OIDCIdentity{Issuer: idp.Issuer(), Subject: "carol"}
		if err := store.UpdateUser(t.Context(), carol); err != nil {
			t.Fatal(err)
		}
		signIn(t, st.s, "carol")
		key, err := st.s.CreateKey(t.Context(), "carol", "ci", []string{scopeRead})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.s.TemporaryPassword(t.Context(), "carol"); !errors.Is(err, ErrNoRecoveryMethod) || !strings.Contains(err.Error(), "config.yaml") {
			t.Errorf("TemporaryPassword(carol) = %v, want ErrNoRecoveryMethod naming config.yaml", err)
		}
		untouched(t, store, carol, 1)
		if bearer(t, st.s, access.NewSecret(key.Secret)).User == nil {
			t.Error("carol's key no longer authenticates after the refusal")
		}
		// The file repaired with single sign-on on: SSOForLinked keeps her
		// on it, and the issue stays refused.
		e.set(func(e *env) { e.authOK, e.auth = true, oidcSection(t, idp, siteCallback, nil) })
		if _, err := st.s.TemporaryPassword(t.Context(), "carol"); !errors.Is(err, account.ErrSSOLinked) {
			t.Errorf("TemporaryPassword(carol) after the repair = %v, want account.ErrSSOLinked", err)
		}
		untouched(t, store, carol, 1)
	})
	t.Run("a disabled account", func(t *testing.T) {
		s, store, _ := eventService(t, newEnv())
		createOwner(t, s, "root")
		createUser(t, s, "alice", access.RoleUser, testPassword)
		alice := mustUser(t, store.MemStore, "alice")
		alice.Enabled = false
		if err := store.UpdateUser(t.Context(), alice); err != nil {
			t.Fatal(err)
		}
		_, err := s.TemporaryPassword(t.Context(), "alice")
		if pe, ok := errors.AsType[*account.PolicyError](err); !ok || pe.Reason != reasonTargetDisabled {
			t.Errorf("TemporaryPassword(disabled alice) = %v, want a policy refusal %s", err, reasonTargetDisabled)
		}
		untouched(t, store, alice, 0)
	})
	t.Run("a dormant user while the provider is unavailable, then available", func(t *testing.T) {
		idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com"})
		disc := &discovery{next: idp.Client().Transport}
		disc.set(true)
		e := newEnv()
		e.auth = oidcSection(t, idp, siteCallback, linkOnly)
		store := accesstest.NewMemStore()
		st := newSite(t, e, store, func(d *Deps) { d.OIDC = &http.Client{Transport: disc, Timeout: 5 * time.Second} })
		clock := &fakeClock{at: time.Unix(1_000_000, 0)}
		st.s.oidc.now = clock.now
		createOwner(t, st.s, "root")
		alice := createUser(t, st.s, "alice", access.RoleUser, testPassword)
		if err := store.SetSSOMode(t.Context(), account.SSOOnly); err != nil {
			t.Fatal(err)
		}
		if _, err := st.s.TemporaryPassword(t.Context(), "alice"); !errors.Is(err, ErrNoRecoveryMethod) {
			t.Errorf("TemporaryPassword(alice) with discovery failing = %v, want ErrNoRecoveryMethod", err)
		}
		untouched(t, store, alice, 0)
		disc.set(false)
		clock.advance(oidcRetry)
		if issued, err := st.s.TemporaryPassword(t.Context(), "alice"); err != nil || !issued.Dormant {
			t.Errorf("TemporaryPassword(alice) once discovery answers = %+v, %v; want a dormant issue", issued, err)
		}
	})
	t.Run("a disabled account with password sign-in off and no passkey origin", func(t *testing.T) {
		e := newEnv()
		e.auth = parsed(t, map[string]any{keyPasswordLogin: "false"})
		s, store, _ := eventService(t, e)
		createOwner(t, s, "root")
		createUser(t, s, "alice", access.RoleUser, testPassword)
		if _, err := s.CreateKey(t.Context(), "alice", "ci", []string{scopeRead}); err != nil {
			t.Fatal(err)
		}
		alice := mustUser(t, store.MemStore, "alice")
		alice.Enabled = false
		if err := store.UpdateUser(t.Context(), alice); err != nil {
			t.Fatal(err)
		}
		_, err := s.TemporaryPassword(t.Context(), "alice")
		if pe, ok := errors.AsType[*account.PolicyError](err); !ok || pe.Reason != reasonTargetDisabled {
			t.Errorf("TemporaryPassword(disabled alice) = %v, want a policy refusal %s, not a remedy", err, reasonTargetDisabled)
		}
		untouched(t, store, alice, 0)
		if keys, err := store.ListAPIKeysByUserID(t.Context(), alice.ID); err != nil || len(keys) != 1 {
			t.Errorf("alice's keys after the refusal = %d, %v; want the one kept", len(keys), err)
		}
	})
	t.Run("a dormant user while a cached provider's identity provider is down", func(t *testing.T) {
		idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com"})
		disc := &discovery{next: idp.Client().Transport}
		e := newEnv()
		e.auth = oidcSection(t, idp, siteCallback, linkOnly)
		store := accesstest.NewMemStore()
		st := newSite(t, e, store, func(d *Deps) { d.OIDC = &http.Client{Transport: disc, Timeout: 5 * time.Second} })
		clock := &fakeClock{at: time.Unix(1_000_000, 0)}
		st.s.oidc.now = clock.now
		createOwner(t, st.s, "root")
		alice := createUser(t, st.s, "alice", access.RoleUser, testPassword)
		signIn(t, st.s, "alice")
		key, err := st.s.CreateKey(t.Context(), "alice", "ci", []string{scopeRead})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.SetSSOMode(t.Context(), account.SSOOnly); err != nil {
			t.Fatal(err)
		}
		if st.s.currentOIDC(t.Context()) == nil {
			t.Fatal("no provider cached while discovery answers")
		}
		disc.set(true)
		if _, err := st.s.TemporaryPassword(t.Context(), "alice"); !errors.Is(err, ErrNoRecoveryMethod) {
			t.Errorf("TemporaryPassword(alice) with the cached provider's IdP down = %v, want ErrNoRecoveryMethod", err)
		}
		untouched(t, store, alice, 1)
		if bearer(t, st.s, access.NewSecret(key.Secret)).User == nil {
			t.Error("alice's key no longer authenticates after the refusal")
		}
		disc.set(false)
		clock.advance(oidcRetry)
		if issued, err := st.s.TemporaryPassword(t.Context(), "alice"); err != nil || !issued.Dormant {
			t.Errorf("TemporaryPassword(alice) once the IdP answers = %+v, %v; want a dormant issue", issued, err)
		}
	})
	t.Run("a dormant user while auto-provisioning is on links through the recovery start", func(t *testing.T) {
		idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com", Groups: []string{"media"}})
		e := newEnv()
		e.auth = oidcSection(t, idp, siteCallback, nil)
		store := accesstest.NewMemStore()
		st := newSite(t, e, store, func(d *Deps) { d.OIDC = idp.Client() })
		createOwner(t, st.s, "root")
		alice := createUser(t, st.s, "alice", access.RoleUser, testPassword)
		signIn(t, st.s, "alice")
		if err := store.SetSSOMode(t.Context(), account.SSOOnly); err != nil {
			t.Fatal(err)
		}
		issued, err := st.s.TemporaryPassword(t.Context(), "alice")
		if err != nil || !issued.Dormant {
			t.Fatalf("TemporaryPassword(alice) with auto-provisioning on = %+v, %v; want a dormant issue", issued, err)
		}
		b := newBrowser(t, siteOrigin, "192.0.2.60")
		w := b.call(t, st, "authOIDCStartRecover", nil)
		cb := b.send(st, http.MethodGet, authorize(t, idp, flowURL(t, w.Result(), w.Body.Bytes())), "")
		if n, err := store.UserCount(t.Context()); hasSession(b) || err != nil || n != 2 {
			t.Fatalf("the recovery callback = %d %q, session %v, users %d, %v; want a pending link, no one signed in or created", cb.Code, cb.Header().Get("Location"), hasSession(b), n, err)
		}
		linkReq := accesshttp.PendingLinkByAdminRequest{Attempt: b.attempt(t, st), Username: "alice", TemporaryPassword: issued.Secret}
		if w := b.call(t, st, "authOIDCLinkByAdmin", linkReq); w.Code != http.StatusOK {
			t.Fatalf("the admin link after the recovery callback = %d %s, want 200: the recovery start forces a fresh proof", w.Code, w.Body)
		}
		u, ok, err := store.UserByOIDC(t.Context(), access.OIDCIdentity{Issuer: idp.Issuer(), Subject: accesstest.DefaultIdPSubject})
		if err != nil || !ok || u.ID != alice.ID {
			t.Errorf("the link is stored on %+v, %v, %v; want alice's account, ID %d", u, ok, err, alice.ID)
		}
		if n, err := store.UserCount(t.Context()); err != nil || n != 2 {
			t.Errorf("users = %d, %v; want root and alice alone", n, err)
		}
	})
	t.Run("a linked user while the file is repaired mid-recovery and discovery fails", func(t *testing.T) {
		idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com"})
		disc := &discovery{next: idp.Client().Transport}
		disc.set(true)
		e := newEnv()
		e.authOK = false
		store := accesstest.NewMemStore()
		var armed atomic.Bool
		entered, release := make(chan struct{}), make(chan struct{})
		st := newSite(t, e, store, func(d *Deps) {
			d.OIDC = &http.Client{Transport: disc, Timeout: 5 * time.Second}
			config := d.Config
			d.Config = func() (Config, bool) {
				c, ok := config()
				if armed.CompareAndSwap(true, false) {
					close(entered)
					<-release
				}
				return c, ok
			}
		})
		createOwner(t, st.s, "root")
		createUser(t, st.s, "carol", access.RoleUser, testPassword)
		carol := mustUser(t, store, "carol")
		carol.OIDC = access.OIDCIdentity{Issuer: idp.Issuer(), Subject: "carol"}
		if err := store.UpdateUser(t.Context(), carol); err != nil {
			t.Fatal(err)
		}
		signIn(t, st.s, "carol")
		key, err := st.s.CreateKey(t.Context(), "carol", "ci", []string{scopeRead})
		if err != nil {
			t.Fatal(err)
		}
		armed.Store(true)
		done := make(chan error, 1)
		go func() {
			_, err := st.s.TemporaryPassword(t.Context(), "carol")
			done <- err
		}()
		releaseOnce := sync.OnceFunc(func() { close(release) })
		t.Cleanup(releaseOnce)
		select {
		case <-entered:
		case err := <-done:
			t.Fatalf("TemporaryPassword(carol) = %v before its settings were read", err)
		case <-time.After(10 * time.Second):
			t.Fatal("TemporaryPassword(carol) never read its settings")
		}
		// enable-password-login repairs the file with single sign-on on,
		// between the recovery's settings read and its issue.
		e.set(func(e *env) {
			e.authOK, e.auth = true, oidcSection(t, idp, siteCallback, map[string]any{keyPasswordLogin: yes})
		})
		releaseOnce()
		if err := <-done; !errors.Is(err, ErrNoRecoveryMethod) {
			t.Errorf("TemporaryPassword(carol) across the repair = %v, want ErrNoRecoveryMethod", err)
		}
		untouched(t, store, carol, 1)
		if bearer(t, st.s, access.NewSecret(key.Secret)).User == nil {
			t.Error("carol's key no longer authenticates after the refusal")
		}
	})
}

// TestSetupTokenWithUsersResolvesNoProvider pins SetupToken's refusal with
// a user stored coming before access resolves the OIDC provider, whose
// first resolution stores the SSO mode.
func TestSetupTokenWithUsersResolvesNoProvider(t *testing.T) {
	idp := accesstest.NewIdP(t, accesstest.IdPOptions{URL: "https://idp.example.com"})
	disc := &discovery{next: idp.Client().Transport}
	e := newEnv()
	e.auth = oidcSection(t, idp, siteCallback, nil)
	store := accesstest.NewMemStore()
	st := newSite(t, e, store, func(d *Deps) { d.OIDC = &http.Client{Transport: disc, Timeout: 5 * time.Second} })
	createOwner(t, st.s, "root")
	if _, err := st.s.SetupToken(t.Context()); !errors.Is(err, account.ErrSetupComplete) {
		t.Errorf("SetupToken with a user = %v, want ErrSetupComplete", err)
	}
	if _, set, err := st.s.account.SSO(t.Context()); err != nil || set {
		t.Errorf("SSO mode stored after the refusal: %v, %v; want none", set, err)
	}
	if n := disc.count(); n != 0 {
		t.Errorf("the refusal made %d discovery requests, want none", n)
	}
}

func TestSetupTokenRefusedWithUsers(t *testing.T) {
	s, _, events := eventService(t, newEnv())
	tok, err := s.SetupToken(t.Context())
	if err != nil || tok == "" {
		t.Fatalf("SetupToken with no user = %q, %v", tok, err)
	}
	actedAsSocket(t, events(), account.EventSetupTokenIssued)
	createUser(t, s, "alice", access.RoleAdmin, testPassword)
	if _, err := s.SetupToken(t.Context()); !errors.Is(err, account.ErrSetupComplete) {
		t.Errorf("SetupToken with a user: %v, want ErrSetupComplete", err)
	}
}

func TestWithPasswordLogin(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"no auth section", "server:\n  log_level: info\n", "server:\n    log_level: info\nauth:\n    password_login: true\n"},
		{"auth without the key", "auth:\n  oidc_enabled: true\n", "auth:\n    oidc_enabled: true\n    password_login: true\n"},
		{"the key off", "auth:\n  password_login: false\n  oidc_enabled: true\n", "auth:\n    password_login: true\n    oidc_enabled: true\n"},
		{"the key unchanged-tagged", "auth:\n  password_login: !unchanged\n", "auth:\n    password_login: true\n"},
		{"auth not a mapping", "auth: [1]\n", "auth: [1]\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var doc yaml.Node
			if err := yaml.Unmarshal([]byte(c.in), &doc); err != nil {
				t.Fatal(err)
			}
			out, err := yaml.Marshal(WithPasswordLogin(doc.Content[0]))
			if err != nil {
				t.Fatal(err)
			}
			if string(out) != c.want {
				t.Errorf("got\n%s\nwant\n%s", out, c.want)
			}
		})
	}
}

// TestCreateUserOnEmptyStoreMakesTheOwner pins create-user on an empty real
// store: a regular first account is refused, since the next start would
// find users and no admin, and a first admin is the owner at once and after
// the store reopens.
func TestCreateUserOnEmptyStoreMakesTheOwner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accounts.bolt")
	start := func() (*Service, *accountdb.Store) {
		t.Helper()
		st, err := accountdb.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		d := newEnv().deps()
		d.Store = st.Accounts()
		s, err := New(t.Context(), d)
		if err != nil {
			_ = st.Close()
			t.Fatalf("New: %v", err)
		}
		return s, st
	}
	owner := func(st *accountdb.Store) bool {
		t.Helper()
		u, ok, err := st.Accounts().UserByUsername(t.Context(), "alice")
		if err != nil || !ok {
			t.Fatalf("alice not stored: %v", err)
		}
		return u.Owner
	}
	s, st := start()
	if _, err := s.CreateUser(t.Context(), "bob", "user"); !errors.Is(err, account.ErrPolicyRefused) {
		t.Errorf("a regular first account: %v, want a policy refusal", err)
	}
	if n, err := st.Accounts().UserCount(t.Context()); err != nil || n != 0 {
		t.Errorf("users after the refusal = %d, %v; want none", n, err)
	}
	if issued, err := s.CreateUser(t.Context(), "alice", "admin"); err != nil || !issued.Owner {
		t.Fatalf("CreateUser(alice) = %+v, %v; want an owner's issue", issued, err)
	}
	if !owner(st) {
		t.Error("the first admin is not the owner")
	}
	if issued, err := s.CreateUser(t.Context(), "bob", "user"); err != nil || issued.Owner {
		t.Errorf("a regular account beside the owner = %+v, %v; want a regular issue", issued, err)
	}
	if issued, err := s.TemporaryPassword(t.Context(), "alice"); err != nil || !issued.Owner {
		t.Errorf("TemporaryPassword(alice) = %+v, %v; want an owner's issue", issued, err)
	}
	if err := s.shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	s, st = start()
	t.Cleanup(func() { _ = s.shutdown(context.Background()); _ = st.Close() })
	if !owner(st) {
		t.Error("the first admin is not the owner after the store reopens")
	}
}

// errOwnerCommit is ownerFault's injected failure.
var errOwnerCommit = errors.New("disk full")

// ownerFault is a store whose Update hands access the real transaction and
// fails, before commit, any Update that left an owner stored, so the owner
// flag access set is rolled back.
type ownerFault struct{ *accountdb.AccountStore }

func (s ownerFault) Update(ctx context.Context, fn func(account.Tx) error) error {
	return s.AccountStore.Update(ctx, func(tx account.Tx) error {
		if err := fn(tx); err != nil {
			return err
		}
		users, err := tx.ListUsers(ctx)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(users, isOwner) {
			return errOwnerCommit
		}
		return nil
	})
}

// TestCreateUserFirstOwnerOnRealStore pins the policy's first-owner rules
// on a real store: with password sign-in off or the auth section unparsed
// the first admin is refused before any write, so a retry is not
// username_taken; a second admin while the first is being marked is
// refused, and the first owns the flag; an admin left unmarked by a failed
// owner commit refuses other admins until the next start marks it, and a
// new temporary password keeps it the one the start marks; beside an owner
// a creation is access's one call.
func TestCreateUserFirstOwnerOnRealStore(t *testing.T) {
	open := func(t *testing.T) *accountdb.Store {
		t.Helper()
		st, err := accountdb.Open(filepath.Join(t.TempDir(), "accounts.bolt"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		return st
	}
	start := func(t *testing.T, e *env, store account.Store) *Service {
		t.Helper()
		d := e.deps()
		s, err := compose(t.Context(), &d, store)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.shutdown(context.Background()) })
		return s
	}
	refusedFor := func(t *testing.T, err error, reason string) {
		t.Helper()
		if pe, ok := errors.AsType[*account.PolicyError](err); !ok || pe.Reason != reason {
			t.Errorf("CreateUser = %v, want a policy refusal %s", err, reason)
		}
	}
	t.Run("password sign-in off refuses the first admin before writing", func(t *testing.T) {
		st := open(t)
		e := newEnv()
		e.auth = parsed(t, map[string]any{keyPasswordLogin: "false"})
		s := start(t, e, st.Accounts())
		if _, err := s.CreateUser(t.Context(), "alice", "admin"); !errors.Is(err, ErrNoRecoveryMethod) {
			t.Errorf("CreateUser with no sign-in to spend its password = %v, want ErrNoRecoveryMethod", err)
		}
		e.set(func(e *env) {
			e.auth = parsed(t, map[string]any{keyPasswordLogin: "false", keyPasskeyOrigins: []string{"https://nas.example"}})
		})
		refusedFor(t, errOf(s.CreateUser(t.Context(), "alice", "admin")), reasonFirstOwnerPassword)
		if n, err := st.Accounts().UserCount(t.Context()); err != nil || n != 0 {
			t.Errorf("users after the refusals = %d, %v; want none", n, err)
		}
		e.set(func(e *env) { e.auth = parsed(t, map[string]any{keyPasswordLogin: "true"}) })
		if _, err := s.CreateUser(t.Context(), "alice", "admin"); err != nil {
			t.Fatalf("the retry with password sign-in on: %v", err)
		}
		if u, _, err := st.Accounts().UserByUsername(t.Context(), "alice"); err != nil || u == nil || !u.Owner {
			t.Errorf("alice = %+v, %v; want the owner", u, err)
		}
	})
	t.Run("an auth section that failed to load refuses the first admin before writing", func(t *testing.T) {
		st := open(t)
		// A run with password sign-in off left its record; this boot's
		// auth section fails, so the policy would read the fallback (on).
		off := parsed(t, map[string]any{keyPasswordLogin: "false", keyPasskeyOrigins: []string{"https://nas.example"}})
		activate := func(c Config) {
			t.Helper()
			if err := st.Activate(t.Context(), MethodRecord(c), func(context.Context, account.Tx, accountdb.AuthMethodState, bool, accountdb.AuthMethodState) error {
				return nil
			}, func(context.Context) error { return nil }); err != nil {
				t.Fatal(err)
			}
		}
		activate(off)
		e := newEnv()
		e.authOK = false
		s := start(t, e, st.Accounts())
		refusedFor(t, errOf(s.CreateUser(t.Context(), "alice", "admin")), reasonFirstOwnerSettings)
		if n, err := st.Accounts().UserCount(t.Context()); err != nil || n != 0 {
			t.Errorf("users after the refusal = %d, %v; want none", n, err)
		}
		e.set(func(e *env) { e.authOK, e.auth = true, off })
		refusedFor(t, errOf(s.CreateUser(t.Context(), "alice", "admin")), reasonFirstOwnerPassword)
		on := parsed(t, map[string]any{keyPasswordLogin: "true"})
		activate(on)
		e.set(func(e *env) { e.auth = on })
		if _, err := s.CreateUser(t.Context(), "alice", "admin"); err != nil {
			t.Fatalf("the retry with password sign-in on: %v", err)
		}
		if u, _, err := st.Accounts().UserByUsername(t.Context(), "alice"); err != nil || u == nil || !u.Owner {
			t.Errorf("alice = %+v, %v; want the owner", u, err)
		}
	})
	t.Run("a first admin being marked refuses a second, then owns the flag", func(t *testing.T) {
		st := open(t)
		store := &holdAfter{AccountStore: st.Accounts(), name: "alice", entered: make(chan struct{}), release: make(chan struct{})}
		s := start(t, newEnv(), store)
		first := make(chan error, 1)
		go func() { first <- errOf(s.CreateUser(t.Context(), "alice", "admin")) }()
		release := sync.OnceFunc(func() { close(store.release) })
		t.Cleanup(release)
		select {
		case <-store.entered:
		case err := <-first:
			t.Fatalf("CreateUser(alice) = %v before her user committed", err)
		case <-time.After(10 * time.Second):
			t.Fatal("CreateUser(alice) never committed her user")
		}
		refusedFor(t, errOf(s.CreateUser(t.Context(), "bob", "admin")), reasonFirstOwnerUnmarked)
		release()
		if err := <-first; err != nil {
			t.Fatalf("CreateUser(alice) = %v", err)
		}
		users, err := st.Accounts().ListUsers(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(users) != 1 || users[0].Username != "alice" || !users[0].Owner {
			t.Errorf("users = %+v; want alice alone, the owner", users)
		}
	})
	t.Run("an admin a failed owner write left refuses others until the next start", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "accounts.bolt")
		st, err := accountdb.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		s := start(t, newEnv(), ownerFault{st.Accounts()})
		if _, err := s.CreateUser(t.Context(), "alice", "admin"); !errors.Is(err, errOwnerCommit) {
			t.Fatalf("CreateUser = %v, want the injected owner commit failure", err)
		}
		if u, _, err := st.Accounts().UserByUsername(t.Context(), "alice"); err != nil || u == nil || u.Owner {
			t.Fatalf("alice after the failed owner commit = %+v, %v; want her stored, not the owner", u, err)
		}
		refusedFor(t, errOf(s.CreateUser(t.Context(), "bob", "admin")), reasonFirstOwnerUnmarked)
		issued, err := s.TemporaryPassword(t.Context(), "alice")
		if err != nil {
			t.Fatalf("TemporaryPassword(alice) while unmarked = %v, want a new one", err)
		}
		if err := s.shutdown(context.Background()); err != nil {
			t.Fatal(err)
		}
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		if st, err = accountdb.Open(path); err != nil {
			t.Fatal(err)
		}
		s = start(t, newEnv(), st.Accounts())
		if u, _, err := st.Accounts().UserByUsername(t.Context(), "alice"); err != nil || u == nil || !u.Owner {
			t.Errorf("alice after the next start = %+v, %v; want the owner", u, err)
		}
		if _, err := s.CreateUser(t.Context(), "bob", "admin"); err != nil {
			t.Errorf("an admin beside the owner: %v", err)
		}
		got, err := s.account.PasswordLogin(t.Context(), clientAt("127.0.0.1"), account.Credentials{Username: "alice", Password: access.NewSecret(issued.Secret)})
		if err != nil || got.Pending == nil || got.Pending.Next != account.NextSetCredential {
			t.Errorf("the owner's temporary password after the next start = %+v, %v; want a pending sign-in that sets a credential", got, err)
		}
	})
	t.Run("an admin created as an owner commits beside it reads nothing after", func(t *testing.T) {
		st := open(t)
		store := &ownerArrives{AccountStore: st.Accounts()}
		s := start(t, newEnv(), store)
		store.arrive = func() { createOwner(t, s, "alice") }
		if _, err := s.CreateUser(t.Context(), "bob", "admin"); err != nil {
			t.Errorf("CreateUser(bob) beside alice's promotion = %v, want the one CreateUser's result", err)
		}
		if u := mustUserIn(t, st, "bob"); u.Owner {
			t.Error("bob took the owner flag beside alice")
		}
		if u := mustUserIn(t, st, "alice"); !u.Owner {
			t.Error("alice lost the owner flag")
		}
	})
	t.Run("beside an owner a creation reads the users once, before access creates it", func(t *testing.T) {
		st := open(t)
		store := &listAfter{AccountStore: st.Accounts(), name: "carol"}
		s := start(t, newEnv(), store)
		createOwner(t, s, "root")
		if _, err := s.CreateUser(t.Context(), "carol", "admin"); err != nil {
			t.Errorf("CreateUser beside the owner = %v, want the one CreateUser's result", err)
		}
		if u, _, err := st.Accounts().UserByUsername(t.Context(), "carol"); err != nil || u == nil || u.Owner {
			t.Errorf("carol = %+v, %v; want an admin that is no owner", u, err)
		}
	})
}

// mustUserIn reads name from db's accounts.
func mustUserIn(t *testing.T, db *accountdb.Store, name string) *access.User {
	t.Helper()
	u, ok, err := db.Accounts().UserByUsername(t.Context(), name)
	if err != nil || !ok {
		t.Fatalf("%s not stored: %v", name, err)
	}
	return u
}

// holdAfter is a store that, once the Update storing the user name has
// committed, signals entered and waits for release before returning.
type holdAfter struct {
	*accountdb.AccountStore
	entered, release chan struct{}
	name             string
	held             atomic.Bool
}

func (s *holdAfter) Update(ctx context.Context, fn func(account.Tx) error) error {
	if err := s.AccountStore.Update(ctx, fn); err != nil {
		return err
	}
	if _, ok, err := s.UserByUsername(ctx, s.name); err == nil && ok && s.held.CompareAndSwap(false, true) {
		close(s.entered)
		<-s.release
	}
	return nil
}

// listAfter is a store whose ListUsers outside a transaction fails once the
// user name is stored.
type listAfter struct {
	*accountdb.AccountStore
	name string
}

func (s *listAfter) ListUsers(ctx context.Context) ([]access.User, error) {
	if _, ok, err := s.UserByUsername(ctx, s.name); err != nil || ok {
		return nil, errors.New("read failed")
	}
	return s.AccountStore.ListUsers(ctx)
}

// ownerArrives is a store that, before the first Update after arrive is
// set, runs arrive, another caller's owner committing between a creation's
// start and its Update, and whose ListUsers outside a transaction fails
// once an owner is stored.
type ownerArrives struct {
	*accountdb.AccountStore
	arrive func()
	once   sync.Once
}

func (s *ownerArrives) Update(ctx context.Context, fn func(account.Tx) error) error {
	if s.arrive != nil {
		s.once.Do(s.arrive)
	}
	return s.AccountStore.Update(ctx, fn)
}

func (s *ownerArrives) ListUsers(ctx context.Context) ([]access.User, error) {
	users, err := s.AccountStore.ListUsers(ctx)
	if err == nil && slices.ContainsFunc(users, isOwner) {
		return nil, errors.New("read failed")
	}
	return users, err
}

// errOf is a CreateUser's error alone.
func errOf(_ IssuedPassword, err error) error { return err }
