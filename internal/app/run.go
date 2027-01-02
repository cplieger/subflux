// Package app is subflux's composition root: the one boot path, the
// supervision of every long-running component, and the drain.
package app

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/cplieger/access/accessadmin"
	"github.com/cplieger/access/account"
	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/core/lifecycle"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/core/memlimit"
	"github.com/cplieger/go/core/slogx"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/measure/v3"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/adminsock"
	"github.com/cplieger/subflux/internal/backup"
	"github.com/cplieger/subflux/internal/buildinfo"
	"github.com/cplieger/subflux/internal/clientaddr"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/obs"
	"github.com/cplieger/subflux/internal/provider/providers"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// Paths are the files the process reads and writes.
type Paths struct {
	// Store is the folder of the databases, which holds nothing else.
	Store string
	// Backups is the folder of their backups, which also says where a person has
	// sent them.
	Backups string
	// Place is the folder below which a person chooses another one for them.
	Place string
	// Keys is the key file that seals every stored password and key, with
	// Keys + ".lock" beside it.
	Keys string
	// Posters is the folder of the pictures of the titles, which can be deleted.
	Posters string
	// Socket is the admin socket the local commands call, in a directory
	// of its own.
	Socket string
	// TLSDir is the private directory of the local root and the serving
	// certificate; TrustBundle is the public bundle a client trusts.
	TLSDir, TrustBundle string
}

// The variables that move what subflux keeps, its key file and its admin socket.
const (
	dataDirSetting = "DATA_DIR"
	keyPathSetting = "KEY_PATH"
	socketSetting  = "ADMIN_SOCKET"
)

// PathsFrom is the container layout, moved by the variables getenv answers.
func PathsFrom(getenv func(string) string) Paths {
	in := func(name string) string { return filepath.Join(cmp.Or(getenv(dataDirSetting), "/data"), name) }
	return Paths{
		Store: in("sqlite-live"), Backups: in("backups"), Place: "/backups", Posters: in("posters"),
		Keys: cmp.Or(getenv(keyPathSetting), in("keys/subflux.key")), Socket: cmp.Or(getenv(socketSetting), in("admin/admin.sock")),
		TLSDir: in("tls"), TrustBundle: in("tls-public/bundle.pem"),
	}
}

// check refuses a path that would depend on where the process was started.
func (p *Paths) check() error {
	for _, c := range []struct{ setting, path string }{{dataDirSetting, p.Store}, {keyPathSetting, p.Keys}, {socketSetting, p.Socket}} {
		if !filepath.IsAbs(c.path) {
			return errtext.Errorf("%s must be a whole path that begins with /", errtext.Own(c.setting))
		}
	}
	return nil
}

// StoreCommand runs args on the databases while subflux is stopped: check them,
// make a backup, or bring one back. It answers the exit code.
func StoreCommand(ctx context.Context, p *Paths, args []string, stdout, stderr io.Writer) int {
	err := p.check()
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "subflux: "+errtext.Line(err))
		return 1
	}
	s := &stores{}
	if s.keys, err = openKeys(ctx, p.Keys); err == nil {
		defer func() { _ = s.close() }()
		var c statedb.Config
		if c, err = s.config(p, providers.New().Entries); err == nil {
			c.KeyGone = func() bool { // of the one that runs
				_, gone := readKey(p.Keys)
				return gone != nil
			}
			return statedb.Command(ctx, c, p.Backups, args, stdout, stderr)
		}
	}
	_, _ = fmt.Fprintln(stderr, "subflux: "+errtext.Line(err))
	return 1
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
	// Orders, when set, answers the catalogues a token opens in place of the real
	// ones (tests).
	Orders func(masked.Secret) []mediasource.OrderCatalogue
	// Running, when set, receives what the process runs, once all of it is
	// built and the stored settings are in force (tests).
	Running func(*Running)
	// OpsAddr is the ops listener's address (OpsAddr reads it from
	// OPS_LISTEN_ADDR); blank opens no ops listener.
	OpsAddr string
	// HTTPSAddr and PlainAddr are the addresses of the HTTPS and the HTTP port, from
	// ListenSetting and PlainListenSetting; blank is the default.
	HTTPSAddr, PlainAddr string
	Paths                Paths
}

