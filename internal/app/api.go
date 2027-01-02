package app

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/access/accesswire"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/storewire/backupapi"
	"github.com/cplieger/subflux/docs"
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

// settingsCalls are the calls of the settings and of the backups.
type settingsCalls struct {
	settings *settingscalls.Calls
	backups  *backupapi.Calls
}

// startSettings builds them and puts the settings in force. It finds out first what
// waits until somebody has confirmed them, so no job may run before.
func startSettings(ctx context.Context, cfg *Config, p *process, accts *accounts.Service, st *status.Store, e *enforcer) (*settingsCalls, error) {
	store := p.stores.library
	backups, err := settingscalls.NewBackups(&settingscalls.Backups{
		Of: p.stores.backups, Section: p.stores.settings.Backups, Who: who, Restart: p.restart, Cut: jobsNow(st), Place: cfg.Paths.Place,
		Zone: func() *time.Location { return p.stores.timeZone(ctx) },
	})
	if err != nil {
		return nil, err
	}
	calls, err := settingscalls.New(&settingscalls.Config{
		Backups:  backups,
		Settings: p.stores.settings, SignIn: p.stores.signIn, Judge: accts, Who: who, Reaches: e.proxies.reaches,
		Landed:   func(ctx context.Context) error { e.poke(); return backups.Apply(ctx) },
		Library:  func() (*sqlitestore.DB, error) { return store.DB(), nil },
		Accounts: func() (*sqlitestore.DB, error) { return p.stores.accounts, nil },
		Sources:  store.TakeSources(sourceKinds), MediaServers: store.TakeMediaServers(serverKinds),
	})
	if err != nil {
		return nil, err
	}
	if err := calls.Begin(ctx, store.DB(), !store.Fresh()); err != nil {
		return nil, err
	}
	if err := backups.Apply(ctx); err != nil {
		return nil, errtext.Errorf("could not read the settings of the backups: %w", err)
	}
	p.found = backups.Found
	if err := e.enforce(ctx); err != nil {
		slog.Error("settings.apply.failed", "detail", "the settings are not all in force at the start", "error", errtext.Line(err), "", errtext.Detail(err))
	}
	return &settingsCalls{calls, backups}, nil
}

// newAPI serves the calls over what the process runs. access admits each caller.
func newAPI(p *process, accts *accounts.Service, st *status.Store, w *work, e *enforcer, det *clientaddr.Detector, sets *settingsCalls) (*httpwire.API, error) {
	store := p.stores.library
	table := func(calls *httpwire.Adapter) *httpwire.Table {
		return wirespec.Table(calls, sets.settings.Adapter, sets.backups.Adapter())
	}
	return buildAPI(p, accts, table, server.Bindings(server.Deps{
		Store: store, Status: st, Writer: w.live.writer, Sync: w.aligner, Scan: w.sources.scan, Logger: slog.Default(), Caller: caller,
		SourceKinds: sourceKinds, ServerKinds: serverKinds, Outbound: w.sources.deps, Roots: w.live.reachable, Sources: w.live.load, Posters: w.posters,
		Metadata: p.stores.settings.Metadata, TryToken: func(ctx context.Context, token masked.Secret) error { return tmdb(w.sources.deps, token).Test(ctx) },
		Sites: p.stores.settings.Sites, Funnel: w.funnel, Who: who, Zone: p.stores.timeZone,
		Active:   func() (server.Active, bool) { return e.active(w) },
		Stored:   e.stored,
		Searched: w.tellSearched,
		Exposure: func() (clientaddr.Exposure, bool) { return det.State(time.Now()) },
	}), httpwire.WithIdempotency(httpwire.IdempotencyOptions{Store: store.Answers()}))
}

// buildAPI serves bindings and access's calls, which table takes in.
func buildAPI(p *process, accts *accounts.Service, table func(accountCalls *httpwire.Adapter) *httpwire.Table, bindings []httpwire.Binding, more ...httpwire.Option) (*httpwire.API, error) {
	guard, err := accesswire.New(accesswire.Config{Accounts: accts.Account(), Logger: slog.Default()})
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
	api, err := httpwire.New(table(calls), bindings, append(more,
		httpwire.WithGuard(guard), httpwire.WithSchema(docs.OpenAPI), httpwire.WithReference(docs.Reference), httpwire.WithSealer(p.stores.placeSealer()),
		httpwire.WithKeyRate(rate), httpwire.WithAppVersion(buildinfo.Version()), httpwire.WithLogger(slog.Default()),
		httpwire.WithCursorOwner(func(p httpwire.Principal) string { return cmp.Or(p.Hint(), p.Credential()) }))...)
	if err != nil {
		return nil, errtext.Errorf("could not build the API: %w", err)
	}
	return api, nil
}

// jobsNow says how many jobs a restart cuts off.
func jobsNow(st *status.Store) func(context.Context) (string, error) {
	return func(context.Context) (string, error) {
		snap, _ := st.Snapshot()
		n := 0
		for i := range snap.Jobs {
			if snap.Jobs[i].State != status.Done {
				n++
			}
		}
		switch n {
		case 0:
			return "", nil
		case 1:
			return "One job is running and is cut off.", nil
		}
		return fmt.Sprintf("%d jobs are running and are cut off.", n), nil
	}
}

// caller is who sent the request ctx belongs to. Whoever manages people may stop
// what another one started.
func caller(ctx context.Context) status.Caller {
	p, ok := accesswire.Principal(ctx)
	if !ok {
		return status.Caller{}
	}
	return status.Caller{Owner: status.OwnerOf(p.User.ID, false), Admin: p.May(access.RightUsers), Heads: p.May(access.RightOwner)}
}

// who is the name of whoever sent the request ctx belongs to.
func who(ctx context.Context) string {
	p, ok := accesswire.Principal(ctx)
	if !ok {
		return ""
	}
	return p.User.Username
}

// active is what works on the library, false until there is a source that can be read.
// Languages are no condition, since a single title can have some of its own.
func (e *enforcer) active(w *work) (server.Active, bool) {
	now, set, servers, engine := e.now.Load(), w.live.load(), w.servers.set.Load(), w.engine.live.Load()
	if now == nil || len(set.Sources()) == 0 || servers == nil || engine == nil {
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
