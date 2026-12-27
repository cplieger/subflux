package accounts

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/access/oidc"
	"github.com/cplieger/subflux/internal/errtext"
)

// oidcRetry is the shortest interval between two failed provider builds of
// one configuration.
const oidcRetry = 30 * time.Second

// oidcProviders is account's OIDC getter: a provider built lazily, on the
// first sign-in start after boot, and reused until an OIDC field changes. A
// failed build is never kept: the getter answers nil (auth_oidc_unavailable)
// and the same configuration builds again only after oidcRetry, so a late
// identity provider works without a restart.
type oidcProviders struct {
	failedAt time.Time
	provider *oidc.Provider
	// flows outlives every provider, so a rebuild keeps in-flight flows.
	flows  *access.Sealer
	client *http.Client
	logger *slog.Logger
	now    func() time.Time
	built  oidcKey
	failed oidcKey
	mu     sync.Mutex
}

type oidcKey struct {
	issuer, clientID, secret, redirect, name string
	groups                                   bool
}

// scopes are the OIDC scopes asked for: groups only when a rule reads that
// claim, since many providers send it for that scope alone and some refuse a
// scope they do not know.
func (k *oidcKey) scopes() []string {
	s := []string{"openid", "profile", "email"}
	if k.groups {
		s = append(s, groupsClaim)
	}
	return s
}

// get answers c's provider, nil while OIDC is off or unavailable. The lock
// is held across discovery, so no request waits on more than one; ctx is
// detached from boot, and Deps.OIDC's timeout bounds discovery.
func (o *oidcProviders) get(ctx context.Context, c Config) *oidc.Provider {
	return o.resolve(ctx, c, false)
}

// refresh builds c's provider again whatever is cached, as get does, and
// reports whether discovery answered: a dormant recovery's check that the
// identity provider is up before it revokes anything.
func (o *oidcProviders) refresh(ctx context.Context, c Config) bool {
	return o.resolve(ctx, c, true) != nil
}

// resolve is get, and with fresh, refresh. A failure the caller's
// cancellation caused is not kept, so the next caller builds at once; any
// other failure drops the cached provider.
func (o *oidcProviders) resolve(ctx context.Context, c Config, fresh bool) *oidc.Provider {
	cfg := c.get()
	if !cfg.oidcEnabled {
		return nil
	}
	k := oidcKey{issuer: cfg.issuer, clientID: cfg.clientID, secret: cfg.secret, redirect: cfg.redirect, name: cfg.providerName, groups: len(cfg.groups) > 0}
	o.mu.Lock()
	defer o.mu.Unlock()
	if !fresh && o.provider != nil && o.built == k {
		return o.provider
	}
	if !o.failedAt.IsZero() && o.failed == k && o.now().Sub(o.failedAt) < oidcRetry {
		return nil
	}
	p, err := oidc.NewProvider(ctx, oidc.Config{
		HTTPClient: o.client, FlowSealer: o.flows, Name: cfg.providerName,
		IssuerURL: cfg.issuer, ClientID: cfg.clientID, ClientSecret: access.NewSecret(cfg.secret), RedirectURL: cfg.redirect, Scopes: k.scopes(),
	})
	switch {
	case err != nil && ctx.Err() != nil:
		return nil
	case err != nil:
		o.provider, o.failedAt, o.failed = nil, o.now(), k
		o.logger.Warn("the OIDC provider is unavailable; single sign-on is off until a later build succeeds",
			"setting", SectionKey+"."+keyOIDCIssuer, "retry_after", oidcRetry, "error", errtext.Line(accessError(err)), "error_type", errtext.Type(accessError(err)))
		return nil
	}
	o.provider, o.built, o.failedAt = p, k, time.Time{}
	return p
}
