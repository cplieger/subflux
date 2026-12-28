// Package app is subflux's composition root: the one boot path, the
// supervision of every long-running component, and the drain.
package app

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"time"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/measure/v3"
	"github.com/cplieger/go/slogx"
	"github.com/cplieger/subflux/internal/accountdb"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/adminsock"
	"github.com/cplieger/subflux/internal/backup"
	"github.com/cplieger/subflux/internal/buildinfo"
	"github.com/cplieger/subflux/internal/clientaddr"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/mediarefresh"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/obs"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/providers"
	"github.com/cplieger/subflux/internal/scan"
	"github.com/cplieger/subflux/internal/server"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/tmdbcatalogue"
)

// Paths are the files the process reads and writes.
type Paths struct {
	Config string
	// Store is the folder of the library's database, which holds nothing else.
	Store string
	// Backups is the folder of its backups, which also says where a person has sent
	// them.
	Backups string
	// Accounts is the file of the people who sign in, with Accounts + ".lock"
	// beside it.
	Accounts string
	// Socket is the admin socket the local commands call, in a directory
	// of its own.
	Socket string
	// TLSDir is the private directory of the local root and the serving
	// certificate; TrustBundle is the public bundle a client trusts.
	TLSDir, TrustBundle string
}

// DefaultPaths are the container layout.
var DefaultPaths = Paths{
	Config: "/config/config.yaml", Store: "/config/sqlite-live", Backups: "/config/backups", Accounts: "/config/accounts.bolt",
	Socket: adminsock.Path, TLSDir: "/config/tls", TrustBundle: "/config/tls-public/bundle.pem",
}

func (p *Paths) store() statedb.Config {
	return statedb.Config{Dir: p.Store, Version: buildinfo.Version(), Answer: server.JobAnswer}
}

// StoreCommand runs args on the library's database while subflux is stopped: check
// it, make a backup, or bring one back. It answers the exit code.
func StoreCommand(ctx context.Context, p *Paths, args []string, stdout, stderr io.Writer) int {
	return statedb.Command(ctx, p.store(), p.Backups, args, stdout, stderr)
}

// Config is what Run boots from. Every field but Paths is optional.
type Config struct {
	// HTTPS, when set, is a bound TCP listener serve serves TLS on in place
	// of binding the HTTPS port (tests).
	HTTPS net.Listener
	// Plain, when set, is a bound TCP listener serve serves the HTTP port on
	// in place of binding it (tests).
	Plain net.Listener
	// Ops, when set, receives the ops listener's bound address, nil when
	// OpsAddr is blank (tests).
	Ops func(net.Addr)
	// LogOutput is where the process logs; nil is stderr.
	LogOutput io.Writer
	// Routes, when set, adds routes to the mux before serving (tests).
	Routes func(*http.ServeMux)
	// Settings, when set, receives the settings service once it is built, so
	// a test can save through it.
	Settings func(*settings.Service)
	// Health, when set, receives the health verdict once it is built
	// (tests).
	Health func(*health.Status)
	// Gather, when set, receives the metrics registry's Gather (tests).
	Gather func(func(context.Context) ([]measure.Family, error))
	// Status, when set, receives the status store once it is built (tests).
	Status func(*status.Store)
	// Accounts, when set, receives the account service once it is built,
	// before boot activates the loaded settings (tests).
	Accounts func(*accounts.Service)
	// Scanner, when set, receives the media sources' Scanner once the first
	// Active settings build it (tests).
	Scanner func(*scan.Scanner)
	// Store, when set, receives the open state store (tests).
	Store func(*statedb.Store)
	// AccountStore, when set, receives the open accounts (tests).
	AccountStore func(*accountdb.Store)
	// Writer, when set, receives the media writer once it is built (tests).
	Writer func(*mediawrite.Writer)
	// SourcesApply, when set, runs before the media sources apply each
	// settings commit after boot, and that apply waits for it to return
	// (tests).
	SourcesApply func(context.Context)
	// Orders, when set, replaces the order catalogues of a metadata
	// section (tests).
	Orders func(tmdbcatalogue.Config) []mediasource.OrderCatalogue
	// OpsAddr is the ops listener's address (OpsAddr reads it from
	// OPS_LISTEN_ADDR); blank opens no ops listener.
	OpsAddr string
	Paths   Paths
}

