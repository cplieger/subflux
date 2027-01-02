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

	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/core/sealed"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/sqlitestore/storecmd"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/clientaddr"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/wirecodes"
	"github.com/cplieger/subflux/internal/wirespec"
)

// outageRetry is how often the databases are tried again while they do not open,
// for a disk that comes late or gets room.
var outageRetry = 30 * time.Second

// outageGrace bounds the wait for clients once the databases open: they only read
// why nothing works.
const outageGrace = time.Second

// openOrWait opens the databases. While they do not open, the ports answer with why,
// and it tries again; it answers none when ctx ends first. A second subflux on the
// same files is told so at once, and so is one whose folder nobody has mounted.
func openOrWait(ctx context.Context, cfg *Config, p *process) (*stores, error) {
	before := hasDatabases(&cfg.Paths) // whoever takes them away while it waits gets no new ones
	s, err := openStores(ctx, &cfg.Paths, p.providers.Entries, false)
	if err == nil && s.library.Broken() != nil { // a disk can fail for a moment, so it is tried once more
		err = errors.Join(s.library.Broken(), s.close())
	}
	switch {
	case err == nil:
		return s, nil
	case ctx.Err() != nil:
		return nil, nil
	case errors.Is(err, sqlitestore.ErrNotMounted):
		slog.Error("store.folder.unmounted", "detail", storecmd.Explain("subflux", err))
		return nil, err
	case errors.Is(err, errRunning), errors.Is(err, statedb.ErrLocked):
		slog.Error("store.file.open_failed", "error", errtext.Line(err), "", errtext.Detail(err))
		return nil, err
	}
	o, wrong := newOutage(httpwire.CodeAccountsUnavailable, "subflux tries again by itself. To repair it, "+repair)
	if wrong == nil {
		wrong = o.say(err)
	}
	if wrong != nil {
		return nil, wrong
	}
	served, stop := context.WithCancel(ctx)
	defer stop()
	ports, err := o.serve(served, cfg, p)
	if err != nil {
		return nil, err
	}
	go holdBackups(ctx, &cfg.Paths, p.providers.Entries)
	s, err = o.wait(ctx, cfg, p, before, ports.ended)
	stop()
	<-ports.ended
	switch {
	case s == nil:
		return nil, errors.Join(err, ports.err)
	case ctx.Err() != nil:
		return nil, errors.Join(ports.err, s.close())
	case ports.err != nil: // such as a client that was too slow; the ports are closed
		slog.Warn("app.outage.unclosed", "detail", "the ports that said why did not end well; subflux goes on", "error", errtext.Line(ports.err), "", errtext.Detail(ports.err))
	}
	return s, nil
}

// holdBackups has every backup stay while the databases do not open, and for a day after
// that, also when somebody repairs them with subflux stopped.
func holdBackups(ctx context.Context, paths *Paths, sites []provider.Entry) {
	s := &stores{keys: &sealed.KeyFile{}}
	c, err := s.config(paths, sites)
	if err == nil {
		s.backups, err = c.Backups(paths.Backups, func() *statedb.Store { return nil })
	}
	if err != nil {
		slog.Warn("backup.keep_all.not_noted", "detail", "could not note that every backup stays", "error", errtext.Line(err), "", errtext.Detail(err))
		return
	}
	s.backups.Due(ctx, time.Now(), 0) // the library writes it down
}

// outage is what the ports answer while the databases do not open.
type outage struct {
	page   atomic.Pointer[http.Handler]
	wrong  atomic.Pointer[[]health.Condition]
	answer httpserver.ErrorResponder
	code   errcode.Code
	help   string
	why    string
}

const (
	outageTitle = "subflux cannot open its database"
	repair      = "look that the key file is in its place, or a stop loses the key, and stop the container; docker compose run --rm subflux store help lists the commands"
)