// Running is what a test sees of the process.
type Running struct {
	Store    *statedb.Store
	Settings *settings.Sections
	SignIn   *accounts.Settings
	Accounts *accounts.Service
	Status   *status.Store
	Writer   *mediawrite.Writer
	Health   *health.Status
	// Gather answers the metrics.
	Gather func(context.Context) ([]measure.Family, error)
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
	httpsAddr = ":29310"
	plainAddr = ":29312"
	// drainBudget is how long a stop may take in all, below compose's 10 s stop grace.
	drainBudget = lifecycle.DefaultWithin
	// httpGrace is how long it waits for requests, within the three quarters of
	// drainBudget that every part but the last ones have.
	httpGrace   = 5 * time.Second
	readTimeout = 10 * time.Second
)

// errAgain is the end of a Run that wants to be started again. It is an error, since Docker
// does not start everybody's container again after an exit code of 0.
var errAgain = errtext.New("this was no fault: it ends so that Docker starts it again")

// statusPersister is a test seam: what status persists through.
var statusPersister = func(s *statedb.Store) status.Persister { return s }

// Run boots and serves until ctx ends or a component returns, then drains.
// It returns a boot failure (the databases, the TLS certificates and the TCP
// bind included), the component's return that began the drain ("<name> exited"
// when it returned nil), a drain overrun, or errAgain; nil when ctx's end began the drain.
// The databases stay open after an overrun, for a request or job still on them.
// cmd/subflux exits 1 on any error.
func Run(ctx context.Context, cfg Config) error {
	failures := measure.NewErrorsLogged()
	level, form := slogx.Setup(slogx.Options{Output: cfg.LogOutput, Level: slog.LevelInfo, Errors: failures.Inc})
	lifecycle.Begin(slog.Default(), "subflux", buildinfo.Version())
	memlimit.Set(memlimit.Config{Beside: 2 * sqlitestore.MemoryPerFile})
	if err := checkListenAddrs(&cfg); err != nil {
		slog.Error("settings.value.refused", "error", errtext.Line(err), "", errtext.Detail(err))
		return err
	}
	if err := cfg.Paths.check(); err != nil {
		slog.Error("settings.value.refused", "error", errtext.Line(err))
		return err
	}
	proxy, err := outboundProxy()
	if err != nil {
		slog.Error("settings.value.refused", "error", errtext.Line(err), "", errtext.Detail(err))
		return err
	}
	ctx, end := context.WithCancelCause(ctx)
	defer end(nil)
	p := &process{restart: func() { end(errAgain) }, failures: failures, level: level, form: form, health: health.NewStatus(), providers: providers.New(), proxy: proxy, orders: cfg.Orders, posters: cfg.Paths.Posters}
	if p.stores, err = openOrWait(ctx, &cfg, p); err != nil || p.stores == nil {
		if stageOf(err) == stagePorts { // the databases have said why by then
			startFailed(err)
		}
		return err
	}
	var sv *supervision
	if why := p.stores.library.Broken(); why != nil {
		sv, err = serveBeside(ctx, &cfg, p, why)
	} else {
		sv, err = serve(ctx, &cfg, p)
	}
	if err != nil {
		if ctx.Err() != nil { // told to stop meanwhile, which is no fault
			return p.stores.close()
		}
		startFailed(err)
		return errors.Join(err, p.stores.close())
	}
	p.health.Set(true)
	if err := sv.run(ctx, p.health.BeginDrain); err != nil || !errors.Is(context.Cause(ctx), errAgain) {
		return err
	}
	return errAgain
}

// process is what Run sets up before serve: the health verdict, the provider
// table, the open databases, and the outbound proxy every outbound client takes.
type process struct {
	health    *health.Status
	failures  *measure.ErrorsLogged
	level     *slog.LevelVar
	form      *slogx.FormatVar
	proxy     proxyFunc
	providers *providers.Table
	stores    *stores
	orders    func(masked.Secret) []mediasource.OrderCatalogue
	// found reports whether a backup of another subflux is there, nil until its calls are.
	found func(ctx context.Context) bool
	// posters is the folder of the titles' pictures.
	posters string
	// restart begins the drain, for Docker to start the container again.
	restart func()
	// overran says that a request went on after its grace.
	overran atomic.Bool
}

