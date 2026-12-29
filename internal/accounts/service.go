package accounts

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"sync/atomic"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/access/accessdb"
	"github.com/cplieger/access/account"
	"github.com/cplieger/access/oidc"
	"github.com/cplieger/access/ratelimit"
	"github.com/cplieger/access/webauthn"
	"github.com/cplieger/go/sealed/v2"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/clientaddr"
	"github.com/cplieger/subflux/internal/errtext"
)

// appName is the app in the words of a browser and an authenticator app.
const appName = "subflux"

// cookies is the cookie configuration access sets every cookie under.
var cookies = access.CookieConfig{Name: "sfx_session"}

// Cookies are the settings of the cookies the account service sets.
func Cookies() access.CookieConfig { return cookies }

// SessionCookie is the session cookie's name as a request carries it.
func SessionCookie() string { return cookies.CookieName() }

// CookieNames is the name of every cookie the account service sets, the
// session cookie's first.
func CookieNames() []string { return cookies.Names() }

// The keys the service needs are derived from the app's one key file, each for
// one use. A rotation of that file resets every count of wrong sign-ins, makes
// every browser a new one, and asks for each authenticator app anew.
const (
	labelFailures sealed.Label = "subflux/internal/accounts/failures"
	labelDevices  sealed.Label = "subflux/internal/accounts/devices"
	labelTOTP     sealed.Label = "subflux/internal/accounts/totp"
)

// singleSignOnLimit is how long a sign-in by the login service lasts in all.
const singleSignOnLimit = 24 * time.Hour

// droppedCounter is the one metric accounts writes; *obs.Metrics satisfies it.
type droppedCounter interface{ IncAuthEventsDropped() }

// Deps is what New composes over. Every field is required.
type Deps struct {
	// DB is the accounts' file, which holds accessdb.Part and Settings' part.
	DB       *sqlitestore.DB
	Settings *Settings
	// Keys holds a key.
	Keys *sealed.Sealer
	// Resolver is the client resolver in force.
	Resolver func() clientaddr.Resolver
	// Forwarder reports whether a direct peer is one of this host's own
	// forwarders (httpserver.ForwarderCheck's IsForwarder); such a peer is
	// never a local client.
	Forwarder func(netip.Addr) bool
	// Copy reports that there is a copy of an older subflux, whose people a new
	// one must not be set up over without its owner.
	Copy    func(context.Context) bool
	Metrics droppedCounter
	Breach  *http.Client
	// OIDC is the client for discovery, JWKS and token calls; its Timeout
	// bounds discovery (10 s when zero).
	OIDC   *http.Client
	Logger *slog.Logger
}

// Service is subflux's composition of the access library.
type Service struct {
	account  *account.Service
	store    *accessdb.Store
	limiter  *ratelimit.Limiter
	authn    *access.Authenticator
	hasher   *Hasher
	passkeys *relyingParties
	sso      *providers
	audit    *auditSink
	// values are the settings in force.
	values atomic.Pointer[Values]
	// ready is set once account is assigned: before, no provider is built, so
	// account.New runs no discovery.
	ready atomic.Bool
	// setUp is set once somebody has an account, which stays so.
	setUp atomic.Bool
	deps  Deps
}

// The constructors of the two long-lived goroutine owners, seams for the test
// that captures their contexts.
var (
	newLimiter = ratelimit.New
	newAccount = account.New
)

// New reads the settings and builds the hash budget, authenticator, limiter and
// account service. Their goroutines run on context.WithoutCancel(ctx), so only
// Run's shutdown stops them.
func New(ctx context.Context, d Deps) (*Service, error) {
	if missing := d.missing(); missing != "" {
		return nil, errtext.Errorf("the account service needs its %s dependency", errtext.Own(missing))
	}
	s := &Service{
		store:    accessdb.New(d.DB),
		passkeys: &relyingParties{logger: d.Logger},
		sso:      &providers{flows: access.NewEphemeralSealer(), client: d.OIDC, logger: d.Logger, now: time.Now},
		audit:    newAuditSink(d.Metrics, d.Logger),
		deps:     d,
	}
	if err := s.read(ctx); err != nil {
		return nil, err
	}
	if err := s.compose(ctx); err != nil {
		return nil, err
	}
	if err := s.refresh(ctx); err != nil {
		return nil, errors.Join(err, s.shutdown(context.WithoutCancel(ctx)))
	}
	return s, nil
}

