package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/cplieger/go/errcode"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/clientaddr"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/wirespec"
)

// outageRetry is how often the databases are tried again while they do not open,
// for a disk that comes late or gets room.
var outageRetry = 30 * time.Second

// storeHelp is how a person repairs a database that does not open.
const storeHelp = "stop the container and run docker compose run --rm subflux store help"

// openOrWait opens the databases. While they do not open, the ports answer with why,
// and it tries again; it answers none when ctx ends first. A second subflux on the
// same files is told so at once.
func openOrWait(ctx context.Context, cfg *Config, p *process) (*stores, error) {
	var said string
	var done <-chan error
	stop := func() error { return nil }
	again := time.NewTicker(outageRetry)
	defer again.Stop()
	for {
		s, err := openStores(ctx, &cfg.Paths, p.providers.Entries)
		inUse := errors.Is(err, errRunning) || errors.Is(err, statedb.ErrLocked)
		switch line := errtext.Line(err); {
		case err == nil:
			return s, stop()
		case ctx.Err() != nil:
			return nil, stop()
		case inUse && said == "":
			slog.Error("could not open what subflux keeps", "error", line, "error_type", errtext.Type(err))
			return nil, err
		case !inUse && line != said:
			slog.Error("could not open what subflux keeps; it tries again by itself, and to repair it, "+storeHelp, "error", line, "error_type", errtext.Type(err), "retry_in", outageRetry)
			said = line
			if err := stop(); err != nil {
				return nil, err
			}
			served, end := context.WithCancel(ctx)
			ended, err := serveOutage(served, cfg, p, line)
			if err != nil {
				end()
				return nil, err
			}
			done, stop = ended, func() error { end(); return <-ended }
		}
		select {
		case err := <-done:
			return nil, err
		case <-again.C:
		}
	}
}

// serveOutage serves the ports while the databases do not open because of why, until ctx
// ends. Everything answers 503 with why, under every name, since the allowed names
// are in there too, and /metrics has the condition.
func serveOutage(ctx context.Context, cfg *Config, p *process, why string) (<-chan error, error) {
	certs, err := openCerts(ctx, &cfg.Paths, &accounts.Reach{})
	if err != nil {
		return nil, err
	}
	proxies := newProxySet(ctx, nil)
	end := func(err error) error { return errors.Join(err, certs.Close(), proxies.close()) }
	m, err := newMetrics(func(context.Context) ([]health.Condition, map[string][]string, error) {
		return []health.Condition{{Code: string(status.CodeStore)}}, nil, nil
	}, certs.RootExpiry)
	if err != nil {
		return nil, end(err)
	}
	const title = "subflux cannot open its database"
	words, err := httpwire.NewCatalog(map[errcode.Code]httpwire.Spec{httpwire.CodeAccountsUnavailable: {
		Status: http.StatusServiceUnavailable, NoEffect: true, PreLookup: true, RetryAfter: 5 * time.Second,
		Remediation: "Wait: subflux tries again by itself. If it goes on, " + storeHelp + ".",
	}})
	if err != nil {
		return nil, end(err)
	}
	answer := httpwire.ListenerResponder(words)
	refuse := func(w http.ResponseWriter, r *http.Request, _ int, _ errcode.Code, _ string) {
		answer(w, r, http.StatusServiceUnavailable, httpwire.CodeAccountsUnavailable, title+": "+why)
	}
	page, err := httpserver.OutagePage(httpserver.OutageConfig{
		Title: title, App: "subflux", APIPrefix: wirespec.Prefix, Errors: refuse,
		Notice: "The reason: " + why + ". subflux tries again by itself. To repair it, " + storeHelp + ".",
	})
	if err != nil {
		return nil, end(err)
	}
	names := func() httpserver.CredentialNames { return httpserver.CredentialNames{Cookies: accounts.CookieNames()} }
	https, plain, err := productServers(m, gateConfig(certs, proxies.set, names, refuse), proxies, clientaddr.NewDetector(), page, cfg)
	if err != nil {
		return nil, end(err)
	}
	ports, err := bindListeners(ctx, cfg, certs, opsConfig(cfg.OpsAddr, m, newHostList(certs, &accounts.Reach{}).ops.Load, servingCheck(p.health)))
	if err != nil {
		return nil, end(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- end(httpserver.RunWithOps(ctx, ports.ops, httpserver.Served{Server: https, Listener: ports.https}, httpserver.Served{Server: plain, Listener: ports.plain}))
	}()
	return done, nil
}
