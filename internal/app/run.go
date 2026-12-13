// Package app is subflux's composition root: the one boot path, the
// supervision of every long-running component, and the drain.
package app

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"time"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/measure/v3"
	"github.com/cplieger/go/slogx"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/adminsock"
	"github.com/cplieger/subflux/internal/backup"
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
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/tmdbcatalogue"
)

// Paths are the files the process reads and writes.
type Paths struct {
	Config string
	// Store is the state file; statedb locks Store + ".lock" beside it.
	Store string
	// Socket is the admin socket the local commands call, in a directory
	// of its own.
	Socket string
}

// DefaultPaths are the container layout.
var DefaultPaths = Paths{
	Config: "/config/config.yaml", Store: "/config/subflux.bolt",
	Socket: adminsock.Path,
}

// Config is what Run boots from. Every field but Paths is optional.
type Config struct {
	// Listener, when set, replaces binding the HTTP port (tests).
	Listener net.Listener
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
	listenAddr = ":8374"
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
	wrapGuard       = func(g statedb.MethodGuard) statedb.MethodGuard { return g }
)

// Run boots and serves until ctx ends or a component returns, then drains.
// It returns a boot failure (the store, the activation of the loaded
// configuration and the TCP bind included), the component's return that
// began the drain ("<name> exited" when it returned nil), or a drain
// overrun; nil when ctx's end began the drain. The store stays open after an
// overrun, for a request or job still on it. cmd/subflux exits 1 on any
// error.
func Run(ctx context.Context, cfg Config) error { //nolint:gocritic // hugeParam: callers build Config inline and Run reads it once
	table := providers.New()
	reg := registries(table, cfg.Paths.Store)
	snap := settings.Load(cfg.Paths.Config, reg)
	level, format := setupLogging(snap, cfg.LogOutput)
	logLoad(snap)
	if err := checkListenAddrs(cfg.Listener, cfg.OpsAddr); err != nil {
		slog.Error("the listener addresses are refused", "error", errtext.Line(err), "error_type", errtext.Type(err))
		return err
	}
	proxy, err := outboundProxy()
	if err != nil {
		slog.Error("the outbound proxy settings are refused", "error", errtext.Line(err), "error_type", errtext.Type(err))
		return err
	}
	verdict := health.NewStatus()
	if cfg.Health != nil {
		cfg.Health(verdict)
	}

	store, err := statedb.Open(cfg.Paths.Store)
	if err != nil {
		slog.Error("could not open the state store", "path", cfg.Paths.Store, "error", errtext.Line(err), "error_type", errtext.Type(err))
		return err
	}
	sv, err := serve(ctx, &cfg, &process{snap: snap, registries: reg, providers: table, store: store, health: verdict, level: level, format: format, proxy: proxy})
	if err != nil {
		return errors.Join(err, store.Close())
	}
	verdict.Set(true)
	sv.beginDrain = verdict.BeginDrain
	return supervise(ctx, sv)
}

// process is what Run sets up before serve: the loaded snapshot, the
// registries and provider table it was parsed with, the open store, the
// health verdict, the log handler's level and format, and the outbound proxy
// every outbound client takes.
type process struct {
	health     *health.Status
	proxy      proxyFunc
	providers  *providers.Table
	store      *statedb.Store
	level      *slog.LevelVar
	snap       settings.Snapshot
	registries settings.Registries
	format     slogx.Format
}

