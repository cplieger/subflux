package accounts

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/access/accesshttp"
	"github.com/cplieger/access/accesstest"
	"github.com/cplieger/access/account"
	"github.com/cplieger/access/ratelimit"
	"github.com/cplieger/go/slogx/capture"
	"github.com/cplieger/subflux/internal/clientaddr"
	"github.com/cplieger/subflux/internal/statedb"
)

const testPassword = "correct horse battery staple 42"

// env is the settings a test service reads through its Deps getters.
type env struct {
	auth       Config
	trusted    []netip.Prefix
	forwarders []netip.Addr
	mu         sync.Mutex
	authOK     bool
	serverOK   bool
}

func newEnv() *env { return &env{authOK: true, serverOK: true} }

func (e *env) set(f func(*env)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	f(e)
}

type droppedCount struct{ n atomic.Int64 }

func (d *droppedCount) IncAuthEventsDropped() { d.n.Add(1) }

// deps is a complete Deps over e, Store left nil.
func (e *env) deps() Deps {
	return Deps{
		Secrets: statedb.AuthSecrets{FailureKey: [32]byte{1}, DeviceKey: [32]byte{2}},
		Config: func() (Config, bool) {
			e.mu.Lock()
			defer e.mu.Unlock()
			return e.auth, e.authOK
		},
		ServerParsed: func() bool {
			e.mu.Lock()
			defer e.mu.Unlock()
			return e.serverOK
		},
		Resolver: func() clientaddr.Resolver {
			e.mu.Lock()
			defer e.mu.Unlock()
			return clientaddr.New(e.trusted)
		},
		Forwarder: func(a netip.Addr) bool {
			e.mu.Lock()
			defer e.mu.Unlock()
			return slices.Contains(e.forwarders, a)
		},
		Boot:    func() Config { return Config{} },
		Metrics: &droppedCount{},
		Breach:  &http.Client{Timeout: time.Second},
		OIDC:    &http.Client{Timeout: time.Second},
		Logger:  slog.New(slog.DiscardHandler),
	}
}

// memService composes a service over a fresh MemStore, shut down at cleanup.
func memService(t *testing.T, e *env) (*Service, *accesstest.MemStore) {
	t.Helper()
	store := accesstest.NewMemStore()
	d := e.deps()
	s, err := compose(t.Context(), &d, store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.shutdown(context.Background()) })
	return s, store
}

// openStore opens a state store in a temporary directory, closed at cleanup.
func openStore(t *testing.T) *statedb.Store {
	t.Helper()
	st, err := statedb.Open(filepath.Join(t.TempDir(), "subflux.bolt"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// storeService builds a service through New over a fresh state store.
func storeService(t *testing.T, e *env) (*Service, *statedb.Store) {
	t.Helper()
	st := openStore(t)
	d := e.deps()
	d.Store = st.Accounts()
	s, err := New(t.Context(), d)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.shutdown(context.Background()) })
	return s, st
}

// createUser creates name through access, then stores password's hash on
// it, since access creates an account with no sign-in method.
func createUser(t *testing.T, s *Service, name string, role access.Role, password string) *access.User {
	t.Helper()
	u, err := s.account.CreateUser(t.Context(), account.OutOfBand("test"), account.NewUser{Username: name, Role: role})
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	hash, err := s.hasher.Hash(t.Context(), password)
	if err != nil {
		t.Fatal(err)
	}
	u.PasswordHash = access.NewHash(hash)
	if err := s.users.UpdateUser(t.Context(), u); err != nil {
		t.Fatalf("store %s's password: %v", name, err)
	}
	return u
}

// createOwner stores an admin holding testPassword as the owner, as
// account.New marks the first enabled admin at the next start, so a test can
// then create regular accounts. It writes the row itself, so it seeds an
// owner under any settings, password sign-in off included.
func createOwner(t *testing.T, s *Service, name string) *access.User {
	t.Helper()
	hash, err := s.hasher.Hash(t.Context(), testPassword)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	u := &access.User{
		Username: name, PasswordHash: access.NewHash(hash), Role: access.RoleAdmin, Enabled: true, Owner: true,
		WebAuthnHandle: access.GenerateWebAuthnHandle(), CreatedAt: now, UpdatedAt: now,
	}
	if err := s.users.CreateUser(t.Context(), u); err != nil {
		t.Fatalf("store the owner %s: %v", name, err)
	}
	return u
}

// clientAt is a direct client at ip over HTTPS.
func clientAt(ip string) account.Client {
	a := netip.MustParseAddr(ip)
	return account.Client{Peer: a, Via: access.ViaDirect, Secure: true}
}

// signIn signs name in with a password from loopback over HTTPS and answers
// the session's principal.
func signIn(t *testing.T, s *Service, name string) access.Principal {
	t.Helper()
	in, err := s.account.PasswordLogin(t.Context(), clientAt("127.0.0.1"), account.Credentials{Username: name, Password: access.NewSecret(testPassword)})
	if err != nil {
		t.Fatalf("sign in %s: %v", name, err)
	}
	return authenticate(t, s, func(r *http.Request) {
		cookie := s.authn.Cookie()
		r.AddCookie(&http.Cookie{Name: cookie.CookieName(), Value: in.SignedIn.Token.Reveal()})
	})
}

func bearer(t *testing.T, s *Service, key access.Secret) access.Principal {
	t.Helper()
	return authenticate(t, s, func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+key.Reveal()) })
}