func (d *Deps) missing() string {
	for _, f := range []struct {
		name string
		ok   bool
	}{
		{"DB", d.DB != nil},
		{"Settings", d.Settings != nil},
		{"Keys", d.Keys != nil && d.Keys.KeyIDs().Current != ""},
		{"Resolver", d.Resolver != nil},
		{"Forwarder", d.Forwarder != nil},
		{"Metrics", d.Metrics != nil},
		{"Breach", d.Breach != nil},
		{"OIDC", d.OIDC != nil},
		{"Logger", d.Logger != nil},
	} {
		if !f.ok {
			return f.name
		}
	}
	return ""
}

// key is the key for one use of the service's own.
func (s *Service) key(label sealed.Label) ([]byte, error) {
	_, key, err := s.deps.Keys.MAC(label, nil)
	if err != nil {
		return nil, errtext.Errorf("could not derive a key of the accounts: %w", err)
	}
	return key, nil
}

func (s *Service) sealer(label sealed.Label) (*access.Sealer, error) {
	key, err := s.key(label)
	if err != nil {
		return nil, err
	}
	return access.NewSealer(key)
}

func (s *Service) compose(ctx context.Context) error {
	budget, err := access.NewHashBudget(76 << 20)
	if err != nil {
		return err
	}
	h, err := access.NewHasher(access.HasherConfig{Budget: budget})
	if err != nil {
		return err
	}
	s.hasher = &Hasher{h}
	if s.authn, err = access.New(account.AuthStore(s.store), access.Config{
		Cookie:           cookies,
		TimeoutSource:    func() access.SessionTimeouts { return s.values.Load().timeouts() },
		ActivityThrottle: time.Minute,
		ClientAddr:       s.clientAddr,
		Logger:           s.deps.Logger,
	}); err != nil {
		return err
	}
	devices, err := s.sealer(labelDevices)
	if err != nil {
		return err
	}
	codes, err := s.sealer(labelTOTP)
	if err != nil {
		return err
	}
	failures, err := s.key(labelFailures)
	if err != nil {
		return err
	}
	detached := context.WithoutCancel(ctx)
	limits := ratelimit.DefaultConfig()
	limits.Devices, limits.Logger = devices, s.deps.Logger
	if s.limiter, err = newLimiter(detached, limits); err != nil {
		return err
	}
	s.account, err = newAccount(detached, account.Config{
		Store: s.store, Policy: account.RightsPolicy{}, Rights: Rights(),
		Authenticator: s.authn, Hasher: h, Limiter: s.limiter,
		TOTP:       account.TOTPConfig{Sealer: codes, Issuer: appName},
		Rules:      s.inForce,
		Breach:     s.deps.Breach,
		Logger:     s.deps.Logger,
		FailureKey: failures,
	})
	if err != nil {
		return errors.Join(err, s.limiter.Shutdown(detached))
	}
	s.ready.Store(true)
	return nil
}

func (s *Service) provider(ctx context.Context) *oidc.Provider {
	if !s.ready.Load() {
		return nil
	}
	return s.sso.get(ctx, s.values.Load())
}

func (s *Service) read(ctx context.Context) error {
	var v Values
	err := s.deps.DB.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (rerr error) {
		v, rerr = s.deps.Settings.Read(ctx, tx)
		return rerr
	})
	if err != nil {
		return errtext.Errorf("could not read the sign-in settings: %w", err)
	}
	s.values.Store(&v)
	return nil
}