// The HTTP server's bounds; a streaming route clears its own write deadline
// through http.ResponseController.
const (
	readHeaderTimeout = 10 * time.Second
	writeTimeout      = 60 * time.Second
	maxHeaderBytes    = 64 << 10
)

// The process's address, budgets and read bound; tests shorten them.
var (
	httpsAddr = ":8374"
	plainAddr = ":8373"
	// drainBudget is the whole shutdown, both phases, below compose's 10 s
	// stop grace.
	drainBudget = 8 * time.Second
	// httpGrace bounds the first phase: the producers, HTTP shutdown among
	// them, and the settings service.
	httpGrace   = 5 * time.Second
	readTimeout = 10 * time.Second
)

// activateFunc makes a parsed configuration live in the store.
type activateFunc = func(context.Context, settings.Active) error

// Test seams: what status persists through, the activate function boot
// and every Save call, and the method guard each activation runs.
var (
	statusPersister = func(s *statedb.Store) status.Persister { return s }
	wrapActivate    = func(f activateFunc) activateFunc { return f }
	wrapGuard       = func(g accountdb.MethodGuard) accountdb.MethodGuard { return g }
)

// Run boots and serves until ctx ends or a component returns, then drains.
// It returns a boot failure (the store, the activation of the loaded
// configuration, the TLS certificates and the TCP bind included), the component's return that
// began the drain ("<name> exited" when it returned nil), or a drain
// overrun; nil when ctx's end began the drain. The store stays open after an
// overrun, for a request or job still on it. cmd/subflux exits 1 on any
// error.
func Run(ctx context.Context, cfg Config) error {
	table := providers.New()
	reg := registries(table, cfg.Paths.Store)
	snap := settings.Load(cfg.Paths.Config, reg)
	level, format := setupLogging(snap, cfg.LogOutput)
	logLoad(snap)
	if err := checkListenAddrs(cfg.HTTPS, cfg.Plain, cfg.OpsAddr); err != nil {
		slog.Error("the listener addresses are refused", "error", errtext.Line(err), "error_type", errtext.Type(err))
		return err
	}
	proxy, err := outboundProxy()
	if err != nil {
		slog.Error("the outbound proxy settings are refused", "error", errtext.Line(err), "error_type", errtext.Type(err))
		return err
	}
	verdict := health.NewStatus()
	hand(cfg.Health, verdict)

	store, accts, err := openStores(ctx, &cfg.Paths)
	if err != nil {
		return err
	}
	sv, err := serve(ctx, &cfg, &process{snap: snap, registries: reg, providers: table, store: store, accounts: accts, health: verdict, level: level, format: format, proxy: proxy})
	if err != nil {
		return errors.Join(err, closeStores(store, accts))
	}
	verdict.Set(true)
	sv.beginDrain = verdict.BeginDrain
	return supervise(ctx, sv)
}

// openStores opens the library's database and the accounts', or neither.
func openStores(ctx context.Context, paths *Paths) (store *statedb.Store, accts *accountdb.Store, err error) {
	store, err = statedb.Open(ctx, paths.store())
	if err != nil {
		slog.Error("could not open the state store", "error", errtext.Line(err), "error_type", errtext.Type(err))
		return nil, nil, err
	}
	accts, err = accountdb.Open(paths.Accounts)
	if err != nil {
		slog.Error("could not open the accounts", "error", errtext.Line(err), "error_type", errtext.Type(err))
		return nil, nil, errors.Join(err, closeStores(store, nil))
	}
	return store, accts, nil
}

// closeTimeout bounds the end of a database whose reads do not.
const closeTimeout = 5 * time.Second

func closeStores(store *statedb.Store, accts *accountdb.Store) error {
	ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
	defer cancel()
	err := store.Close(ctx)
	if accts != nil {
		err = errors.Join(err, accts.Close())
	}
	return err
}

