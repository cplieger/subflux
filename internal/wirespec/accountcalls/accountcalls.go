// Package accountcalls gives the API table access's calls for whoever describes
// the API and serves none: the generator and the tests.
package accountcalls

import (
	"context"
	"errors"

	"github.com/cplieger/access"
	"github.com/cplieger/access/accesstest"
	"github.com/cplieger/access/accesswire"
	"github.com/cplieger/access/account"
	"github.com/cplieger/access/ratelimit"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/sealed/v2"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/provider/providers"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/settingscalls"
	"github.com/cplieger/subflux/internal/wirecodes"
	"github.com/cplieger/subflux/internal/wirespec"
)

// Table is subflux's table over accounts nobody has. stop ends what stands behind
// them.
func Table(ctx context.Context) (t *httpwire.Table, stop func(), err error) {
	authn, e1 := access.New(accesstest.Direct(accesstest.NewMemStore()), access.Config{Cookie: accounts.Cookies()})
	hasher, e2 := access.NewHasher(access.HasherConfig{})
	limits := ratelimit.DefaultConfig()
	limits.Devices = access.NewEphemeralSealer()
	limiter, e3 := ratelimit.New(ctx, limits)
	rate, e4 := httpserver.NewKeyedRateLimiter(httpserver.KeyedRate{})
	err = errors.Join(e1, e2, e3, e4)
	if err != nil {
		return nil, nil, err
	}
	svc, err := account.New(ctx, account.Config{
		Store: accesstest.Direct(accesstest.NewMemStore()), Policy: account.RightsPolicy{}, Rights: accounts.Rights(), Authenticator: authn, Hasher: hasher, Limiter: limiter,
		Rules: func(context.Context, account.Tx) (account.Rules, error) { return account.Rules{}, nil }, FailureKey: make([]byte, 32),
	})
	if err != nil {
		return nil, nil, err
	}
	stop = func() {
		_ = svc.Shutdown(context.WithoutCancel(ctx))
		_ = limiter.Shutdown(context.WithoutCancel(ctx))
	}
	guard, err := accesswire.New(accesswire.Config{Accounts: svc})
	if err == nil {
		var calls *httpwire.Adapter
		if calls, err = guard.Routes(accesswire.RoutesConfig{Catalog: wirecodes.Catalog, KeyRate: rate, Prefix: wirespec.Prefix}); err == nil {
			var rows *httpwire.Adapter
			if rows, err = settingsRows(); err == nil {
				return wirespec.Table(calls, rows), stop, nil
			}
		}
	}
	stop()
	return nil, nil, err
}

// settingsRows are the calls of settings nobody has saved.
func settingsRows() (*httpwire.Adapter, error) {
	seal := sealed.NewEphemeral()
	sections, e1 := settings.New(seal, providers.New().Entries, "/config/sqlite-live")
	signIn, e2 := accounts.NewSettings(seal)
	if err := errors.Join(e1, e2); err != nil {
		return nil, err
	}
	closed := func() (*sqlitestore.DB, error) { return nil, errors.New("these calls are described and not served") }
	return settingscalls.New(&settingscalls.Config{
		Settings: sections, SignIn: signIn, Library: closed, Accounts: closed,
		Caller:  func(context.Context) settingscalls.Caller { return settingscalls.Caller{} },
		Sources: none, MediaServers: none,
	})
}

func none(context.Context, *sqlitestore.Tx, []map[string]any) error { return nil }