func authenticate(t *testing.T, s *Service, with func(*http.Request)) access.Principal {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "https://127.0.0.1:8374/api/session", nil)
	r.RemoteAddr = "127.0.0.1:40000"
	with(r)
	p, err := s.authn.Authenticate(r)
	if err != nil {
		t.Fatalf("authenticate: %v", err)
	}
	return p
}

// failureCounting counts every failure record written, inside an Update or
// not.
type failureCounting struct {
	*accesstest.MemStore
	puts *atomic.Int64
}

func (s failureCounting) PutAuthFailure(ctx context.Context, f account.FailureCount) error {
	s.puts.Add(1)
	return s.MemStore.PutAuthFailure(ctx, f)
}

func (s failureCounting) Update(ctx context.Context, fn func(account.Tx) error) error {
	return s.MemStore.Update(ctx, func(tx account.Tx) error { return fn(countingTx{Tx: tx, puts: s.puts}) })
}

type countingTx struct {
	account.Tx
	puts *atomic.Int64
}

func (t countingTx) PutAuthFailure(ctx context.Context, f account.FailureCount) error {
	t.puts.Add(1)
	return t.Tx.PutAuthFailure(ctx, f)
}

func TestSharedHashBudget(t *testing.T) {
	e := newEnv()
	puts := &atomic.Int64{}
	store := failureCounting{MemStore: accesstest.NewMemStore(), puts: puts}
	d := e.deps()
	s, err := compose(t.Context(), &d, store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.shutdown(context.Background()) })
	createUser(t, s, "alice", access.RoleAdmin, testPassword)
	wrong := account.Credentials{Username: "alice", Password: access.NewSecret("not the password at all")}

	if _, err := s.account.PasswordLogin(t.Context(), clientAt("192.0.2.1"), wrong); !errors.Is(err, account.ErrInvalidCredentials) {
		t.Fatalf("a wrong password with the budget free = %v, want ErrInvalidCredentials", err)
	}
	counted := puts.Load()
	if counted == 0 {
		t.Fatal("a wrong password wrote no failure record, so the busy case below proves nothing")
	}

	var permits []*access.HashPermit
	for range 4 {
		p, err := s.hasher.h.Reserve(t.Context())
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		permits = append(permits, p)
	}
	t.Run("password sign-in", func(t *testing.T) {
		if _, err := s.account.PasswordLogin(t.Context(), clientAt("192.0.2.1"), wrong); !errors.Is(err, access.ErrHashBusy) {
			t.Errorf("sign-in with every permit held = %v, want ErrHashBusy", err)
		}
		if got := puts.Load(); got != counted {
			t.Errorf("failure records written = %d, want %d: a busy sign-in counted a failure", got, counted)
		}
	})
	t.Run("funnel hasher", func(t *testing.T) {
		if _, err := s.Hasher().Verify(t.Context(), "$argon2id$v=19$m=19456,t=2,p=1$c2FsdHNhbHQ$aGFzaGhhc2hoYXNo", "x"); !errors.Is(err, access.ErrHashBusy) {
			t.Errorf("Hasher().Verify with every permit held = %v, want ErrHashBusy", err)
		}
	})
	for _, p := range permits {
		p.Release()
	}
}