// process is what Run sets up before serve: the loaded snapshot, the
// registries and provider table it was parsed with, the open databases, the
// health verdict, the log handler's level and format, and the outbound proxy
// every outbound client takes.
type process struct {
	health     *health.Status
	proxy      proxyFunc
	providers  *providers.Table
	store      *statedb.Store
	accounts   *accountdb.Store
	level      *slog.LevelVar
	snap       settings.Snapshot
	registries settings.Registries
	format     slogx.Format
}

// newMetrics builds the registry serve serves, read as its condition
// family's read and rootExpiry as the TLS root's expiry; the sources loop
// adds each Scanner's series to it.
func newMetrics(read func(context.Context) ([]health.Condition, map[string][]string, error), rootExpiry func() time.Time) (*obs.Metrics, error) {
	m := obs.New()
	if err := m.Register(obs.ConditionCollector(status.Codes, read), obs.TLSRootExpiry(rootExpiry)); err != nil {
		return nil, err
	}
	return m, nil
}

// conditionRead is st's derive read in the collector's shape; the in-memory
// store has no read that can fail.
func conditionRead(st *status.Store) func(context.Context) ([]health.Condition, map[string][]string, error) {
	return func(context.Context) ([]health.Condition, map[string][]string, error) {
		active, configured := st.Conditions()
		return active, configured, nil
	}
}

