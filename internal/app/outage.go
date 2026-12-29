package app

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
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
	"github.com/cplieger/subflux/internal/wirecodes"
	"github.com/cplieger/subflux/internal/wirespec"
)

// outageRetry is how often the databases are tried again while they do not open,
// for a disk that comes late or gets room.
var outageRetry = 30 * time.Second

// openOrWait opens the databases. While they do not open, the ports answer with why,
// and it tries again; it answers none when ctx ends first. A second subflux on the
// same files is told so at once.
func openOrWait(ctx context.Context, cfg *Config, p *process) (*stores, error) {
	s, err := openStores(ctx, &cfg.Paths, p.providers.Entries)
	switch {
	case err == nil:
		return s, nil
	case ctx.Err() != nil:
		return nil, nil
	case errors.Is(err, errRunning), errors.Is(err, statedb.ErrLocked):
		slog.Error("could not open what subflux keeps", "error", errtext.Line(err), "error_type", errtext.Type(err))
		return nil, err
	}
	var o outage
	served, stop := context.WithCancel(ctx)
	defer stop()
	if err = o.say(err); err != nil {
		return nil, err
	}
	done, err := o.serve(served, cfg, p)
	if err != nil {
		return nil, err
	}
	again := time.NewTicker(outageRetry)
	defer again.Stop()
	for {
		select {
		case err = <-done:
			return nil, err
		case <-again.C:
		}
		s, err = openStores(ctx, &cfg.Paths, p.providers.Entries)
		if err != nil && ctx.Err() == nil {
			err = o.say(err)
		}
		if err == nil && s == nil {
			continue
		}
		stop()
		if err = errors.Join(err, <-done); err != nil || ctx.Err() != nil {
			if s != nil {
				err = errors.Join(err, s.close())
			}
			return nil, err
		}
		return s, nil
	}
}

// outage is what the ports answer while the databases do not open.
type outage struct {
	page atomic.Pointer[http.Handler]
	why  string
}

const outageTitle = "subflux cannot open its database"

// say puts err as the reason, and logs it when it is a new one.
func (o *outage) say(err error) error {
	why := errtext.Line(err)
	if why == o.why {
		return nil
	}
	const repair = "stop the container; docker compose run --rm subflux store help lists the commands"
	slog.Error("could not open what subflux keeps; it tries again by itself, and to repair it, "+repair, "error", why, "error_type", errtext.Type(err), "retry_in", outageRetry)
	words, err := httpwire.NewCatalog(map[errcode.Code]httpwire.Spec{httpwire.CodeAccountsUnavailable: {
		Status: http.StatusServiceUnavailable, NoEffect: true, PreLookup: true, RetryAfter: 5 * time.Second,
		Remediation: "Wait: subflux tries again by itself. If it goes on, " + repair + ".",
	}})
	if err != nil {
		return err
	}
	answer := httpwire.ListenerResponder(words)
	page, err := httpserver.OutagePage(httpserver.OutageConfig{
		Title: outageTitle, App: "subflux", APIPrefix: wirespec.Prefix,
		Notice: "The reason: " + why + ". subflux tries again by itself. To repair it, " + repair + ".",
		Errors: func(w http.ResponseWriter, r *http.Request, _ int, _ errcode.Code, _ string) {
			answer(w, r, http.StatusServiceUnavailable, httpwire.CodeAccountsUnavailable, outageTitle+": "+why)
		},
	})
	if err != nil {
		return err
	}
	o.page.Store(&page)
	o.why = why
	return nil
}

// serve serves the ports until ctx ends: everything answers 503 with why, under the
// names subflux had before, and /metrics has the condition. The HTTP port answers
// too in place of sending people to the HTTPS port, since nobody knows which of them
// come through a proxy.
func (o *outage) serve(ctx context.Context, cfg *Config, p *process) (<-chan error, error) {
	reach := accounts.Reach{Names: lastNames(cfg.Paths.TLSDir)}
	certs, err := openCerts(ctx, &cfg.Paths, &reach)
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
	gate, err := httpserver.HTTPSGate(gateConfig(certs, proxies.set, func() httpserver.CredentialNames { return httpserver.CredentialNames{Cookies: accounts.CookieNames()} }))
	if err != nil {
		return nil, end(err)
	}
	hosts := newHostList(certs, &reach).ops.Load
	ports, err := bindListeners(ctx, cfg, certs, opsConfig(cfg.OpsAddr, m, hosts, health.Check{Signal: p.health, Reason: "a database does not open"}))
	if err != nil {
		return nil, end(err)
	}
	page := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { (*o.page.Load()).ServeHTTP(w, r) })
	server := func(gate httpserver.Middleware) *http.Server {
		return productServer(handler(m, gate, proxies.live, clientaddr.NewDetector(), page))
	}
	done := make(chan error, 1)
	go func() {
		done <- end(httpserver.RunWithOps(ctx, ports.ops, httpserver.Served{Server: server(gate), Listener: ports.https},
			httpserver.Served{Server: server(hosts().Middleware(wirecodes.Refuse())), Listener: ports.plain}))
	}()
	return done, nil
}

// lastNames are the names and addresses in the serving certificate in dir, under
// which subflux answered before; the database that has them does not open.
func lastNames(dir string) (names []string) {
	rest, _ := os.ReadFile(filepath.Join(dir, "leaf.pem"))
	for {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			return slices.DeleteFunc(names, func(n string) bool { return n == tlsFixedName || n == "localhost" })
		}
		if cert, err := x509.ParseCertificate(block.Bytes); err == nil {
			names = append(names, cert.DNSNames...)
			for _, ip := range cert.IPAddresses {
				if !ip.IsLoopback() {
					names = append(names, ip.String())
				}
			}
		}
	}
}
