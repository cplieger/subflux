package accounts

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/access/oidc"
	"github.com/cplieger/subflux/internal/errtext"
)

// providerRetry is the shortest interval between two failed provider builds of
// one configuration.
const providerRetry = 30 * time.Second

// providers is account's OIDC getter: a provider built on the first use and
// reused until its settings change. A failed build is never kept: the same
// settings build again after providerRetry, so a login service that comes late
// works without a restart.
type providers struct {
	failedAt time.Time
	provider *oidc.Provider
	// flows outlives every provider, so a rebuild keeps sign-ins under way.
	flows         *access.Sealer
	client        *http.Client
	logger        *slog.Logger
	now           func() time.Time
	built, failed providerKey
	mu            sync.Mutex
}

type providerKey struct {
	secret                           [32]byte
	issuer, clientID, redirect, name string
	groups                           bool
}

// get is v's provider, nil while single sign-on is off or its service does not
// answer. The lock is held across discovery, so no request waits for more than
// one; the client's timeout bounds it.
func (p *providers) get(ctx context.Context, v *Values) *oidc.Provider {
	if !v.singleSignOn() {
		return nil
	}
	k := providerKey{issuer: v.SSO.Issuer, clientID: v.SSO.ClientID, secret: v.secret.Key(), redirect: v.redirect(), name: v.SSO.ProviderName, groups: len(v.SSO.AllowedGroups) > 0}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.provider != nil && p.built == k {
		return p.provider
	}
	if !p.failedAt.IsZero() && p.failed == k && p.now().Sub(p.failedAt) < providerRetry {
		return nil
	}
	scopes := []string{"openid", "profile", "email"}
	if k.groups { // many services send the claim for this scope alone, and some refuse one they do not know
		scopes = append(slices.Clone(scopes), groupsClaim)
	}
	built, err := oidc.NewProvider(ctx, oidc.Config{
		HTTPClient: p.client, FlowSealer: p.flows, Logger: p.logger, Name: v.SSO.ProviderName, Scopes: scopes,
		IssuerURL: v.SSO.Issuer, ClientID: v.SSO.ClientID, ClientSecret: access.NewSecret(v.secret.Reveal()), RedirectURL: v.redirect(),
	})
	switch {
	case err != nil && ctx.Err() != nil:
		return nil
	case err != nil:
		p.provider, p.failedAt, p.failed = nil, p.now(), k
		p.logger.Warn("the login service is unavailable; single sign-on is off until it answers", "setting", "single_sign_on.issuer",
			"retry_after", providerRetry, "error", errtext.Line(accessError(err)), "error_type", errtext.Type(accessError(err)))
		return nil
	}
	p.provider, p.built, p.failedAt = built, k, time.Time{}
	return built
}
