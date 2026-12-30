package accounts

import (
	"context"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/access/account"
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
	flows  *access.Sealer
	client *http.Client
	logger *slog.Logger
}

type builtProvider struct {
	*oidc.Provider
	key providerKey
}

type providerKey struct {
	secret                           [32]byte
	issuer, clientID, redirect, name string
	groups                           bool
}

func keyOf(v *Values) providerKey {
	return providerKey{issuer: v.SSO.Issuer, clientID: v.SSO.ClientID, secret: v.secret.Key(), redirect: v.redirect(), name: v.SSO.ProviderName, groups: len(v.SSO.AllowedGroups) > 0}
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
	built, err := oidc.NewProvider(ctx, oidc.Config{
		HTTPClient: p.client, FlowSealer: p.flows, Logger: p.logger, Name: v.SSO.ProviderName, Scopes: scopes,
		IssuerURL: v.SSO.Issuer, ClientID: v.SSO.ClientID, ClientSecret: access.NewSecret(v.secret.Reveal()), RedirectURL: v.redirect(),
	})
	if err != nil {
		return errtext.Errorf("the login service does not answer: %w", accessError(err))
	}
	p.built.Store(&builtProvider{built, keyOf(v)})
	return nil
}

// keep puts the login service of the settings in force to work until ctx ends: at
// once, after each Apply, and again and again while it does not answer.
func (s *Service) keep(ctx context.Context) {
	for failed := false; ctx.Err() == nil; {
		err := s.use(ctx)
		if err != nil && !failed && ctx.Err() == nil {
			s.deps.Logger.Warn("single sign-on is not ready; subflux goes on trying", "setting", "single_sign_on.issuer",
				"retry_in", providerRetry, "error", errtext.Line(err), "error_type", errtext.Type(err))
		}
		var again <-chan time.Time
		if failed = err != nil; failed {
			again = time.After(providerRetry)
		}
		select {
		case <-ctx.Done():
		case <-again:
		case <-s.applied:
			failed = false
		}
	}
}

// use builds the login service in force. With single sign-on on for the first time,
// whoever is linked comes by it alone from then on, but for an owner; what an owner
// has chosen since stays.
func (s *Service) use(ctx context.Context) error {
	v := s.values.Load()
	if !v.singleSignOn() {
		return nil
	}
	if err := s.sso.build(ctx, v); err != nil {
		return err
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
