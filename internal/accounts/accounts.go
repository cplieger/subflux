package accounts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/access/account"
	"github.com/cplieger/access/oidc"
	"github.com/cplieger/access/ratelimit"
	"github.com/cplieger/access/webauthn"
	"github.com/cplieger/subflux/internal/clientaddr"
	"github.com/cplieger/subflux/internal/statedb"
)

// droppedCounter is the one metric accounts writes; *obs.Metrics satisfies
// it.
type droppedCounter interface{ IncAuthEventsDropped() }

// Deps is what New composes over. Every field is required.
type Deps struct {
	Store *statedb.AccountStore
	// Config is the auth section in force; false means it failed to parse,
	// and password sign-in is then refused to every client that is not
	// local.
	Config func() (Config, bool)
	// ServerParsed is false while the server section failed to parse; setup
	// then needs the token from every address.
	ServerParsed func() bool
	// Resolver is the client resolver in force.
	Resolver func() clientaddr.Resolver
	// Forwarder reports whether a direct peer is one of this host's own
	// forwarders (httpserver.ForwarderCheck's IsForwarder); such a peer is
	// never a local client.
	Forwarder func(netip.Addr) bool
	Metrics   droppedCounter
	Breach    *http.Client
	// OIDC is the client for discovery, JWKS and token calls; its Timeout
	// bounds discovery (10 s when zero). The service uses a copy that
	// follows no redirect (noRedirects).
	OIDC   *http.Client
	Logger *slog.Logger
	// Boot is the auth section settings' Boot left in force, the defaults
	// when none was or before it returns: disable_auth's only source, read
	// per request.
	Boot    func() Config
	Secrets statedb.AuthSecrets
}

// Service is subflux's composition of the access library.
type Service struct {
	account  *account.Service
	users    account.UserStore
	limiter  *ratelimit.Limiter
	authn    *access.Authenticator
	hasher   *Hasher
	passkeys *relyingParties
	oidc     *oidcProviders
	audit    *auditSink
	// grant is the provider for the MigrateSSO in flight, taken once by the
	// first resolution after it is stored, which is meant to be
	// MigrateSSO's own.
	grant atomic.Pointer[oidc.Provider]
	deps  Deps
	// migrating is held across the one MigrateSSO call in flight.
	migrating sync.Mutex
	// ready is set once account is assigned. Until then the OIDC getter
	// answers nil, so account.New runs no discovery.
	ready atomic.Bool
	// migrated is set once MigrateSSO has committed, or found a mode
	// stored; until then the OIDC getter answers nil to every operation
	// but the one resolution that takes grant.
	migrated atomic.Bool
}

// setupTokenTTL is how long a setup token SetupToken prints stays valid.
const setupTokenTTL = 24 * time.Hour

// newLimiter and newAccount are the constructors of the two long-lived
// goroutine owners, seams for the test that captures their contexts.
var (
	newLimiter = ratelimit.New
	newAccount = account.New
)

// New builds the hash budget, authenticator, limiter and account service,
// and logs how to create the first account when no user exists. Their
// goroutines run on context.WithoutCancel(ctx), so only Run's shutdown stops them.
func New(ctx context.Context, d Deps) (*Service, error) { //nolint:gocritic // hugeParam: built once at boot
	if err := d.check(); err != nil {
		return nil, err
	}
	s, err := compose(ctx, &d, d.Store)
	if err != nil {
		return nil, err
	}
	if err := s.logSetupNeeded(ctx, d.Store); err != nil {
		return nil, errors.Join(err, s.shutdown(context.WithoutCancel(ctx)))
	}
	return s, nil
}

// check names the first required dependency d lacks.
func (d *Deps) check() error {
	var missing string
	switch {
	case d.Store == nil:
		missing = "Store"
	case d.Secrets.FailureKey == [32]byte{} || d.Secrets.DeviceKey == [32]byte{}:
		missing = "Secrets"
	case d.Config == nil:
		missing = "Config"
	case d.Boot == nil:
		missing = "Boot"
	case d.ServerParsed == nil:
		missing = "ServerParsed"
	case d.Resolver == nil:
		missing = "Resolver"
	case d.Forwarder == nil:
		missing = "Forwarder"
	case d.Metrics == nil:
		missing = "Metrics"
	case d.Breach == nil:
		missing = "Breach"
	case d.OIDC == nil:
		missing = "OIDC"
	case d.Logger == nil:
		missing = "Logger"
	default:
		return nil
	}
	return fmt.Errorf("accounts: New needs Deps.%s", missing)
}

// errOIDCRedirect refuses an identity provider's redirect.
var errOIDCRedirect = errors.New("accounts: the identity provider answered with a redirect, which is not followed; configure its final URL")

// noRedirects is a copy of c that follows no redirect. A 307 or 308 keeps a
// POST and its body, so a followed token call would send the authorization
// code and the client secret to the redirect's host (RFC 9700 section 4.11).
func noRedirects(c *http.Client) *http.Client {
	cp := *c
	cp.CheckRedirect = func(*http.Request, []*http.Request) error { return errOIDCRedirect }
	return &cp
}

