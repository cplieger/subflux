package app

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/access/accesswire"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/masked"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/buildinfo"
	"github.com/cplieger/subflux/internal/clientaddr"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/server"
	"github.com/cplieger/subflux/internal/settingscalls"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/wirecodes"
	"github.com/cplieger/subflux/internal/wirespec"
)

// newAPI serves the calls over what the process runs. access admits each caller.
func newAPI(p *process, accts *accounts.Service, st *status.Store, w *work, e *enforcer, det *clientaddr.Detector) (*httpwire.API, error) {
	guard, err := accesswire.New(accesswire.Config{Accounts: accts.Account(), Audit: accts.Audit, Logger: slog.Default()})
	if err != nil {
		return nil, errtext.Errorf("could not build the guard of the API: %w", err)
	}
	rate, err := httpserver.NewKeyedRateLimiter(httpserver.KeyedRate{})
	if err != nil {
		return nil, errtext.Errorf("could not build the limit of the API keys: %w", err)
	}
	calls, err := guard.Routes(accesswire.RoutesConfig{Catalog: wirecodes.Catalog, KeyRate: rate, Prefix: wirespec.Prefix})
	if err != nil {
		return nil, errtext.Errorf("could not build the calls for the accounts: %w", err)
	}
	store := p.stores.library
	settingsRows, err := settingscalls.New(&settingscalls.Config{
		Settings: p.stores.settings, SignIn: p.stores.signIn, Judge: accts, Caller: settingsCaller,
		Library:  func() (*sqlitestore.DB, error) { return store.DB(), nil },
		Accounts: func() (*sqlitestore.DB, error) { return p.stores.accounts, nil },
		Sources:  store.TakeSources(sourceKinds), MediaServers: store.TakeMediaServers(serverKinds),
	})
	if err != nil {
		return nil, err
	}
	api, err := httpwire.New(wirespec.Table(calls, settingsRows), server.Bindings(server.Deps{
		Store: store, Status: st, Writer: w.live.writer, Sync: w.aligner, Scan: w.sources.scan, Logger: slog.Default(), Caller: caller,
		SourceKinds: sourceKinds, ServerKinds: serverKinds, Outbound: w.sources.deps, Roots: w.live.reachable, Sources: w.live.load, Posters: w.posters,
		Metadata: p.stores.settings.Metadata, TryToken: func(ctx context.Context, token masked.Secret) error { return tmdb(w.sources.deps, token).Test(ctx) },
		Sites: p.stores.settings.Sites, Funnel: w.funnel, Who: func(ctx context.Context) string { return settingsCaller(ctx).Name },
		Active:   func() (server.Active, bool) { return e.active(w) },
		Stored:   e.stored,
		Exposure: func() (clientaddr.Exposure, bool) { return det.State(time.Now()) },
	}),
		httpwire.WithGuard(guard), httpwire.WithSchema(wirespec.Document), httpwire.WithReference(wirespec.Reference),
		httpwire.WithIdempotency(httpwire.IdempotencyOptions{Store: store.Answers()}), httpwire.WithSealer(p.stores.keys.Sealer()),
		httpwire.WithKeyRate(rate), httpwire.WithAppVersion(buildinfo.Version()), httpwire.WithLogger(slog.Default()),
		httpwire.WithCursorOwner(func(p httpwire.Principal) string { return cmp.Or(p.Hint(), p.Credential()) }))
	if err != nil {
		return nil, errtext.Errorf("could not build the API: %w", err)
	}
	return api, nil
}

// caller is who sent the request ctx belongs to. Whoever manages people may stop
// what another one started.
func caller(ctx context.Context) status.Caller {
	p, ok := accesswire.Principal(ctx)
	if !ok {
		return status.Caller{}
	}
	return status.Caller{Owner: status.OwnerOf(p.User.ID, false), Admin: p.May(access.RightUsers)}
}

// settingsCaller is who sent the request ctx belongs to, for the settings.
func settingsCaller(ctx context.Context) settingscalls.Caller {
	p, ok := accesswire.Principal(ctx)
	if !ok {
		return settingscalls.Caller{May: func(string) bool { return false }}
	}
	return settingscalls.Caller{Name: p.User.Username, Owner: p.User.Owner, May: p.May}
}

// active is what works on the library, false until there are languages and a
// source that can be read.
func (e *enforcer) active(w *work) (server.Active, bool) {
	now, set, servers, engine := e.now.Load(), w.live.load(), w.servers.set.Load(), w.engine.live.Load()
	if now == nil || len(now.library.Languages.Targets()) == 0 || len(set.Sources()) == 0 || servers == nil || engine == nil {
		return server.Active{}, false
	}
	return server.Active{Servers: servers, Search: engine, IgnoredCodecs: now.library.Embedded.IgnoreCodecs}, true
}

// stored reads what a person has set up, in force yet or not.
func (e *enforcer) stored(ctx context.Context) (server.Stored, error) {
	c, err := e.stores.read(ctx)
	if err != nil {
		return server.Stored{}, err
	}
	return server.Stored{Languages: c.library.Languages, Sources: c.sources, Sites: c.library.Sites, Address: c.signIn.Reach.Address}, nil
}

// credentialNames are what the gates in front of the API count as a credential:
// what its calls take, and every cookie of access.
func credentialNames(api *httpwire.API) func() httpserver.CredentialNames {
	names := api.Table().CredentialNames()
	for _, c := range accounts.CookieNames() {
		if !slices.Contains(names.Cookies, c) {
			names.Cookies = append(names.Cookies, c)
		}
	}
	return func() httpserver.CredentialNames { return names }
}