func TestHasherRoundTrip(t *testing.T) {
	s, _ := memService(t, newEnv())
	h := s.Hasher()
	fp, err := h.Hash(t.Context(), "api-key-1")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := h.Verify(t.Context(), fp, "api-key-1"); err != nil || !ok {
		t.Errorf("Verify(own fingerprint) = %v, %v; want true", ok, err)
	}
	if ok, err := h.Verify(t.Context(), fp, "api-key-2"); err != nil || ok {
		t.Errorf("Verify(another credential) = %v, %v; want false", ok, err)
	}
}

type ctxKey struct{}

func TestLongLivedAuthContextsDetached(t *testing.T) {
	var limiterCtx, accountCtx context.Context
	swap(t, &newLimiter, func(ctx context.Context, c ratelimit.Config) (*ratelimit.Limiter, error) {
		limiterCtx = ctx
		return ratelimit.New(ctx, c)
	})
	swap(t, &newAccount, func(ctx context.Context, c account.Config) (*account.Service, error) {
		accountCtx = ctx
		return account.New(ctx, c)
	})
	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), ctxKey{}, "boot"))
	defer cancel()
	d := newEnv().deps()
	s, err := compose(ctx, &d, accesstest.NewMemStore())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.shutdown(context.Background()) })
	for name, c := range map[string]context.Context{"ratelimit.New": limiterCtx, "account.New": accountCtx} {
		if c == nil {
			t.Errorf("%s was not called through its seam", name)
			continue
		}
		if c.Done() != nil {
			t.Errorf("%s got a cancellable context: SIGTERM would stop it before Shutdown", name)
		}
		if c.Value(ctxKey{}) != "boot" {
			t.Errorf("%s's context lost New's values", name)
		}
	}
}

func swap[T any](t *testing.T, v *T, to T) {
	t.Helper()
	old := *v
	*v = to
	t.Cleanup(func() { *v = old })
}

func TestServiceOutlivesBootContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		store := accesstest.NewMemStore()
		d := newEnv().deps()
		s, err := compose(ctx, &d, store)
		if err != nil {
			t.Fatal(err)
		}
		cancel()
		u := createUser(t, s, "alice", access.RoleAdmin, testPassword)
		if _, err := s.account.PasswordLogin(context.Background(), clientAt("192.0.2.9"), account.Credentials{Username: "alice", Password: access.NewSecret(testPassword)}); err != nil {
			t.Fatalf("sign-in: %v", err)
		}
		wrong := account.Credentials{Username: "alice", Password: access.NewSecret("not the password at all")}
		for i := range 10 {
			if _, err := s.account.PasswordLogin(context.Background(), clientAt("192.0.2.1"), wrong); !errors.Is(err, account.ErrInvalidCredentials) {
				t.Fatalf("wrong password %d = %v, want a failed sign-in", i+1, err)
			}
		}
		var refused *ratelimit.RefusedError
		if _, err := s.account.PasswordLogin(context.Background(), clientAt("192.0.2.1"), wrong); !errors.As(err, &refused) {
			t.Errorf("the eleventh wrong password = %v, want the limiter's refusal", err)
		}

		done := make(chan error, 1)
		runCtx, stop := context.WithCancel(context.Background())
		go func() { done <- s.Run(runCtx) }()
		time.Sleep(24*time.Hour + 10*time.Minute)
		synctest.Wait()
		if sessions, err := store.SessionsByUserID(context.Background(), u.ID); err != nil || len(sessions) != 0 {
			t.Errorf("sessions after the idle timeout = %d, %v; want the sweep to have removed them", len(sessions), err)
		}
		stop()
		if err := <-done; err != nil {
			t.Errorf("Run = %v", err)
		}
	})
}