// compose is New's wiring over store, every field the library's
// constructors take named here.
func compose(ctx context.Context, d *Deps, store account.Store) (*Service, error) {
	budget, err := access.NewHashBudget(76 << 20)
	if err != nil {
		return nil, err
	}
	h, err := access.NewHasher(access.HasherConfig{Budget: budget})
	if err != nil {
		return nil, err
	}
	s := &Service{
		hasher:   &Hasher{h},
		users:    store,
		passkeys: &relyingParties{logger: d.Logger},
		oidc:     &oidcProviders{flows: access.NewEphemeralSealer(), client: noRedirects(d.OIDC), logger: d.Logger, now: time.Now},
		audit:    newAuditSink(d.Metrics, d.Logger),
		deps:     *d,
	}
	if s.authn, err = access.New(store, access.Config{
		Cookie:           access.CookieConfig{Posture: access.PosturePerRequest, Name: "sfx_session"},
		TimeoutSource:    func() access.SessionTimeouts { return s.config().timeouts() },
		ActivityThrottle: time.Minute,
		ClientAddr:       s.clientAddr,
		Bypass:           func() bool { return BypassEnabled(s.deps.Boot()) },
		Logger:           d.Logger,
	}); err != nil {
		return nil, err
	}
	devices, err := access.NewSealer(d.Secrets.DeviceKey[:])
	if err != nil {
		return nil, err
	}
	detached := context.WithoutCancel(ctx)
	lc := ratelimit.DefaultConfig()
	lc.Devices, lc.Logger = devices, d.Logger
	if s.limiter, err = newLimiter(detached, lc); err != nil {
		return nil, err
	}
	s.account, err = newAccount(detached, account.Config{
		Store:            store,
		Policy:           policy{account.RolePolicy{KeysAdminOnly: true}},
		Authenticator:    s.authn,
		Hasher:           h,
		Limiter:          s.limiter,
		Passkeys:         webauthn.Method(func() *webauthn.RelyingParty { return s.passkeys.get(s.config()) }),
		OIDC:             oidc.Method(func() *oidc.Provider { return s.currentOIDC(detached) }),
		Rules:            s.rules,
		Breach:           d.Breach,
		Logger:           d.Logger,
		FailureKey:       d.Secrets.FailureKey[:],
		AdminScope:       scopeAdmin,
		ManageUsersScope: scopeManageUsers,
		CreateKeysScope:  scopeCreateKeys,
	})
	if err != nil {
		return nil, errors.Join(err, s.limiter.Shutdown(detached))
	}
	s.ready.Store(true)
	return s, nil
}

// currentOIDC is account's OIDC getter: nil before account exists, and
// otherwise the provider in force, admitted only once the stored mode is
// set. The first resolution with a provider runs MigrateSSO(SSOForLinked),
// which keeps a mode already stored, so a linked user signs in only by
// single sign-on. MigrateSSO resolves this getter again, and grant admits
// the provider to one resolution. While MigrateSSO runs, and after it
// fails, every other operation reads single sign-on as unavailable, with
// one exception: an operation that resolves the getter after grant is
// stored and before MigrateSSO's own resolution takes the grant and runs
// with single sign-on under the unset mode, and MigrateSSO, left without
// it, fails. The getter receives no operation context, so it cannot keep
// the grant for MigrateSSO's call; on this build only concurrent
// admin-socket commands reach that window, as no listener mounts Routes.
// A failure logs a WARN and runs again at the next resolution.
func (s *Service) currentOIDC(ctx context.Context) *oidc.Provider {
	if !s.ready.Load() {
		return nil
	}
	p := s.oidc.get(ctx, s.config())
	if p == nil || s.migrated.Load() || s.grant.CompareAndSwap(p, nil) {
		return p
	}
	if !s.migrating.TryLock() {
		return nil
	}
	defer s.migrating.Unlock()
	if s.migrated.Load() {
		return p
	}
	s.grant.Store(p)
	err := s.account.MigrateSSO(ctx, account.SSOForLinked)
	s.grant.Store(nil)
	if err != nil {
		s.deps.Logger.Warn("accounts: setting single sign-on's mode failed; single sign-on stays off until it is set at a later sign-in", "error", err)
		return nil
	}
	s.migrated.Store(true)
	return p
}

// config is the auth section in force, the defaults while it failed.
func (s *Service) config() Config {
	if c, ok := s.deps.Config(); ok {
		return c
	}
	return Config{}
}

// rules is account's Rules getter, read once per operation.
func (s *Service) rules() account.Rules {
	c := s.config()
	return rulesOf(c, s.setupTokenRequired, func() string { return s.passkeys.id(s.config()) })
}

// clientAddr is the address clientaddr.Middleware stored for r, or one from
// the resolver in force off the middleware.
func (s *Service) clientAddr(r *http.Request) access.ClientAddr {
	if a, ok := clientaddr.From(r.Context()); ok {
		return a
	}
	return s.deps.Resolver().Client(r)
}

// logSetupNeeded logs at WARN, when no user exists, how to create the first
// one. It mints no token: a secret never reaches a log, which may leave the
// host. `subflux setup-token` prints one on the admin socket (SetupToken).
func (s *Service) logSetupNeeded(ctx context.Context, users account.UserStore) error {
	n, err := users.UserCount(ctx)
	if err != nil || n > 0 {
		return err
	}
	s.deps.Logger.Warn("accounts: no account exists yet; to set one up, open subflux at its IP address from your network, " +
		"or run `subflux setup-token` and paste the token it prints")
	return nil
}

// Run logs the audit queue until ctx ends, then the events already queued,
// then shuts down the account service and the limiter on
// context.WithoutCancel(ctx); app bounds that by waiting no longer than its
// drain budget.
func (s *Service) Run(ctx context.Context) error {
	s.audit.run(ctx)
	return s.shutdown(context.WithoutCancel(ctx))
}

func (s *Service) shutdown(ctx context.Context) error {
	return errors.Join(s.account.Shutdown(ctx), s.limiter.Shutdown(ctx))
}

// Authenticator resolves a request to its principal.
func (s *Service) Authenticator() *access.Authenticator { return s.authn }

// Hasher is the provider funnel's hasher, sharing the account service's hash
// budget.
func (s *Service) Hasher() *Hasher { return s.hasher }
