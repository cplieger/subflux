package accounts

import (
	"context"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/access/oidc"
	"github.com/cplieger/subflux/internal/errtext"
)

// providerRetry is the wait before a login service that did not answer is asked
// again.
var providerRetry = 30 * time.Second

// providers holds the login service in use. Only Service.keep asks one what it needs
// to know of it, so no request and no save waits for a login service that is down.
type providers struct {
	built atomic.Pointer[builtProvider]
	// flows outlives every provider, so a rebuild keeps sign-ins under way.
	flows *access.Sealer
	// lasting seals what a login service gives to ask it later whether somebody is
	// still there.
	lasting *access.Sealer
	client  *http.Client
	logger  *slog.Logger
}

type builtProvider struct {
	*oidc.Provider
	key providerKey
}

type providerKey struct {
	secret                           [32]byte
	issuer, clientID, redirect, name string
	groups, ask                      bool
}

func keyOf(v *Values) providerKey {
	return providerKey{issuer: v.SSO.Issuer, clientID: v.SSO.ClientID, secret: v.secret.Key(), redirect: v.redirect(), name: v.SSO.ProviderName, groups: len(v.SSO.AllowedGroups) > 0, ask: v.SSO.AskHourly}
}

// ready is v's provider, nil while single sign-on is off or its service has not
// answered yet.
func (p *providers) ready(v *Values) *oidc.Provider {
	if b := p.built.Load(); b != nil && v.singleSignOn() && b.key == keyOf(v) {
		return b.Provider
	}
	return nil
}

// build makes v's provider, which asks its service, unless it is there.
func (p *providers) build(ctx context.Context, v *Values) error {
	if p.ready(v) != nil {
		return nil
	}
	scopes := []string{"openid", "profile", "email"}
	if len(v.SSO.AllowedGroups) > 0 { // many services send the claim for this scope alone, and some refuse one they do not know
		scopes = append(scopes, groupsClaim)
	}
	c := oidc.Config{
		HTTPClient: p.client, FlowSealer: p.flows, Logger: p.logger, Name: v.SSO.ProviderName, Scopes: scopes,
		IssuerURL: v.SSO.Issuer, ClientID: v.SSO.ClientID, ClientSecret: access.NewSecret(v.secret.Reveal()), RedirectURL: v.redirect(),
	}
	if v.SSO.AskHourly {
		c.LastingKeys = p.lasting
	}
	built, err := oidc.NewProvider(ctx, c)
	if err != nil {
		return errtext.Errorf("the login service does not answer: %w", accessError(err))
	}
	p.built.Store(&builtProvider{built, keyOf(v)})
	return nil
}

// keep puts the login service of the settings in force to work until ctx ends: at
// once, after each Apply, and again and again while it does not answer.
func (s *Service) keep(ctx context.Context) {
	var told providerKey // the one the log has named since it last answered
	for ctx.Err() == nil {
		v := s.values.Load()
		err := s.use(ctx, v)
		if err != nil && keyOf(v) != told && ctx.Err() == nil {
			s.deps.Logger.Warn("auth.provider.unavailable", "detail", "single sign-on is not ready; subflux goes on trying", "setting", "single_sign_on.issuer",
				"retry_in", providerRetry, "error", errtext.Line(err), "", errtext.Detail(err))
		}
		var again <-chan time.Time
		if told = (providerKey{}); err != nil {
			told, again = keyOf(v), time.After(providerRetry)
		}
		select {
		case <-ctx.Done():
		case <-again:
		case <-s.applied:
		}
	}
}

// use builds the login service of v. It comes beside the other ways to sign in, until
// an owner chooses otherwise.
func (s *Service) use(ctx context.Context, v *Values) error {
	if v.SSO.Enabled && v.secret.IsZero() && s.deps.Keys.KeyIDs().Current != "" {
		return errtext.New("its client secret has to be given again")
	}
	if !v.singleSignOn() {
		return nil
	}
	return s.sso.build(ctx, v)
}