// newMetrics builds the registry serve serves, read as its condition
// family's read; the sources loop adds each Scanner's series to it.
func newMetrics(read func(context.Context) ([]health.Condition, map[string][]string, error)) (*obs.Metrics, error) {
	m := obs.New()
	if err := m.Register(obs.ConditionCollector(status.Codes, read)); err != nil {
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

// serve builds every component over the open store and binds the HTTP port
// and the ops listener, returning the supervision Run drains; on an error
// nothing is running.
func serve(ctx context.Context, cfg *Config, p *process) (_ *supervision, rerr error) {
	store := p.store
	st, err := status.New(ctx, statusPersister(store))
	if err != nil {
		slog.Error("could not open the job records", "error", errtext.Line(err), "error_type", errtext.Type(err))
		return nil, err
	}
	if cfg.Status != nil {
		cfg.Status(st)
	}
	loaded, _ := p.snap.Server()
	proxies := newProxySet(ctx, loaded.TrustedProxies(), st)
	defer func() { rerr = stopOnError(rerr, proxies.close) }()
	m, err := newMetrics(conditionRead(st))
	if err != nil {
		return nil, err
	}
	det := clientaddr.NewDetector()
	if cfg.Gather != nil {
		cfg.Gather(m.Registry().Gather)
	}
	if cfg.Store != nil {
		cfg.Store(store)
	}
	refresher := mediarefresh.New(mediarefresh.Deps{Store: store, Logger: slog.Default()})
	live := newLiveSources(refresher, mediawrite.Deps{Store: store, Alerts: st, Policy: store.Policy, Logger: slog.Default()})
	writer := live.writer
	if cfg.Writer != nil {
		cfg.Writer(writer)
	}
	// accts is built after the settings service its getters read; activate,
	// activateAuth and the save check call it only from svc.Boot and
	// svc.Save, after it is set.
	var accts *accounts.Service
	guard := func() statedb.MethodGuard { return wrapGuard(accts.MethodGuard()) }
	methods := func(ctx context.Context, c accounts.Config) []formschema.FieldError {
		return accts.PreCheckMethods(ctx, c)
	}
	retired := &retirements{}
	activate := wrapActivate(newActivate(store, st, writer, guard, retired, proxies))
	deps := sourceDeps(slog.Default(), cfg.Paths.Store, p.proxy)
	svc := settings.NewService(cfg.Paths.Config, p.registries, p.snap, activate, newActivateAuth(store, guard), saveCheck(deps, methods))
	if cfg.Settings != nil {
		cfg.Settings(svc)
	}
	if accts, err = newAccounts(ctx, store, svc, m, p.proxy, proxies.live); err != nil {
		slog.Error("could not build the account service", "error", errtext.Line(err), "error_type", errtext.Type(err))
		return nil, err
	}
	if cfg.Accounts != nil {
		cfg.Accounts(accts)
	}
	backups := backup.New(backup.Deps{Store: store, Status: st, Metrics: m, Logger: slog.Default(), Config: func() backup.Config {
		a, _ := svc.Snapshot().Active()
		return a.Backup
	}})
	sock := adminsock.New(adminsock.Deps{Accounts: accts, Settings: passwordLogin{svc}, Store: store, Logger: slog.Default()})
	orders := orderCatalogues(cfg.Orders)
	if orders == nil {
		orders = catalogues(deps, store)
	}
	sources := newSourcesLoop(&sourcesWiring{
		snapshot: svc.Snapshot, deps: deps, orders: orders, store: store, status: st, metrics: m,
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

	ln, ops, err := bindListeners(ctx, cfg, opsConfig(cfg.OpsAddr, m, svc.Snapshot, healthChecks(p.health, svc), readyChecks(p.health)))
	if err != nil {
		return nil, err
	}
	srv := httpserver.New(handler(m, svc.Snapshot, proxies.live, det, cfg.Routes), httpserver.WithSlogErrorLog(slog.LevelWarn))
	srv.ReadTimeout = readTimeout
	srv.ReadHeaderTimeout = readHeaderTimeout
	srv.WriteTimeout = writeTimeout
	srv.MaxHeaderBytes = maxHeaderBytes
	producers := []component{
		httpProducer(srv, ln, ops, p.health.BeginDrain),
		{name: "settings change loop", run: loop.run},
		{name: "media sources", run: sources.run},
		{name: "media refresh", run: refresher.Run},
		{name: "backups", run: backups.Run},
		{name: "store health", run: func(ctx context.Context) error { return storeHealth(ctx, store, st) }},
		{name: "trusted proxies", run: proxies.run},
	}
	if sockLn, ok := bindAdminSocket(cfg.Paths.Socket, st); ok {
		producers = append(producers, component{name: "admin socket", run: func(ctx context.Context) error { return sock.Serve(ctx, sockLn) }})
	}
	slog.Info("HTTP server listening", "addr", ln.Addr().String(), "ops_listener", ops.Addr() != nil)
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
		closeStore:       store.Close,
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

// httpListener names the HTTP port in httpserver's listener calls, since
// no setting holds its address.
const httpListener = "the HTTP port"

// listen is ln, or the HTTP port bound when ln is nil.
func listen(ctx context.Context, ln net.Listener) (net.Listener, error) {
	if ln != nil {
		return ln, nil
	}
	ln, err := httpserver.Listen(ctx, httpserver.ListenSetting{Name: httpListener, Addr: listenAddr})
	if err != nil {
		slog.Error("could not bind the HTTP port", "error", errtext.Line(err), "error_type", errtext.Type(err))
		return nil, errtext.Errorf("could not bind the HTTP port: %w", err)
	}
	return ln, nil
}

// bindListeners binds the HTTP port, then the ops listener of oc; on an error
// neither is open.
func bindListeners(ctx context.Context, cfg *Config, oc httpserver.OpsConfig) (net.Listener, *httpserver.Ops, error) { //nolint:gocritic // hugeParam: oc is built inline and read once
	ln, err := listen(ctx, cfg.Listener)
	if err != nil {
		return nil, nil, err
	}
	ops, err := httpserver.ListenOps(ctx, oc)
	if err != nil {
		slog.Error("could not bind the ops port", "setting", OpsAddrSetting, "error", errtext.Line(err), "error_type", errtext.Type(err))
		return nil, nil, errors.Join(errtext.Errorf("could not bind the ops listener (%s): %w", OpsAddrSetting, err), ln.Close())
	}
	if cfg.Ops != nil {
		cfg.Ops(ops.Addr())
	}
	return ln, ops, nil
}

// checkListenAddrs refuses an ops address that would share the HTTP
// listener's socket (ln's address when set, listenAddr otherwise). The
// refusal names the setting and the HTTP port, not the ops value.
func checkListenAddrs(ln net.Listener, opsAddr string) error {
	addr := listenAddr
	if ln != nil {
		addr = ln.Addr().String()
	}
	if httpserver.CheckListenAddrs(
		httpserver.ListenSetting{Name: httpListener, Addr: addr},
		httpserver.ListenSetting{Name: OpsAddrSetting, Addr: opsAddr},
	) == nil {
		return nil
	}
	_, port, _ := net.SplitHostPort(addr)
	if host, _, err := net.SplitHostPort(httpserver.ListenAddr(opsAddr, "")); err == nil && host != "" {
		if _, err := netip.ParseAddr(host); err != nil {
			return errtext.Errorf(OpsAddrSetting+" and the HTTP listener would listen on one socket at port %s: give "+OpsAddrSetting+
				" another port, or set its host as an IP literal, since a host name may resolve to the HTTP listener's address", errtext.Numeric(port))
		}
	}
	return errtext.Errorf(OpsAddrSetting+" and the HTTP listener would listen on one socket at port %s: give "+OpsAddrSetting+" another port", errtext.Numeric(port))
}

// bindAdminSocket binds the admin socket at path. A failure logs ERROR and
// raises admin_socket, and boot continues without the local commands.
func bindAdminSocket(path string, st *status.Store) (net.Listener, bool) {
	ln, err := adminsock.Listen(path, slog.Default())
	if err != nil {
		slog.Error("could not bind the admin socket; the local commands are unavailable", "path", path, "error", errtext.Line(err), "error_type", errtext.Type(err))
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
func newAccounts(ctx context.Context, store *statedb.Store, svc *settings.Service, m *obs.Metrics, proxy proxyFunc, trusted func() []netip.Prefix) (*accounts.Service, error) {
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