// serve builds every component over the open store, opens the TLS
// certificates and binds the HTTPS port, the HTTP port and the ops listener,
// returning the supervision Run drains; on an error nothing is running.
func serve(ctx context.Context, cfg *Config, p *process) (_ *supervision, rerr error) {
	store := p.store
	st, err := status.New(ctx, statusPersister(store))
	if err != nil {
		slog.Error("could not open the job records", "error", errtext.Line(err), "error_type", errtext.Type(err))
		return nil, err
	}
	hand(cfg.Status, st)
	loaded, _ := p.snap.Server()
	proxies, certs, err := openTransport(ctx, &cfg.Paths, loaded, st)
	if err != nil {
		return nil, err
	}
	defer func() { rerr = stopOnError(rerr, func() error { return errors.Join(certs.Close(), proxies.close()) }) }()
	hosts := newHostList(certs, st, loaded)
	tlsConds := newTLSConditions(certs, st)
	m, err := newMetrics(conditionRead(st), certs.RootExpiry)
	if err != nil {
		return nil, err
	}
	det := clientaddr.NewDetector()
	hand(cfg.Gather, m.Registry().Gather)
	hand(cfg.Store, store)
	hand(cfg.AccountStore, p.accounts)
	refresher := mediarefresh.New(mediarefresh.Deps{Store: store, Logger: slog.Default()})
	live := newLiveSources(refresher, mediawrite.Deps{Store: store, Alerts: st, Policy: store.Policy, Logger: slog.Default()})
	writer := live.writer
	hand(cfg.Writer, writer)
	// accts is built after the settings service its getters read; activate,
	// activateAuth and the save check call it only from svc.Boot and
	// svc.Save, after it is set.
	var accts *accounts.Service
	guard := func() accountdb.MethodGuard { return wrapGuard(accts.MethodGuard()) }
	methods := func(ctx context.Context, c accounts.Config) []formschema.FieldError {
		return accts.PreCheckMethods(ctx, c)
	}
	retired := &retirements{}
	activate := wrapActivate(newActivate(store, p.accounts, st, writer, guard, retired, proxies, hosts))
	deps := sourceDeps(slog.Default(), cfg.Paths.Store, p.proxy)
	svc := settings.NewService(cfg.Paths.Config, p.registries, p.snap, activate, newActivateAuth(p.accounts, guard), saveCheck(deps, methods))
	hand(cfg.Settings, svc)
	if accts, err = newAccounts(ctx, p.accounts, svc, m, p.proxy, proxies.live); err != nil {
		slog.Error("could not build the account service", "error", errtext.Line(err), "error_type", errtext.Type(err))
		return nil, err
	}
	hand(cfg.Accounts, accts)
	backups := backup.New(backup.Deps{Open: func(keep int) (*statedb.Backups, error) { return store.Backups(cfg.Paths.Backups, keep) }, Status: st, Metrics: m, Logger: slog.Default(), Config: func() backup.Config {
		a, _ := svc.Snapshot().Active()
		return a.Backup
	}})
	sock := adminsock.New(adminsock.Deps{Accounts: accts, Settings: passwordLogin{svc}, Store: store, Certs: certs, Logger: slog.Default()})
	orders := orderCatalogues(cfg.Orders)
	if orders == nil {
		orders = catalogues(deps, store)
	}
	sources := newSourcesLoop(&sourcesWiring{
		snapshot: svc.Snapshot, deps: deps, orders: orders, store: store, key: p.accounts.FingerprintKey, status: st, metrics: m,
		live: live, built: cfg.Scanner, beforeApply: cfg.SourcesApply, retired: retired,
	})
	// A failure from here on returns before the drain could stop accts or
	// close the sources.
	defer func() {
		if rerr != nil {
			sources.closeSet()
			rerr = errors.Join(rerr, accts.Run(canceled(ctx)))
		}
	}()
	if bootErr := bootSettings(ctx, svc, sources); bootErr != nil {
		return nil, bootErr
	}
	m.SetConfigMode(modeName(svc.Snapshot()))
	bootAuth, _ := svc.Booted().Auth()
	st.Report(status.CodeAuthDisabled, "", accounts.BypassEnabled(bootAuth), nil)
	loop := &changeLoop{
		svc: svc, level: p.level, metrics: m, alerts: st, exposure: det, applied: sources.signal,
		running: p.format, bootBypass: accounts.BypassEnabled(bootAuth),
	}
	loop.server, loop.serverOK = svc.Snapshot().Server()
	loop.reconcileRestart(svc.Snapshot())

	https, plain, err := productServers(m, certs, proxies, det, cfg)
	if err != nil {
		return nil, err
	}
	ports, err := bindListeners(ctx, cfg, certs, opsConfig(cfg.OpsAddr, m, svc.Snapshot, healthChecks(p.health, svc), readyChecks(p.health)))
	if err != nil {
		return nil, err
	}
	producers := []component{
		httpProducer([]httpserver.Served{{Server: https, Listener: ports.https}, {Server: plain, Listener: ports.plain}}, ports.ops, p.health.BeginDrain),
		{name: "settings change loop", run: loop.run},
		{name: "media sources", run: sources.run},
		{name: "media refresh", run: refresher.Run},
		{name: "backups", run: backups.Run},
		{name: "state store", run: func(ctx context.Context) error { return untilStopped(ctx, store) }},
		{name: "store health", run: func(ctx context.Context) error {
			return storeHealth(ctx, func() statedb.WriteHealth { return bothHealth(store, p.accounts) }, st)
		}},
		{name: "trusted proxies", run: proxies.run},
		{name: "tls certificates", run: tlsConds.run},
	}
	if sockLn, ok := listenAdminSocket(cfg.Paths.Socket, st); ok {
		producers = append(producers, component{name: "admin socket", run: func(ctx context.Context) error { return sock.Serve(ctx, sockLn) }})
	}
	slog.Info("HTTP server listening", "https_addr", ports.https.Addr().String(), "http_addr", ports.plain.Addr().String(), "ops_listener", ports.ops.Addr() != nil)
	return &supervision{
		producers: producers,
		sinks: []component{
			{name: "job records", run: st.Run},
			{name: "media writer", run: writer.Run, outstanding: writer.Outstanding},
			{name: "accounts", run: accts.Run},
		},
		shutdownSettings: svc.Shutdown,
		secrets:          func() []string { return configuredSecrets(svc.Snapshot(), p.registries) },
		closeProviders:   p.providers.Close,
		closeStore:       func() error { return closeStores(store, p.accounts) },
		drainBudget:      drainBudget,
		httpGrace:        httpGrace,
	}, nil
}