// end closes the sites, then the databases, once every part has ended. Under a site or
// a request that goes on they stay open: the end of the process ends it all.
func (p *process) end(ctx context.Context) error {
	if err := p.providers.Close(ctx); err != nil {
		return errtext.Errorf("the subtitle sites took too long to stop: %w", err)
	}
	if p.overran.Load() {
		return nil
	}
	return p.stores.end(ctx)
}

// newMetrics builds the registry serve serves, failures among it, read as its condition
// family's read and rootExpiry as the TLS root's expiry; the sources loop
// adds each Scanner's series to it.
func newMetrics(failures *measure.ErrorsLogged, read func(context.Context) ([]health.Condition, map[string][]string, error), rootExpiry func() time.Time) (*obs.Metrics, error) {
	m := obs.New()
	if err := m.Register(failures, obs.ConditionCollector(status.Codes, read), obs.TLSRootExpiry(rootExpiry)); err != nil {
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

// serve builds every component over the open databases, puts the stored settings
// in force, opens the TLS certificates and binds the HTTPS port, the HTTP port
// and the ops listener, returning the supervision Run drains; on an error
// nothing is running.
func serve(ctx context.Context, cfg *Config, p *process) (_ *supervision, rerr error) {
	store := p.stores.library
	first, err := p.stores.read(ctx)
	if err != nil {
		return nil, err
	}
	p.level.Set(first.library.Log.SlogLevel())
	p.form.Set(first.library.Log.SlogFormat())
	st, err := status.New(ctx, statusPersister(store))
	if err != nil {
		return nil, errtext.Errorf("could not open the job records: %w", err)
	}
	proxies, certs, err := openTransport(ctx, &cfg.Paths, &first.signIn.Reach)
	if err != nil {
		return nil, err
	}
	defer func() { rerr = stopOnError(rerr, func() error { return errors.Join(certs.Close(), proxies.close()) }) }()
	tlsConds := newTLSConditions(certs, st)
	m, err := newMetrics(p.failures, conditionRead(st), certs.RootExpiry)
	if err != nil {
		return nil, err
	}
	p.stores.sayLocked(st, cfg.Paths.Keys)
	st.Configure(status.SubjectStoreFile, statedb.Files())
	st.Configure(status.SubjectSection, append(p.stores.settings.All.Names(), p.stores.signIn.All.Names()...))
	st.Configure(status.SubjectPath, reachIDs)
	accts, err := newAccounts(ctx, p, proxies.live)
	if err != nil {
		return nil, err
	}
	det := clientaddr.NewDetector()
	w, err := newWork(p, st, accts.Hasher(), sourceDeps(slog.Default(), cfg.Paths.Store, p.proxy), first)
	if err != nil {
		return nil, errors.Join(err, accts.Run(canceled(ctx)))
	}
	enforcer := &enforcer{
		stores: p.stores, accounts: accts, level: p.level, form: p.form, alerts: st, wake: make(chan struct{}, 1), applied: make(chan struct{}, 1),
		hosts: newHostList(certs, &first.signIn.Reach), proxies: proxies, exposure: det,
		writer: w.live.writer, sources: w.sources, servers: w.servers, engine: w.engine,
	}
	// A failure from here on returns before the drain could stop these.
	defer func() {
		rerr = stopOnError(rerr, func() error {
			enforcer.end(ctx)
			w.live.load().Close()
			return errors.Join(w.keepPosters(canceled(ctx)), accts.Run(canceled(ctx)))
		})
	}()
	sets, err := startSettings(ctx, cfg, p, accts, st, enforcer)
	if err != nil {
		return nil, err
	}
	accessadmin.LogSetup(ctx, slog.Default(), accts.Account(), "docker exec subflux /subflux", openAt(&first.signIn.Reach))
	err = m.Register(append(w.collectors(), store.Metrics(), p.stores.backups.Metrics())...)
	if err != nil {
		return nil, err
	}
	backups := backup.New(backup.Deps{Backups: p.stores.backups, Status: st, Logger: slog.Default(), Settings: enforcer.backups, Zone: p.stores.timeZone})
	api, err := newAPI(p, accts, st, w, enforcer, det, sets)
	if err != nil {
		return nil, err
	}
	https, plain, err := productServers(m, certs, proxies, det, api, cfg, productMux(api, cfg.Routes))
	if err != nil {
		return nil, err
	}
	look := storeHealth(st, store.Conditions)
	look(ctx) // before anybody asks
	said, err := newConditionLog(st)
	if err != nil {
		return nil, err
	}
	ports, watched, err := openPorts(ctx, cfg, certs, m, p, enforcer, backups, said)
	if err != nil {
		return nil, err
	}
	parts := append(append(localCommands(&cfg.Paths, p, accts, proxies, certs, st), p.stores.keyWatch(cfg.Paths.Keys, p.restart)...), []lifecycle.Part{
		p.httpPart([]httpserver.Served{{Server: https, Listener: ports.https}, {Server: plain, Listener: ports.plain}}, ports.ops),
		{Name: "watch over the parts", Run: watched.run},
		{Name: "settings", Run: enforcer.run},
		{Name: "live lists", Run: func(ctx context.Context) error { return tellPages(ctx, api, store, st, enforcer.applied, w.searched) }},
		{Name: "media sources", Run: w.scan},
		{Name: "media refresh", Run: w.refresher.Run},
		{Name: "media servers", Run: w.told.Run},
		{Name: "posters", Run: w.keepPosters},
		{Name: "subtitle timing", Run: w.aligner.Run},
		{Name: "interrupted timing", Run: w.resume},
		{Name: "backups", Run: backups.Run},
		{Name: "databases", Run: func(ctx context.Context) error {
			return untilStopped(ctx, store.Stopped(), p.stores.accounts.Stopped())
		}},
		{Name: "what is wrong", Run: func(ctx context.Context) error {
			return watchHealth(ctx, settleLoss(store), pauseHealth(st, store), look, signInHealth(st, accts.Conditions))
		}},
		{Name: "who can read", Run: func(ctx context.Context) error { // apart, since a share that is away can hold it up
			return watchHealth(ctx, reachHealth(st, &cfg.Paths, p.stores.backups.Reach))
		}},
		{Name: "condition log", Run: func(ctx context.Context) error { return logConditions(ctx, st, said) }},
		{Name: "trusted proxies", Run: func(ctx context.Context) error {
			return proxies.run(ctx, func(blind bool) { st.Report(status.CodeTrustedProxiesUnverifiable, "", blind, nil) })
		}},
		{Name: "tls certificates", Run: tlsConds.run},
		{Name: "job records", Run: st.Run, Last: true},
		{Name: "media writer", Run: w.live.writer.Run, Last: true},
		{Name: "accounts", Run: accts.Run, Last: true},
	}...)
	if cfg.Running != nil {
		cfg.Running(&Running{
			Store: store, Settings: p.stores.settings, SignIn: p.stores.signIn, Accounts: accts, Status: st,
			Writer: w.live.writer, Health: p.health, Gather: m.Registry().Gather,
		})
	}
	slog.Info("app.server.started", "https_addr", ports.https.Addr().String(), "http_addr", ports.plain.Addr().String(), "ops_listener", ports.ops.Addr() != nil)
	return &supervision{
		parts:   parts,
		close:   p.end,
		waits:   w.live.writer.Outstanding,
		secrets: func() []string { return enforcer.now.Load().secrets() },
	}, nil
}

// openPorts binds the ports, of which the ops port says when a part of subflux has
// stopped.
func openPorts(ctx context.Context, cfg *Config, certs *httpserver.Certs, m *obs.Metrics, p *process, e *enforcer, backups *backup.Runner, said *health.ConditionLog) (boundPorts, *parts, error) {
	watched, err := newParts(
		part{id: "settings", late: e.turn.Late, reason: "putting the settings in force has not ended for half an hour"},
		part{id: "media_sources", late: e.sources.scan.Late, reason: "reading a media source has hung for half an hour"},
		part{id: "search", late: e.engine.late, reason: "the search for subtitles has hung"},
		part{id: "backups", late: backups.Late, reason: "a backup has not ended for six hours"},
	)
	if err != nil {
		return boundPorts{}, nil, err
	}
	ports, err := bindListeners(ctx, cfg, certs, opsConfig(cfg.OpsAddr, m, e.hosts.ops.Load, servingCheck(p.health), append(watched.checks(), said.Checks()...)...))
	return ports, watched, err
}

// The variables that hold the product ports' addresses.
const (
	ListenSetting      = "LISTEN_ADDR"
	PlainListenSetting = "PLAIN_LISTEN_ADDR"
)

// https is the HTTPS port's setting.
func (c *Config) https() httpserver.ListenSetting {
	return portSetting(ListenSetting, c.HTTPS, c.HTTPSAddr, httpsAddr)
}

// plain is the HTTP port's setting.
func (c *Config) plain() httpserver.ListenSetting {
	return portSetting(PlainListenSetting, c.Plain, c.PlainAddr, plainAddr)
}

// portSetting is the setting name at ln's address when set, else at addr, else at def.
func portSetting(name string, ln net.Listener, addr, def string) httpserver.ListenSetting {
	if ln != nil {
		addr = ln.Addr().String()
	}
	return httpserver.ListenSetting{Name: name, Addr: httpserver.ListenAddr(addr, def)}
}

// tlsFixedName is the DNS name every serving certificate carries, the TLS
// server name a proxy on another machine sends.
const tlsFixedName = "subflux.internal"

// productServers are the HTTPS and the HTTP port's servers over what mux serves, api's
// calls among it, each behind its gate; the HTTP port's redirects to the HTTPS port's
// number.
func productServers(m *obs.Metrics, certs *httpserver.Certs, proxies *proxySet, det *clientaddr.Detector, api *httpwire.API, cfg *Config, mux http.Handler) (https, plain *http.Server, err error) {
	port, err := portNumber(cfg.https())
	if err != nil {
		return nil, nil, err
	}
	gc := gateConfig(certs, proxies.set, credentialNames(api))
	httpsGate, err := httpserver.HTTPSGate(gc)
	if err != nil {
		return nil, nil, err
	}
	httpGate, err := httpserver.HTTPGate(gc, port)
	if err != nil {
		return nil, nil, err
	}
	https, plain = productServer(handler(m, httpsGate, proxies.live, det, mux)), productServer(handler(m, httpGate, proxies.live, det, mux))
	grace := httpGrace
	https.RegisterOnShutdown(func() { endLines(api, grace) })
	return https, plain, nil
}

// endLines ends the lines that pages hold open within grace, for which a server's own
// shutdown waits.
func endLines(api *httpwire.API, grace time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	if err := api.Shutdown(ctx); err != nil {
		slog.Warn("live.lists.timed_out", "error", errtext.Line(err), "", errtext.Detail(err))
	}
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

// portNumber is the number of the port in s, which the HTTP port redirects to.
func portNumber(s httpserver.ListenSetting) (int, error) {
	_, port, _ := net.SplitHostPort(s.Addr)
	n, err := strconv.Atoi(port)
	if err != nil {
		return 0, errtext.Errorf("%s must end in the number of a port, such as :29310", errtext.Own(s.Name))
	}
	return n, nil
}

// openTransport builds the trusted-proxy set over r's entries, then opens
// the certificates under paths for r's names; on an error the set
// is closed.
func openTransport(ctx context.Context, paths *Paths, r *accounts.Reach) (*proxySet, *httpserver.Certs, error) {
	proxies := newProxySet(ctx, r.TrustedProxies)
	certs, err := openCerts(ctx, paths, r)
	if err != nil {
		return nil, nil, errors.Join(err, proxies.close())
	}
	return proxies, certs, nil
}

// openCerts opens the local root and the serving certificate under paths
// for r's names. A root refusal is answered in subflux's words
// and logged with the file names and fingerprints it names.
func openCerts(ctx context.Context, paths *Paths, r *accounts.Reach) (*httpserver.Certs, error) {
	a, _ := httpserver.NewAuthorities(nil, origins(r.Hosts()))
	certs, err := httpserver.OpenCerts(ctx, httpserver.CertConfig{
		Dir: paths.TLSDir, TrustBundleFile: paths.TrustBundle, FixedName: tlsFixedName, Logger: slog.Default(),
	}, a)
	if err == nil {
		return certs, nil
	}
	said := adminsock.RootError(err)
	if r := adminsock.RootRefusalOf(err); r != nil {
		slog.Error("tls.certificate.unopened", "error", errtext.Line(said), "", errtext.Detail(err), "refusal", r)
	} else {
		slog.Error("tls.certificate.unopened", "error", errtext.Line(said), "", errtext.Detail(err))
	}
	return nil, errtext.Errorf("could not open the TLS certificates: %w", said)
}

// listenHTTPS is cfg's listener serving TLS from certs, or the HTTPS port bound when it
// has none.
func listenHTTPS(ctx context.Context, cfg *Config, certs *httpserver.Certs) (net.Listener, error) {
	if cfg.HTTPS != nil {
		return tls.NewListener(cfg.HTTPS, certs.TLSConfig()), nil
	}
	ln, err := httpserver.ListenTLS(ctx, cfg.https(), certs)
	if err != nil {
		return nil, &unboundError{errtext.Errorf("could not bind the HTTPS port (%s): %w", ListenSetting, err)}
	}
	return ln, nil
}

// listenPlain is cfg's listener, or the HTTP port bound when it has none.
func listenPlain(ctx context.Context, cfg *Config) (net.Listener, error) {
	if cfg.Plain != nil {
		return cfg.Plain, nil
	}
	ln, err := httpserver.Listen(ctx, cfg.plain())
	if err != nil {
		return nil, &unboundError{errtext.Errorf("could not bind the HTTP port (%s): %w", PlainListenSetting, err)}
	}
	return ln, nil
}

// boundPorts are the listeners serve hands RunWithOps.
type boundPorts struct {
	https, plain net.Listener
	ops          *httpserver.Ops
}

// unboundError is for a port that could not be bound.
type unboundError struct{ error }

func (e *unboundError) Unwrap() error { return e.error }

// stagePorts is that of a start that could not bind a port.
const stagePorts = "ports"

// stageOf names how far a start came that ended with err.
func stageOf(err error) string {
	if _, unbound := errors.AsType[*unboundError](err); unbound {
		return stagePorts
	}
	return "parts"
}

func startFailed(err error) {
	slog.Error("app.start.failed", "stage", stageOf(err), "error", errtext.Line(err), "", errtext.Detail(err))
}

// bindListeners binds the HTTPS port, the HTTP port, then the ops listener
// of oc; on an error none is open.
func bindListeners(ctx context.Context, cfg *Config, certs *httpserver.Certs, oc httpserver.OpsConfig) (boundPorts, error) {
	https, err := listenHTTPS(ctx, cfg, certs)
	if err != nil {
		return boundPorts{}, err
	}
	plain, err := listenPlain(ctx, cfg)
	if err != nil {
		return boundPorts{}, errors.Join(err, https.Close())
	}
	ops, err := httpserver.ListenOps(ctx, oc)
	if err != nil {
		return boundPorts{}, errors.Join(&unboundError{errtext.Errorf("could not bind the ops listener (%s): %w", OpsAddrSetting, err)}, https.Close(), plain.Close())
	}
	if cfg.Ops != nil {
		cfg.Ops(ops.Addr())
	}
	return boundPorts{https: https, plain: plain, ops: ops}, nil
}

// checkListenAddrs refuses two ports on one socket. The refusal names both settings and
// the port, no value of a setting.
func checkListenAddrs(cfg *Config) error {
	https, plain, ops := cfg.https(), cfg.plain(), httpserver.ListenSetting{Name: OpsAddrSetting, Addr: cfg.OpsAddr}
	for _, p := range [][2]httpserver.ListenSetting{{ops, https}, {ops, plain}, {plain, https}} {
		if httpserver.CheckListenAddrs(p[1], p[0]) != nil {
			return listenClash(p[0], p[1])
		}
	}
	return nil
}

// listenClash is the refusal of moved, which would share the socket of other.
func listenClash(moved, other httpserver.ListenSetting) error {
	_, port, _ := net.SplitHostPort(other.Addr)
	name, beside := errtext.Own(moved.Name), errtext.Own(other.Name)
	if host, _, err := net.SplitHostPort(httpserver.ListenAddr(moved.Addr, "")); err == nil && host != "" {
		if _, err := netip.ParseAddr(host); err != nil {
			return errtext.Errorf("%s and %s would listen on one socket at port %s: give %s another port, or set its host as an IP literal, since a host name may resolve to the address of the other",
				name, beside, errtext.Numeric(port), name)
		}
	}
	return errtext.Errorf("%s and %s would listen on one socket at port %s: give %s another port", name, beside, errtext.Numeric(port), name)
}

// listenAdminSocket sets up the admin socket at path. A failure logs ERROR
// and raises admin_socket, and boot continues without the local commands.
func listenAdminSocket(path string, st *status.Store) (net.Listener, bool) {
	ln, err := adminsock.Listen(path, slog.Default())
	if err != nil {
		slog.Error("admin.socket.unavailable", "detail", "could not set up the admin socket; the local commands are unavailable", "error", errtext.Line(err), "", errtext.Detail(err))
		st.Report(status.CodeAdminSocket, "", true, nil)
		return nil, false
	}
	return ln, true
}

// openAt says where people open subflux.
func openAt(r *accounts.Reach) string {
	return cmp.Or(r.Address, "https://<your server>:<the port you gave 29310>")
}

// localCommands answers the commands that somebody runs in the container, at the socket of
// paths; none when it cannot.
func localCommands(paths *Paths, p *process, accts *accounts.Service, proxies *proxySet, certs *httpserver.Certs, st *status.Store) []lifecycle.Part {
	ln, ok := listenAdminSocket(paths.Socket, st)
	if !ok {
		return nil
	}
	sock := adminsock.New(adminsock.Deps{
		Accounts: accessadmin.Handler(accessadmin.Config{
			Accounts: accts.Account, SetAddress: accts.SetAddress, ResetReach: p.stores.resetReach,
			AddProxy: func(ctx context.Context, proxy string) ([]errcode.Code, error) {
				warns, err := proxies.judge(proxy)
				if err == nil {
					err = p.stores.addProxy(ctx, proxy)
				}
				return warns, err
			},
			NewKey: func(ctx context.Context) (int, error) { return p.stores.newKey(ctx, paths.Keys) },
			Logger: slog.Default(), Program: "subflux",
		}),
		Reach: p.stores, Store: p.stores.library, Certs: certs, Logger: slog.Default(),
	})
	return []lifecycle.Part{{Name: "admin socket", Run: func(ctx context.Context) error { return sock.Serve(ctx, ln) }}}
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

var errNobodyManages = errtext.New("there are accounts, but none of them may manage users; bring a backup back with `subflux store restore`")

// newAccounts builds the account service over p's accounts, the client address
// resolved by the trusted set in force.
func newAccounts(ctx context.Context, p *process, trusted func() []netip.Prefix) (*accounts.Service, error) {
	s, err := accounts.New(ctx, accounts.Deps{
		DB:        p.stores.accounts,
		Settings:  p.stores.signIn,
		Keys:      p.stores.keys.Sealer(),
		Resolver:  func() clientaddr.Resolver { return clientaddr.New(trusted()) },
		Forwarder: httpserver.NewForwarderCheck().IsForwarder,
		Copy:      func(ctx context.Context) bool { return p.found == nil || p.found(ctx) },
		Breach:    authClient(p.proxy),
		OIDC:      authClient(p.proxy),
		Logger:    slog.Default(),
	})
	if errors.Is(err, account.ErrNoOwner) {
		return nil, errNobodyManages
	}
	if err != nil {
		return nil, errtext.Errorf("could not build the account service: %w", err)
	}
	p.stores.shutOut = s.ShutOut
	return s, nil
}

// canceled is a context already ended, carrying ctx's values: a component's
// Run handed it stops at once.
func canceled(ctx context.Context) context.Context {
	c, cancel := context.WithCancel(context.WithoutCancel(ctx))
	cancel()
	return c
}