// newOutage answers a program with code and everybody with help, a sentence with no
// full stop.
func newOutage(code errcode.Code, help string) (*outage, error) {
	spec := httpwire.Spec{Status: http.StatusServiceUnavailable, NoEffect: true, Remediation: help + "."}
	if code == httpwire.CodeAccountsUnavailable {
		spec.PreLookup, spec.RetryAfter = true, 5*time.Second
	}
	words, err := httpwire.NewCatalog(map[errcode.Code]httpwire.Spec{code: spec})
	if err != nil {
		return nil, err
	}
	return &outage{answer: httpwire.ListenerResponder(words), code: code, help: help}, nil
}

// say puts err as the reason, and logs it when it is a new one.
func (o *outage) say(err error) error {
	wrong := statedb.Wrong(err)
	o.wrong.Store(&wrong)
	why := errtext.Line(err)
	if why == o.why {
		return nil
	}
	reasons := make([]string, len(wrong))
	for i := range wrong {
		reason, _ := wrong[i].Facts.Text(status.FactReason)
		reasons[i] = wrong[i].ID + " " + reason
	}
	slog.Error("store.file.open_failed", "detail", o.help, "error", why, "", errtext.Detail(err), "reasons", reasons, "retry_in", outageRetry)
	page, err := httpserver.OutagePage(httpserver.OutageConfig{
		Title: outageTitle, App: "subflux", APIPrefix: wirespec.Prefix,
		Notice: "The reason: " + why + ". " + o.help + ".",
		Errors: func(w http.ResponseWriter, r *http.Request, _ int, _ errcode.Code, _ string) {
			o.answer(w, r, http.StatusServiceUnavailable, o.code, outageTitle+": "+why)
		},
	})
	if err != nil {
		return err
	}
	o.page.Store(&page)
	o.why = why
	return nil
}

// wait tries the databases again until they open, and answers none when the ports
// ended first.
func (o *outage) wait(ctx context.Context, cfg *Config, p *process, before bool, ended <-chan struct{}) (*stores, error) {
	again := time.NewTicker(outageRetry)
	defer again.Stop()
	for {
		select {
		case <-ended:
			return nil, nil
		case <-again.C:
		}
		s, err := openStores(ctx, &cfg.Paths, p.providers.Entries, before)
		if err == nil {
			return s, nil
		}
		if ctx.Err() != nil {
			continue // the ports end too
		}
		if wrong := o.say(err); wrong != nil {
			return nil, wrong
		}
	}
}

// outagePorts are the ports that say why; err is why they ended, there once ended is
// closed.
type outagePorts struct {
	ended chan struct{}
	err   error
}

// serve serves the ports until ctx ends: everything answers 503 with why, under the
// names subflux had before, and /metrics has the condition. The HTTP port answers
// too in place of sending people to the HTTPS port, since nobody knows which of them
// come through a proxy.
func (o *outage) serve(ctx context.Context, cfg *Config, p *process) (*outagePorts, error) {
	reach := accounts.Reach{Names: lastNames(cfg.Paths.TLSDir)}
	certs, err := openCerts(ctx, &cfg.Paths, &reach)
	if err != nil {
		return nil, err
	}
	proxies := newProxySet(ctx, nil)
	end := func(err error) error { return errors.Join(err, certs.Close(), proxies.close()) }
	m, err := newMetrics(p.failures, func(context.Context) ([]health.Condition, map[string][]string, error) {
		return *o.wrong.Load(), nil, nil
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
	out := &outagePorts{ended: make(chan struct{})}
	go func() {
		defer close(out.ended)
		grace := []httpserver.RunOption{httpserver.WithShutdownGrace(outageGrace)}
		out.err = end(httpserver.RunWithOps(ctx, ports.ops, httpserver.Served{Server: server(gate), Listener: ports.https, Options: grace},
			httpserver.Served{Server: server(hosts().Middleware(wirecodes.Refuse())), Listener: ports.plain, Options: grace}))
	}()
	return out, nil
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