func TestSetupTokenRequired(t *testing.T) {
	e := newEnv()
	s, _ := memService(t, e)
	required := s.rules().SetupTokenRequired
	ask := func(peer, host, xff string) bool {
		r := httptest.NewRequest(http.MethodPost, "http://"+host+"/api/auth/setup", nil)
		r.Host, r.RemoteAddr = host, netip.AddrPortFrom(netip.MustParseAddr(peer), 40000).String()
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		return required(r.Context(), account.Client{Host: r.Host, ClientAddr: s.clientAddr(r)})
	}
	listed := []netip.Prefix{netip.MustParsePrefix("192.168.1.2/32"), netip.MustParsePrefix("192.168.1.3/32")}
	cases := []struct {
		name, peer, host, xff string
		trusted               []netip.Prefix
		forwarders            []netip.Addr
		serverFailed          bool
		want                  bool
	}{
		{name: "loopback at an IP literal", peer: "127.0.0.1", host: "127.0.0.1:8374"},
		{name: "loopback at the IPv6 loopback", peer: "::1", host: "[::1]"},
		{name: "private at its own address", peer: "192.168.1.10", host: "192.168.1.5"},
		{name: "loopback at localhost", peer: "127.0.0.1", host: "localhost:8374"},
		// A host name can arrive through a proxy that forwards no client
		// address, so only an IP literal or localhost sets up with no token.
		{name: "private at a host name", peer: "192.168.1.10", host: "nas.lan:8374", want: true},
		{name: "public at an IP literal", peer: "203.0.113.9", host: "127.0.0.1:8374", want: true},
		{name: "public at a host name", peer: "203.0.113.9", host: "nas.lan", want: true},
		{name: "loopback while the server section failed", peer: "127.0.0.1", host: "127.0.0.1:8374", serverFailed: true, want: true},
		{name: "a listed proxy forwarding a private client", peer: "192.168.1.2", host: "192.168.1.5", xff: "192.168.1.10", trusted: listed, want: true},
		{name: "a listed proxy forwarding a loopback client", peer: "192.168.1.2", host: "127.0.0.1:8374", xff: "127.0.0.1", trusted: listed, want: true},
		{name: "a direct private peer that is a host forwarder", peer: "172.17.0.1", host: "127.0.0.1:8374", forwarders: []netip.Addr{netip.MustParseAddr("172.17.0.1")}, want: true},
		{name: "a direct private peer beside a host forwarder", peer: "172.17.0.5", host: "127.0.0.1:8374", forwarders: []netip.Addr{netip.MustParseAddr("172.17.0.1")}},
		{name: "a listed proxy forwarding no client", peer: "192.168.1.2", host: "192.168.1.5", trusted: listed, want: true},
		{name: "a listed proxy forwarding only listed hops", peer: "192.168.1.2", host: "192.168.1.5", xff: "192.168.1.3", trusted: listed, want: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e.set(func(e *env) {
				e.trusted, e.forwarders, e.serverOK = c.trusted, c.forwarders, !c.serverFailed
			})
			if got := ask(c.peer, c.host, c.xff); got != c.want {
				t.Errorf("token required = %v, want %v", got, c.want)
			}
		})
	}
}

func TestNewNamesMissingDependency(t *testing.T) {
	st := openStore(t)
	full := func() Deps {
		d := newEnv().deps()
		d.Store = st.Accounts()
		return d
	}
	cases := map[string]func(*Deps){
		"Store":        func(d *Deps) { d.Store = nil },
		"Secrets":      func(d *Deps) { d.Secrets = statedb.AuthSecrets{} },
		"Config":       func(d *Deps) { d.Config = nil },
		"Boot":         func(d *Deps) { d.Boot = nil },
		"ServerParsed": func(d *Deps) { d.ServerParsed = nil },
		"Resolver":     func(d *Deps) { d.Resolver = nil },
		"Forwarder":    func(d *Deps) { d.Forwarder = nil },
		"Metrics":      func(d *Deps) { d.Metrics = nil },
		"Breach":       func(d *Deps) { d.Breach = nil },
		"OIDC":         func(d *Deps) { d.OIDC = nil },
		"Logger":       func(d *Deps) { d.Logger = nil },
	}
	for field, drop := range cases {
		t.Run(field, func(t *testing.T) {
			d := full()
			drop(&d)
			s, err := New(t.Context(), d)
			if err == nil {
				_ = s.shutdown(context.Background())
				t.Fatal("New accepted the missing dependency")
			}
			if !strings.Contains(err.Error(), "Deps."+field) {
				t.Errorf("New = %v, want it to name Deps.%s", err, field)
			}
		})
	}
	t.Run("complete", func(t *testing.T) {
		s, err := New(t.Context(), full())
		if err != nil {
			t.Fatalf("New with every dependency = %v", err)
		}
		_ = s.shutdown(context.Background())
	})
}