// configuredSecrets lists every configured secret in snap's Active
// settings: the auth section's, the TMDB token, and the Secret values of
// every source and provider entry by the schemas reg registers.
func configuredSecrets(snap settings.Snapshot, reg settings.Registries) []string {
	a, ok := snap.Active()
	if !ok {
		return nil
	}
	out := accounts.Secrets(a.Auth)
	if t := a.Metadata.Token(); t != "" {
		out = append(out, t)
	}
	for i := range a.Sources {
		c := &a.Sources[i]
		if k := slices.IndexFunc(reg.Sources, func(k mediasource.AdapterKind) bool { return k.Type == c.Type }); k >= 0 {
			out = appendSecrets(out, reg.Sources[k].Schema, c.Values)
		}
	}
	for i := range a.Providers {
		c := &a.Providers[i]
		if k := slices.IndexFunc(reg.Providers, func(e provider.Entry) bool { return e.ID == c.ID }); k >= 0 {
			out = appendSecrets(out, reg.Providers[k].Schema, c.Values)
		}
	}
	return out
}

func appendSecrets(out []string, schema formschema.Schema, vals formschema.Values) []string {
	for _, f := range schema.Fields {
		if _, set := vals[f.Key]; f.Kind == formschema.Secret && set {
			if v := vals.Secret(f.Key); v != "" {
				out = append(out, v)
			}
		}
	}
	return out
}

// bootSettings activates the loaded settings through svc.Boot, which may turn them
// Failed on a method guard refusal, and builds the media sources over the
// settings then in force when they are Active; either error fails boot.
func bootSettings(ctx context.Context, svc *settings.Service, sources *sourcesLoop) error {
	if err := svc.Boot(ctx); err != nil {
		slog.Error("could not activate the loaded settings", "error", errtext.Line(err), "error_type", errtext.Type(err))
		return errtext.Errorf("could not activate the loaded settings: %w", err)
	}
	if _, ok := svc.Snapshot().Active(); !ok {
		return nil
	}
	if err := sources.apply(ctx); err != nil {
		slog.Error("could not build the media sources", "error", errtext.Line(err), "error_type", errtext.Type(err))
		return errtext.Errorf("could not build the media sources: %w", err)
	}
	return nil
}

// The product ports' names in httpserver's listener calls, since no setting
// holds their addresses.
const (
	httpsListener = "the HTTPS port"
	plainListener = "the HTTP port"
)

// tlsFixedName is the DNS name every serving certificate carries, the TLS
// server name a proxy on another machine sends.
const tlsFixedName = "subflux.internal"

// productServers are the HTTPS and the HTTP port's servers over the page
// and cfg's routes, each behind its gate; the HTTP port's redirects to the
// HTTPS port's number.
func productServers(m *obs.Metrics, certs *httpserver.Certs, proxies *proxySet, det *clientaddr.Detector, cfg *Config) (https, plain *http.Server, err error) {
	port, err := listenPort(cfg.HTTPS, httpsAddr)
	if err != nil {
		return nil, nil, err
	}
	gc := gateConfig(certs, proxies.set)
	httpsGate, err := httpserver.HTTPSGate(gc)
	if err != nil {
		return nil, nil, err
	}
	httpGate, err := httpserver.HTTPGate(gc, port)
	if err != nil {
		return nil, nil, err
	}
	mux := productMux(cfg.Routes)
	return productServer(handler(m, httpsGate, proxies.live, det, mux)), productServer(handler(m, httpGate, proxies.live, det, mux)), nil
}

// productServer is one product port's server over h.
func productServer(h http.Handler) *http.Server {
	srv := httpserver.New(h, httpserver.WithSlogErrorLog(slog.LevelWarn))
	srv.ReadTimeout = readTimeout
	srv.ReadHeaderTimeout = readHeaderTimeout
	srv.WriteTimeout = writeTimeout
	srv.MaxHeaderBytes = maxHeaderBytes
	return srv
}

// listenAddr is ln's address when set, else def.
func listenAddr(ln net.Listener, def string) string {
	if ln != nil {
		return ln.Addr().String()
	}
	return def
}

// listenPort is the port number of listenAddr(ln, def).
func listenPort(ln net.Listener, def string) (int, error) {
	_, port, err := net.SplitHostPort(listenAddr(ln, def))
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(port)
}

// openTransport builds the trusted-proxy set over srv's entries, then opens
// the certificates under paths for srv's authority list; on an error the set
// is closed.
func openTransport(ctx context.Context, paths *Paths, srv settings.Server, st *status.Store) (*proxySet, *httpserver.Certs, error) {
	proxies := newProxySet(ctx, srv.TrustedProxies(), st)
	certs, err := openCerts(ctx, paths, srv)
	if err != nil {
		return nil, nil, errors.Join(err, proxies.close())
	}
	return proxies, certs, nil
}

