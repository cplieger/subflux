package accounts

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"sync/atomic"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/access/accessdb"
	"github.com/cplieger/access/accesswire"
	"github.com/cplieger/access/account"
	"github.com/cplieger/access/oidc"
	"github.com/cplieger/access/ratelimit"
	"github.com/cplieger/access/webauthn"
	"github.com/cplieger/go/core/sealed"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/clientaddr"
	"github.com/cplieger/subflux/internal/errtext"
)

// appName is the app in the words of a browser and an authenticator app.
const appName = "subflux"

// cookies is the cookie configuration access sets every cookie under.
var cookies = access.CookieConfig{Name: appName + "_session"}

// Cookies are the settings of the cookies the account service sets.
func Cookies() access.CookieConfig { return cookies }

// SessionCookie is the session cookie's name as a request carries it.
func SessionCookie() string { return cookies.CookieName() }

// CookieNames is the name of every cookie the account service sets, the
// session cookie's first.
func CookieNames() []string { return cookies.Names() }

// The keys the service needs are derived from the app's one key file, each for
// one use. A rotation of that file resets every count of wrong sign-ins, makes
// every browser a new one, and asks for each authenticator app anew. The one for
// authenticator apps also seals what the login service gives to ask it later.
const (
	labelFailures sealed.Label = "subflux/internal/accounts/failures"
	labelTOTP     sealed.Label = "subflux/internal/accounts/totp"
)