func TestKeyPermissionScopes(t *testing.T) {
	s, _ := memService(t, newEnv())
	ctx := t.Context()
	for got, want := range map[string]string{s.account.AdminScope(): scopeAdmin, s.account.ManageUsersScope(): scopeManageUsers, s.account.CreateKeysScope(): scopeCreateKeys} {
		if got != want {
			t.Errorf("composed scope %q, want %q", got, want)
		}
	}
	for _, scope := range []string{scopeAdmin, scopeManageUsers, scopeCreateKeys} {
		if !strings.Contains(strings.Join(s.rules().Scopes, " "), scope) {
			t.Errorf("Rules.Scopes lacks %s", scope)
		}
	}
	root := createOwner(t, s, "root")
	mint := func(scopes ...string) account.CreatedKey {
		k, err := s.account.CreateAPIKey(ctx, account.OutOfBand("test"), root.ID, account.NewKey{Label: strings.Join(scopes, "+"), Scopes: scopes})
		if err != nil {
			t.Fatalf("mint %v: %v", scopes, err)
		}
		return k
	}
	users := mint(scopeManageUsers)
	byUsers := bearer(t, s, users.Plaintext)
	admin := bearer(t, s, mint(scopeAdmin).Plaintext)

	t.Run("manage_users creates a regular user", func(t *testing.T) {
		if _, err := s.account.CreateUser(ctx, account.As(byUsers), account.NewUser{Username: "bob"}); err != nil {
			t.Errorf("CreateUser = %v", err)
		}
	})
	t.Run("manage_users cannot create an admin", func(t *testing.T) {
		_, err := s.account.CreateUser(ctx, account.As(byUsers), account.NewUser{Username: "eve", Role: access.RoleAdmin})
		var pe *account.PolicyError
		if !errors.As(err, &pe) || pe.Reason != account.ReasonAdminTarget {
			t.Errorf("CreateUser(admin) = %v, want the %s refusal", err, account.ReasonAdminTarget)
		}
	})
	t.Run("admin alone mints no key and creates no user", func(t *testing.T) {
		if _, err := s.account.CreateAPIKey(ctx, account.As(admin), root.ID, account.NewKey{Label: "x", Scopes: []string{scopeRead}}); !errors.Is(err, account.ErrScopeRequired) {
			t.Errorf("CreateAPIKey = %v, want ErrScopeRequired", err)
		}
		if _, err := s.account.CreateUser(ctx, account.As(admin), account.NewUser{Username: "carol"}); !errors.Is(err, account.ErrScopeRequired) {
			t.Errorf("CreateUser = %v, want ErrScopeRequired", err)
		}
	})
	t.Run("revoking the key keeps the user it created", func(t *testing.T) {
		if err := s.account.RevokeAPIKey(ctx, signIn(t, s, "root"), users.Key.ID); err != nil {
			t.Fatalf("revoke: %v", err)
		}
		listed, err := s.account.Users(ctx, admin, account.UserFilter{AttributedToKey: users.Key.ID})
		if err != nil {
			t.Fatal(err)
		}
		if len(listed) != 1 || listed[0].User.Username != "bob" {
			t.Errorf("users attributed to the revoked key = %v, want bob alone", listed)
		}
	})
}

func TestBypassReadsBootOnly(t *testing.T) {
	section := func(on bool) Config {
		return parsed(t, map[string]any{keyDisableAuth: map[bool]string{true: yes, false: no}[on]})
	}
	bypassing := func(boot *atomic.Bool, live bool) bool {
		e := newEnv()
		e.auth = section(live)
		d := e.deps()
		d.Boot = func() Config { return section(boot.Load()) }
		s, err := compose(t.Context(), &d, accesstest.NewMemStore())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.shutdown(context.Background()) }()
		boot.Store(!boot.Load())
		r := httptest.NewRequest(http.MethodGet, "https://127.0.0.1/", nil)
		p, err := s.authn.Authenticate(r)
		return err == nil && p.Method == access.MethodBypass
	}
	var off, on atomic.Bool
	on.Store(true)
	if !bypassing(&off, false) {
		t.Error("disable_auth in Boot's section once composed did not bypass with the live section off")
	}
	if bypassing(&on, true) {
		t.Error("disable_auth set only in the live section, or in Boot's before compose, bypassed")
	}
}

