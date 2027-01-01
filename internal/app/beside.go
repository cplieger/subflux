package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/cplieger/go/core/lifecycle"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/clientaddr"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/server"
	"github.com/cplieger/subflux/internal/settingscalls"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/wirespec"
)

// noRecords is what a status store persists in while there is no library: it starts no
// job.
type noRecords struct{ status.Persister }

func (noRecords) UnfinishedJobs(context.Context) ([]status.Job, error) { return nil, nil }

// serveBeside serves what works while the library cannot be read, which why says: people
// sign in, see what is wrong and bring a backup back. Every other call and page answers
// with why. Nothing is searched, and nothing is deleted.
func serveBeside(ctx context.Context, cfg *Config, p *process, why error) (_ *supervision, rerr error) {
	var now accounts.Values
	if err := p.stores.readSignIn(ctx, &now, nil); err != nil {
		return nil, err
	}
	st, err := status.New(ctx, noRecords{})
	if err != nil {
		return nil, errtext.Errorf("could not say what is wrong: %w", err)
	}
	st.Report(status.CodeStore, "", true, nil)
	proxies, certs, err := openTransport(ctx, &cfg.Paths, &now.Reach)
	if err != nil {
		return nil, err
	}
	defer func() { rerr = stopOnError(rerr, func() error { return errors.Join(certs.Close(), proxies.close()) }) }()
	m, err := newMetrics(conditionRead(st), certs.RootExpiry)
	if err != nil {
		return nil, err
	}
	p.stores.sayLocked(st, cfg.Paths.Keys)
	accts, err := newAccounts(ctx, p, proxies.live)
	if err != nil {
		return nil, err
	}
	defer func() { rerr = stopOnError(rerr, func() error { return accts.Run(canceled(ctx)) }) }()
	hosts := newHostList(certs, &now.Reach)
	apply := func(ctx context.Context) error {
		var next accounts.Values
		if e := p.stores.readSignIn(ctx, &next, nil); e != nil {
			return e
		}
		accts.Apply(&next)
		proxies.apply(next.Reach.TrustedProxies)
		return hosts.apply(&next.Reach)
	}
	if err = apply(ctx); err != nil {
		return nil, errtext.Errorf("could not put the settings of the sign-in in force: %w", err)
	}
	api, err := apiBeside(p, accts, st, cfg.Paths.Place)
	if err != nil {
		return nil, err
	}
	o, err := newOutage(httpwire.CodeStoreDamaged, "Sign in as an admin and bring a backup back, or "+repair)
	if err != nil {
		return nil, err
	}
	err = o.say(why)
	if err != nil {
		return nil, err
	}
	https, plain, err := productServers(m, certs, proxies, clientaddr.NewDetector(), api, cfg, o.beside(api))
	if err != nil {
		return nil, err
	}
	damaged := health.NewStatus() // never set: subflux is unwell until its next start
	ports, err := bindListeners(ctx, cfg, certs, opsConfig(cfg.OpsAddr, m, hosts.ops.Load, servingCheck(p.health), append(p.stores.unlocked(), health.Check{Signal: damaged, Reason: "the database of the library does not open"})...))
	if err != nil {
		return nil, err
	}
	parts := append(append(localCommands(&cfg.Paths, p, accts, certs, st), p.stores.keyWatch(cfg.Paths.Keys, p.restart)...), []lifecycle.Part{
		p.httpPart([]httpserver.Served{{Server: https, Listener: ports.https}, {Server: plain, Listener: ports.plain}}, ports.ops),
		{Name: "settings of the sign-in", Run: func(ctx context.Context) error { return p.stores.followSignIn(ctx, apply) }},
		{Name: "damaged library", Run: func(ctx context.Context) error { return putRight(ctx, p.stores.library.PutRight, p.restart) }},
		{Name: "accounts' database", Run: func(ctx context.Context) error { return untilStopped(ctx, nil, p.stores.accounts.Stopped()) }},
		{Name: "what is wrong", Run: func(ctx context.Context) error {
			return watchHealth(ctx, storeHealth(st, p.stores.accounts.State), signInHealth(st, accts.Conditions))
		}},
		{Name: "condition log", Run: func(ctx context.Context) error { return logConditions(ctx, st) }},
		{Name: "trusted proxies", Run: func(ctx context.Context) error {
			return proxies.run(ctx, func(blind bool) { st.Report(status.CodeTrustedProxiesUnverifiable, "", blind, nil) })
		}},
		{Name: "tls certificates", Run: newTLSConditions(certs, st).run},
		{Name: "accounts", Run: accts.Run, Last: true},
	}...)
	return &supervision{parts: parts, close: p.end}, nil
}

// apiBeside are the calls that need no library.
func apiBeside(p *process, accts *accounts.Service, st *status.Store, place string) (*httpwire.API, error) {
	zone := func(context.Context) *time.Location { return time.Local } //nolint:gosmopolitan // the setting cannot be read
	backups, err := settingscalls.NewBackups(&settingscalls.Backups{
		Of: p.stores.backups, Section: p.stores.settings.Backups, Who: who, Restart: p.restart, Place: place,
		Cut:  func(context.Context) (string, error) { return "", nil },
		Zone: func() *time.Location { return zone(context.Background()) },
	})
	if err != nil {
		return nil, err
	}
	p.found = backups.Found
	return buildAPI(p, accts, func(calls *httpwire.Adapter) *httpwire.Table {
		return wirespec.BesideTheLibrary(calls, backups.Adapter())
	}, server.Status(st, zone))
}

// beside answers api's calls, and why for the page and every other call.
func (o *outage) beside(api *httpwire.API) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", *o.page.Load())
	mux.Handle("/.well-known/", api)
	served := map[string]bool{}
	rows := api.Table().Endpoints
	for i := range rows {
		if at := wirespec.Prefix + rows[i].Path; !served[at] {
			served[at] = true
			mux.Handle(at, api)
		}
	}
	return mux
}

// putRight starts subflux again once changed says that the file that did not open is
// another one, since somebody has put it right by hand.
func putRight(ctx context.Context, changed func() bool, again func()) error {
	tick := time.NewTicker(outageRetry)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
		if changed() {
			slog.Info("store.file.changed", "detail", "the file that did not open is another one now, so subflux starts again and opens it")
			again()
			<-ctx.Done()
			return nil
		}
	}
}

// followSignIn applies the settings of the sign-in after each save of them.
func (s *stores) followSignIn(ctx context.Context, apply func(context.Context) error) error {
	saved := make(chan struct{}, 1)
	defer s.accounts.OnSaved(func([]sqlitestore.Change) {
		select {
		case saved <- struct{}{}:
		default:
		}
	})()
	select {
	case saved <- struct{}{}: // for what was saved between the start's read and now
	default:
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-saved:
		}
		if err := apply(ctx); err != nil && ctx.Err() == nil {
			slog.Error("settings.apply.failed", "detail", "the settings of the sign-in are not all in force", "error", errtext.Line(err), "", errtext.Detail(err))
		}
	}
}