// openCerts opens the local root and the serving certificate under paths
// for srv's authority list. A root refusal is answered in subflux's words
// and logged with the file names and fingerprints it names.
func openCerts(ctx context.Context, paths *Paths, srv settings.Server) (*httpserver.Certs, error) {
	a, _ := srv.Authorities()
	certs, err := httpserver.OpenCerts(ctx, httpserver.CertConfig{
		Dir: paths.TLSDir, TrustBundleFile: paths.TrustBundle, FixedName: tlsFixedName, Logger: slog.Default(),
	}, a)
	if err == nil {
		return certs, nil
	}
	said := adminsock.RootError(err)
	if r := adminsock.RootRefusalOf(err); r != nil {
		slog.Error("could not open the TLS certificates", "error", errtext.Line(said), "error_type", errtext.Type(err), "refusal", r)
	} else {
		slog.Error("could not open the TLS certificates", "error", errtext.Line(said), "error_type", errtext.Type(err))
	}
	return nil, errtext.Errorf("could not open the TLS certificates: %w", said)
}

// listenHTTPS is ln serving TLS from certs, or the HTTPS port bound when ln
// is nil.
func listenHTTPS(ctx context.Context, ln net.Listener, certs *httpserver.Certs) (net.Listener, error) {
	if ln != nil {
		return tls.NewListener(ln, certs.TLSConfig()), nil
	}
	ln, err := httpserver.ListenTLS(ctx, httpserver.ListenSetting{Name: httpsListener, Addr: httpsAddr}, certs)
	if err != nil {
		slog.Error("could not bind the HTTPS port", "error", errtext.Line(err), "error_type", errtext.Type(err))
		return nil, errtext.Errorf("could not bind the HTTPS port: %w", err)
	}
	return ln, nil
}

// listenPlain is ln, or the HTTP port bound when ln is nil.
func listenPlain(ctx context.Context, ln net.Listener) (net.Listener, error) {
	if ln != nil {
		return ln, nil
	}
	ln, err := httpserver.Listen(ctx, httpserver.ListenSetting{Name: plainListener, Addr: plainAddr})
	if err != nil {
		slog.Error("could not bind the HTTP port", "error", errtext.Line(err), "error_type", errtext.Type(err))
		return nil, errtext.Errorf("could not bind the HTTP port: %w", err)
	}
	return ln, nil
}

// boundPorts are the listeners serve hands RunWithOps.
type boundPorts struct {
	https, plain net.Listener
	ops          *httpserver.Ops
}

// bindListeners binds the HTTPS port, the HTTP port, then the ops listener
// of oc; on an error none is open.
func bindListeners(ctx context.Context, cfg *Config, certs *httpserver.Certs, oc httpserver.OpsConfig) (boundPorts, error) {
	https, err := listenHTTPS(ctx, cfg.HTTPS, certs)
	if err != nil {
		return boundPorts{}, err
	}
	plain, err := listenPlain(ctx, cfg.Plain)
	if err != nil {
		return boundPorts{}, errors.Join(err, https.Close())
	}
	ops, err := httpserver.ListenOps(ctx, oc)
	if err != nil {
		slog.Error("could not bind the ops port", "setting", OpsAddrSetting, "error", errtext.Line(err), "error_type", errtext.Type(err))
		return boundPorts{}, errors.Join(errtext.Errorf("could not bind the ops listener (%s): %w", OpsAddrSetting, err), https.Close(), plain.Close())
	}
	if cfg.Ops != nil {
		cfg.Ops(ops.Addr())
	}
	return boundPorts{https: https, plain: plain, ops: ops}, nil
}

// checkListenAddrs refuses an ops address that would share a product port's
// socket (https's or plain's address when set, httpsAddr or plainAddr
// otherwise). The refusal names the setting and that port, not the ops value.
func checkListenAddrs(https, plain net.Listener, opsAddr string) error {
	for _, p := range []struct{ name, addr string }{
		{httpsListener, listenAddr(https, httpsAddr)},
		{plainListener, listenAddr(plain, plainAddr)},
	} {
		if httpserver.CheckListenAddrs(
			httpserver.ListenSetting{Name: p.name, Addr: p.addr},
			httpserver.ListenSetting{Name: OpsAddrSetting, Addr: opsAddr},
		) != nil {
			return listenClash(p.name, p.addr, opsAddr)
		}
	}
	return nil
}