// TestSetupLoggedWhenNoUser pins FB18: the first-start line says how to set
// up and carries no token, since a log can leave the host.
func TestSetupLoggedWhenNoUser(t *testing.T) {
	t.Run("no user", func(t *testing.T) {
		logger, rec := capture.New()
		e := newEnv()
		st := openStore(t)
		d := e.deps()
		d.Store, d.Logger = st.Accounts(), logger
		s, err := New(t.Context(), d)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.shutdown(context.Background()) }()
		var found bool
		for _, r := range rec.Records() {
			r.Attrs(func(a slog.Attr) bool {
				if strings.Contains(strings.ToLower(a.Key), "token") {
					t.Errorf("%q logs attribute %s", r.Message, a.Key)
				}
				return true
			})
			if r.Level != slog.LevelWarn || !strings.Contains(r.Message, "`subflux create-user <name> --role admin`") || !strings.Contains(r.Message, "`subflux enable-password-login`") {
				continue
			}
			found = true
			if r.NumAttrs() != 0 {
				t.Errorf("the setup line carries %d attributes, want none", r.NumAttrs())
			}
		}
		if !found {
			t.Errorf("no WARN line names `subflux create-user <name> --role admin` and `subflux enable-password-login`: %v", rec.Records())
		}
		state, err := s.account.State(t.Context(), clientAt("127.0.0.1"))
		if err != nil || !state.SetupRequired {
			t.Errorf("State = %+v, %v; want setup required", state, err)
		}
	})
	t.Run("a user exists", func(t *testing.T) {
		st := openStore(t)
		e := newEnv()
		d := e.deps()
		d.Store = st.Accounts()
		first, err := New(t.Context(), d)
		if err != nil {
			t.Fatal(err)
		}
		createUser(t, first, "alice", access.RoleAdmin, testPassword)
		_ = first.shutdown(context.Background())
		logger, rec := capture.New()
		d.Logger = logger
		s, err := New(t.Context(), d)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.shutdown(context.Background()) }()
		for _, r := range rec.Records() {
			if r.Level == slog.LevelWarn {
				t.Errorf("a WARN line with a user present: %s", r.Message)
			}
		}
	})
}