// Deps is what New composes over. Every field is required.
type Deps struct {
	// DB is the accounts' file, which holds accessdb.Part and Settings' part.
	DB       *sqlitestore.DB
	Settings *Settings
	// Keys holds no key while the key file is gone. Then nobody signs in with an
	// authenticator app or by the login service.
	Keys *sealed.Sealer
	// Resolver is the client resolver in force.
	Resolver func() clientaddr.Resolver
	// Forwarder reports whether a direct peer is one of this host's own
	// forwarders (httpserver.ForwarderCheck's IsForwarder); such a peer is
	// never a local client.
	Forwarder func(netip.Addr) bool
	// Copy reports that there is a copy of an older subflux, whose people a new
	// one must not be set up over without its owner.
	Copy   func(context.Context) bool
	Breach *http.Client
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
	// values are the settings in force.
	values atomic.Pointer[Values]
	// applied wakes keep.
	applied chan struct{}
	// setUp is set once SetUp has found somebody, which stays so.
	setUp atomic.Bool
	deps  Deps
}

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
		sso:      &providers{flows: access.NewEphemeralSealer(), client: d.OIDC, logger: d.Logger},
		applied:  make(chan struct{}, 1),
		deps:     d,
	}
	if err := s.read(ctx); err != nil {
		return nil, err
	}
	if err := s.compose(ctx); err != nil {
		return nil, err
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
		{"Keys", d.Keys != nil},
		{"Resolver", d.Resolver != nil},
		{"Forwarder", d.Forwarder != nil},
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
	apps := account.TOTPConfig{Away: true, Issuer: appName}
	failures := make([]byte, 32)
	_, _ = rand.Read(failures) // never fails
	if s.sso.lasting = access.NewEphemeralSealer(); s.deps.Keys.KeyIDs().Current != "" {
		if s.sso.lasting, err = s.sealer(labelTOTP); err != nil {
			return err
		}
		apps = account.TOTPConfig{Sealer: s.sso.lasting, Issuer: appName}
		if failures, err = s.key(labelFailures); err != nil {
			return err
		}
	}
	detached := context.WithoutCancel(ctx)
	limits := ratelimit.DefaultConfig()
	limits.Logger = s.deps.Logger
	if s.limiter, err = ratelimit.New(detached, limits); err != nil {
		return err
	}
	s.account, err = account.New(detached, account.Config{
		Store: s.store, Policy: account.RightsPolicy{}, Rights: Rights(),
		Authenticator: s.authn, Hasher: h, Limiter: s.limiter,
		TOTP:       apps,
		Rules:      s.inForce,
		Breach:     s.deps.Breach,
		Logger:     s.deps.Logger,
		FailureKey: failures,
	})
	if err != nil {
		return errors.Join(err, s.limiter.Shutdown(detached))
	}
	return nil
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

// Apply puts v in force. Its login service comes to work a moment later, and nobody
// waits for that.
func (s *Service) Apply(v *Values) {
	s.values.Store(v)
	select {
	case s.applied <- struct{}{}:
	default:
	}
}

// inForce is access's policy under the settings of now, and inside a write under
// those tx has, which a save can have changed since.
func (s *Service) inForce(ctx context.Context, tx account.Tx) (account.Rules, error) {
	v := s.values.Load()
	if t, inside := accessdb.SQL(tx); inside {
		now, err := s.deps.Settings.Read(ctx, t)
		if err != nil {
			return account.Rules{}, errtext.Errorf("could not read the sign-in settings: %w", err)
		}
		v = &now
	}
	return s.rules(v, s.sso.ready(v)), nil
}

// rules is access's policy under v, whose login service is p, nil while it is off or
// does not answer.
func (s *Service) rules(v *Values, p *oidc.Provider) account.Rules {
	r := account.Rules{
		Passkeys: webauthn.Method(s.passkeys.get(v)), OIDC: oidc.Method(p),
		SetupTokenRequired: account.Locality{Forwarder: s.deps.Forwarder, Copy: s.deps.Copy}.TokenRequired,
		HTTPSOrigin:        v.Reach.Address,
		RecentAuth:         10 * time.Minute,
		ForbiddenWords:     []string{appName},
		KeyPrefix:          appName + "_",
		MethodUsable: func(_ context.Context, _ account.Tx, u *access.User, m access.Method) bool {
			return m != access.MethodOIDC || v.SSO.Enabled && v.Reach.Address != "" && u.OIDC.Issuer == v.SSO.Issuer
		},
	}
	if v.SignIn.CheckBreached {
		r.Breach = account.BreachFailOpen
	}
	if v.SSO.Enabled && len(v.SSO.AllowedGroups) > 0 {
		r.OIDCAdmission = account.OIDCAdmission{Claim: groupsClaim, AllowedValues: v.SSO.AllowedGroups}
	}
	if v.SSO.Enabled && v.SSO.AutoProvision {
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

// Run keeps the login service at work until ctx ends, then shuts down the account
// service and the limiter on context.WithoutCancel(ctx); app bounds that by waiting no
// longer than its drain budget.
func (s *Service) Run(ctx context.Context) error {
	s.keep(ctx)
	ctx = context.WithoutCancel(ctx)
	return errors.Join(s.account.Shutdown(ctx), s.limiter.Shutdown(ctx))
}

// SetUp reports whether anybody uses subflux: somebody has an account, or had one in the backup
// that the accounts came from. It says so too while nobody can tell.
func (s *Service) SetUp(ctx context.Context) bool {
	if s.setUp.Load() {
		return true
	}
	st, err := s.account.State(ctx, account.Client{})
	if err != nil {
		return true
	}
	s.setUp.Store(!st.SetupRequired || st.Restored)
	return s.setUp.Load()
}

// shutOutFor is how long ShutOut waits for the accounts.
const shutOutFor = 10 * time.Second

// ShutOut reports whether nobody can sign in, since the accounts cannot be read, or came from
// a backup and nobody has set subflux up since.
func (s *Service) ShutOut() bool {
	ctx, stop := context.WithTimeout(context.Background(), shutOutFor)
	defer stop()
	st, err := s.account.State(ctx, account.Client{})
	return err != nil || st.Restored
}

// Conditions are what an admin has to know about the login service, none while single
// sign-on is off. An error says that nobody can tell now.
func (s *Service) Conditions(ctx context.Context) ([]health.Condition, error) {
	if !s.values.Load().SSO.Enabled {
		return nil, nil
	}
	return accesswire.Conditions(ctx, s.account)
}

// Account is access's service, for its guard, its routes and its commands.
func (s *Service) Account() *account.Service { return s.account }

// Hasher is the provider funnel's hasher, sharing the account service's hash
// budget.
func (s *Service) Hasher() *Hasher { return s.hasher }