// listenClash is the refusal of an ops address sharing the socket of the
// product port name listens on at addr.
func listenClash(name, addr, opsAddr string) error {
	_, port, _ := net.SplitHostPort(addr)
	if host, _, err := net.SplitHostPort(httpserver.ListenAddr(opsAddr, "")); err == nil && host != "" {
		if _, err := netip.ParseAddr(host); err != nil {
			return errtext.Errorf(OpsAddrSetting+" and %s would listen on one socket at port %s: give "+OpsAddrSetting+
				" another port, or set its host as an IP literal, since a host name may resolve to %s's address", errtext.Own(name), errtext.Numeric(port), errtext.Own(name))
		}
	}
	return errtext.Errorf(OpsAddrSetting+" and %s would listen on one socket at port %s: give "+OpsAddrSetting+" another port", errtext.Own(name), errtext.Numeric(port))
}

// listenAdminSocket sets up the admin socket at path. A failure logs ERROR
// and raises admin_socket, and boot continues without the local commands.
func listenAdminSocket(path string, st *status.Store) (net.Listener, bool) {
	ln, err := adminsock.Listen(path, slog.Default())
	if err != nil {
		slog.Error("could not set up the admin socket; the local commands are unavailable", "error", errtext.Line(err), "error_type", errtext.Type(err))
		st.Report(status.CodeAdminSocket, "", true, nil)
		return nil, false
	}
	return ln, true
}

// authHTTPTimeout bounds each breached-password and OIDC call.
const authHTTPTimeout = 10 * time.Second

// authClient is the client for the breached-password and OIDC calls; a nil
// proxy dials direct.
func authClient(proxy proxyFunc) *http.Client {
	return httpclient.New(authHTTPTimeout, httpclient.WithProxy(proxy))
}

// hand calls a test hook of Config with v, a nil hook skipped.
func hand[T any](hook func(T), v T) {
	if hook != nil {
		hook(v)
	}
}

// stopOnError is err joined with stop's error when err is set, for a defer
// that stops what a failed serve started; nil stays nil and stop never runs.
func stopOnError(err error, stop func() error) error {
	if err == nil {
		return nil
	}
	return errors.Join(err, stop())
}

// newAccounts builds the account service over store, its getters reading
// svc's snapshot in force, disable_auth svc's booted one and the client
// address the trusted set in force resolves.
func newAccounts(ctx context.Context, store *accountdb.Store, svc *settings.Service, m *obs.Metrics, proxy proxyFunc, trusted func() []netip.Prefix) (*accounts.Service, error) {
	secrets, err := store.AuthSecrets(ctx)
	if err != nil {
		return nil, err
	}
	return accounts.New(ctx, accounts.Deps{
		Store:   store.Accounts(),
		Secrets: secrets,
		Config:  func() (accounts.Config, bool) { return svc.Snapshot().Auth() },
		ServerParsed: func() bool {
			_, ok := svc.Snapshot().Server()
			return ok
		},
		Resolver:  func() clientaddr.Resolver { return clientaddr.New(trusted()) },
		Forwarder: httpserver.NewForwarderCheck().IsForwarder,
		Metrics:   m,
		Breach:    authClient(proxy),
		OIDC:      authClient(proxy),
		Logger:    slog.Default(),
		Boot: func() accounts.Config {
			c, _ := svc.Booted().Auth()
			return c
		},
	})
}

// canceled is a context already ended, carrying ctx's values: a component's
// Run handed it stops at once.
func canceled(ctx context.Context) context.Context {
	c, cancel := context.WithCancel(context.WithoutCancel(ctx))
	cancel()
	return c
}

// modeName is snap's mode as config_mode labels it.
func modeName(snap settings.Snapshot) string {
	b, err := snap.Mode().MarshalText()
	if err != nil {
		return ""
	}
	return string(b)
}