// named is the cookie name w sets, nil when none.
func named(w *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// TestSessionCookieNeedsTrustedProxy pins the proxied sign-in: through a
// listed TLS proxy it sets the __Host- cookie with Secure, which signs the
// request in and out; through an unlisted one the request reads plain, so
// the sign-in is refused and sets no cookie.
func TestSessionCookieNeedsTrustedProxy(t *testing.T) {
	proxy := netip.MustParsePrefix("172.18.0.2/32")
	proto := http.Header{"X-Forwarded-Proto": {"https"}}
	// The proxy reaches subflux over plain http, whatever the browser used.
	at := func(st *site, name string) string { return "http://nas.example" + st.path(t, name) }
	signIn := func(t *testing.T, trusted []netip.Prefix) (*site, *httptest.ResponseRecorder) {
		t.Helper()
		e := newEnv()
		e.trusted = trusted
		st := newSite(t, e, accesstest.NewMemStore(), nil)
		createOwner(t, st.s, "admin")
		body, err := json.Marshal(accesshttp.LoginRequest{Username: "admin", Password: testPassword})
		if err != nil {
			t.Fatal(err)
		}
		return st, newBrowser(t, "https://nas.example", "172.18.0.2").sendWith(st, http.MethodPost, at(st, routeLoginPassword), string(body), proto)
	}
	t.Run("a listed TLS proxy makes the request secure", func(t *testing.T) {
		st, w := signIn(t, []netip.Prefix{proxy})
		if w.Code != http.StatusOK {
			t.Fatalf("sign-in through the proxy = %d %s", w.Code, w.Body)
		}
		session := named(w, "__Host-sfx_session")
		if session == nil || !session.Secure || session.Value == "" {
			t.Fatalf("sign-in cookies = %+v, want __Host-sfx_session with Secure", w.Result().Cookies())
		}
		r := httptest.NewRequest(http.MethodGet, "http://nas.example/api/session", nil)
		r.RemoteAddr, r.Header = "172.18.0.2:40000", proto.Clone()
		r.AddCookie(&http.Cookie{Name: session.Name, Value: session.Value})
		if _, err := st.s.authn.Authenticate(r); err != nil {
			t.Fatalf("the session does not authenticate through the proxy: %v", err)
		}
		// The browser's jar never sends a secure cookie to the proxy's http
		// address, so the sign-out presents the session itself, from a jar
		// of its own.
		hdr := proto.Clone()
		hdr.Set("Cookie", session.Name+"="+session.Value)
		w = newBrowser(t, "https://nas.example", "172.18.0.2").sendWith(st, http.MethodPost, at(st, "authLogout"), "", hdr)
		if w.Code/100 != 2 {
			t.Fatalf("sign-out through the proxy = %d %s", w.Code, w.Body)
		}
		if cleared := named(w, session.Name); cleared == nil || !cleared.Secure || cleared.MaxAge >= 0 {
			t.Errorf("sign-out cookies = %+v, want %s cleared with Secure", w.Result().Cookies(), session.Name)
		}
		if _, err := st.s.authn.Authenticate(r); err == nil {
			t.Error("the session still authenticates after the sign-out")
		}
	})
	t.Run("an unlisted proxy's X-Forwarded-Proto leaves it plain", func(t *testing.T) {
		_, w := signIn(t, nil)
		if w.Code != http.StatusForbidden || codeOf(t, w) != string(access.CodeHTTPSRequired) {
			t.Errorf("sign-in through an unlisted proxy = %d %s, want 403 %s", w.Code, w.Body, access.CodeHTTPSRequired)
		}
		if cookies := w.Result().Cookies(); len(cookies) != 0 {
			t.Errorf("the refused sign-in set cookies %+v", cookies)
		}
	})
}

// TestInterimSecureNeedsSingleAddressProxy: while port 8374 serves plain
// HTTP, a trusted proxy's X-Forwarded-Proto makes a request HTTPS only when a
// single-address entry lists the proxy. A wider entry still forwards the
// client address, but the request reads plain and its sign-in is refused.
func TestInterimSecureNeedsSingleAddressProxy(t *testing.T) {
	for _, c := range []struct {
		name, entry, proxy, client string
		secure                     bool
	}{
		{"an IPv4 /32 entry", "10.0.0.5/32", "10.0.0.5", "198.51.100.7", true},
		{"an IPv4 /24 entry", "10.0.0.0/24", "10.0.0.5", "198.51.100.7", false},
		{"an IPv6 /128 entry", "fd00::5/128", "fd00::5", "2001:db8::7", true},
		{"an IPv6 /64 entry", "fd00::/64", "fd00::5", "2001:db8::7", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv()
			e.trusted = []netip.Prefix{netip.MustParsePrefix(c.entry)}
			st := newSite(t, e, accesstest.NewMemStore(), nil)
			createOwner(t, st.s, "admin")
			hdr := http.Header{"X-Forwarded-Proto": {"https"}, "X-Forwarded-For": {c.client}}
			r := httptest.NewRequest(http.MethodGet, "http://nas.example/api/session", nil)
			r.RemoteAddr, r.Header = netip.AddrPortFrom(netip.MustParseAddr(c.proxy), 40000).String(), hdr.Clone()
			if got := st.s.clientAddr(r); got.Via != access.ViaProxy || got.Forwarded != netip.MustParseAddr(c.client) || got.Secure != c.secure {
				t.Errorf("client = %+v, want %s forwarded through the proxy with Secure %v", got, c.client, c.secure)
			}
			body, err := json.Marshal(accesshttp.LoginRequest{Username: "admin", Password: testPassword})
			if err != nil {
				t.Fatal(err)
			}
			w := newBrowser(t, "https://nas.example", c.proxy).sendWith(st, http.MethodPost, "http://nas.example"+st.path(t, routeLoginPassword), string(body), hdr)
			switch {
			case c.secure && w.Code != http.StatusOK:
				t.Errorf("sign-in through the proxy = %d %s, want 200", w.Code, w.Body)
			case !c.secure && (w.Code != http.StatusForbidden || codeOf(t, w) != string(access.CodeHTTPSRequired)):
				t.Errorf("sign-in through the proxy = %d %s, want 403 %s", w.Code, w.Body, access.CodeHTTPSRequired)
			}
		})
	}
}
