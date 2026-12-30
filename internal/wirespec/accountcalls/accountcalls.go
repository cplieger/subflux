// Package accountcalls gives the API table access's calls for whoever describes
// the API and serves none: the generator and the tests.
package accountcalls

import (
	"context"
	"errors"

	"github.com/cplieger/access"
	"github.com/cplieger/access/accessdb"
	"github.com/cplieger/access/accesstest"
	"github.com/cplieger/access/accesswire"
	"github.com/cplieger/access/account"
	"github.com/cplieger/access/ratelimit"
	"github.com/cplieger/go/core/sealed"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/provider/providers"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/settingscalls"
	"github.com/cplieger/subflux/internal/statedb"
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
			var rows, copies *httpwire.Adapter
			if rows, copies, err = settingsRows(); err == nil {
				return wirespec.Table(calls, rows, copies), stop, nil
			}
		}
	}
	stop()
	return nil, nil, err
}

// settingsRows are the calls of settings nobody has saved, and those over the
// backups of a store that is not open.
func settingsRows() (rows, copies *httpwire.Adapter, err error) {
	seal := sealed.NewEphemeral()
	sections, e1 := settings.New(seal, providers.New().Entries)
	signIn, e2 := accounts.NewSettings(seal)
	if err := errors.Join(e1, e2); err != nil {
		return nil, nil, err
	}
	backups, err := statedb.Config{
		Dir: "/config/sqlite-live", Keys: seal, Settings: []sqlitestore.Part{sections.All.Part()}, Accounts: []sqlitestore.Part{accessdb.Part(), signIn.All.Part()},
	}.Backups("/config/backups", func() *statedb.Store { return nil })
	if err != nil {
		return nil, nil, err
	}
	nobody := func(context.Context) string { return "" }
	calls, err := settingscalls.NewBackups(&settingscalls.Backups{Of: backups, Section: sections.Backups, Who: nobody, Restart: func() {}, Place: "/backups"})
	if err != nil {
		return nil, nil, err
	}
	closed := func() (*sqlitestore.DB, error) { return nil, errors.New("these calls are described and not served") }
	rows, err = settingscalls.New(&settingscalls.Config{
		Settings: sections, SignIn: signIn, Library: closed, Accounts: closed, Who: nobody, Backups: calls,
		Sources: none, MediaServers: none,
	})
	return rows, calls.Adapter(), err
}

func none(context.Context, *sqlitestore.Tx, []map[string]any) error { return nil }