// refresh puts the stored settings in force: at the start and after each save.
// With single sign-on on for the first time, whoever is linked comes by it alone
// from then on, but for an owner; what an owner has chosen since stays.
func (s *Service) refresh(ctx context.Context) error {
	if err := s.read(ctx); err != nil {
		return err
	}
	return s.use(ctx)
}

// Apply is refresh for settings that are read already.
func (s *Service) Apply(ctx context.Context, v *Values) error {
	s.values.Store(v)
	return s.use(ctx)
}

func (s *Service) use(ctx context.Context) error {
	if s.provider(ctx) == nil {
		return nil
	}
	_, chosen, err := s.account.SSO(ctx)
	if err == nil && !chosen {
		err = s.account.ApplySSO(ctx, account.OutOfBand(appName), account.SSOForLinked)
	}
	if err != nil {
		return errtext.Errorf("could not set how single sign-on is used: %w", accessError(err))
	}
	return nil
}

// inForce is access's policy under the settings of now, and inside a write under
// those tx has, which a save can have changed since.
func (s *Service) inForce(ctx context.Context, tx account.Tx) (account.Rules, error) {
	v := s.values.Load()
	t, inside := accessdb.SQL(tx)
	if !inside {
		return s.rules(v, s.provider(context.WithoutCancel(ctx))), nil
	}
	now, err := s.deps.Settings.Read(ctx, t)
	if err != nil {
		return account.Rules{}, errtext.Errorf("could not read the sign-in settings: %w", err)
	}
	return s.rules(&now, s.sso.ready(&now)), nil
}

// rules is access's policy under v, whose login service is p, nil while it is off or
// does not answer.
func (s *Service) rules(v *Values, p *oidc.Provider) account.Rules {
	r := account.Rules{
		Passkeys: webauthn.Method(s.passkeys.get(v)), OIDC: oidc.Method(p),
		SetupTokenRequired: account.Locality{Forwarder: s.deps.Forwarder, Copy: s.deps.Copy}.TokenRequired,
		SessionCaps: func(_ context.Context, _ account.Client, m access.Method) (idle, absolute time.Duration) {
			if m == access.MethodOIDC {
				return 0, singleSignOnLimit
			}
			return 0, 0
		},
		HTTPSOrigin:                  v.Reach.Address,
		RecentAuth:                   10 * time.Minute,
		ForbiddenWords:               []string{appName},
		KeyPrefix:                    "sfx_",
		MaxSessionsPerUser:           50,
		RevokeKeysOnCredentialChange: true,
	}
	if v.SignIn.CheckBreached {
		r.Breach = account.BreachFailOpen
	}
	if len(v.SSO.AllowedGroups) > 0 {
		r.OIDCAdmission = account.OIDCAdmission{Claim: groupsClaim, AllowedValues: v.SSO.AllowedGroups}
	}
	if v.SSO.AutoProvision {
		r.Provisioning = account.Provisioning{Enabled: true, Rights: []string{access.RightView}}
	}
	return r
}

// clientAddr is the address clientaddr.Middleware stored for r, or one from
// the resolver in force off the middleware.
func (s *Service) clientAddr(r *http.Request) access.ClientAddr {
	if a, ok := clientaddr.From(r.Context()); ok {
		return a
	}
	return s.deps.Resolver().Client(r)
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

// SetUp reports whether anybody has an account yet.
func (s *Service) SetUp(ctx context.Context) bool {
	if s.setUp.Load() {
		return true
	}
	st, err := s.account.State(ctx, account.Client{})
	if err != nil || st.SetupRequired {
		return false
	}
	s.setUp.Store(true)
	return true
}

// Account is access's service, for its guard, its routes and its commands.
func (s *Service) Account() *account.Service { return s.account }

// Audit takes access's audit events; it never blocks.
func (s *Service) Audit(r *http.Request, e access.AuditEvent) { s.audit.enqueue(r, e) }

// Hasher is the provider funnel's hasher, sharing the account service's hash
// budget.
func (s *Service) Hasher() *Hasher { return s.hasher }
