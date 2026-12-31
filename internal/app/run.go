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
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cplieger/access/accessadmin"
	"github.com/cplieger/access/account"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/core/slogx"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/measure/v3"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/adminsock"
	"github.com/cplieger/subflux/internal/backup"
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
		Keys: cmp.Or(getenv(keyPathSetting), in("keys/key")), Socket: cmp.Or(getenv(socketSetting), in("admin/admin.sock")),
		TLSDir: in("tls"), TrustBundle: in("tls-public/bundle.pem"),
	}
}

// check refuses a path that would depend on where the process was started.
func (p *Paths) check() error {
	for _, c := range []struct{ setting, path string }{{dataDirSetting, p.Store}, {keyPathSetting, p.Keys}} {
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
	if s.keys, _, err = openKeys(ctx, p.Keys); err == nil {
		defer func() { _ = s.close() }()
		var c statedb.Config
		if c, err = s.config(p, providers.New().Entries); err == nil {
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
	Paths   Paths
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
	httpsAddr = ":8374"
	plainAddr = ":8373"
	// drainBudget is the whole shutdown, both phases, below compose's 10 s
	// stop grace.
	drainBudget = 8 * time.Second
	// httpGrace bounds the first phase: the producers, HTTP shutdown among
	// them.
	httpGrace   = 5 * time.Second
	readTimeout = 10 * time.Second
)

// statusPersister is a test seam: what status persists through.
var statusPersister = func(s *statedb.Store) status.Persister { return s }

// Run boots and serves until ctx ends or a component returns, then drains.
// It returns a boot failure (the databases, the TLS certificates and the TCP
// bind included), the component's return that began the drain ("<name> exited"
// when it returned nil), or a drain overrun; nil when ctx's end began the drain.
// The databases stay open after an overrun, for a request or job still on them.
// cmd/subflux exits 1 on any error.
func Run(ctx context.Context, cfg Config) error {
	slogx.Setup(slogx.Options{Output: cfg.LogOutput, Format: slogx.JSON, Level: slog.LevelInfo})
	if err := checkListenAddrs(cfg.HTTPS, cfg.Plain, cfg.OpsAddr); err != nil {
		slog.Error("the listener addresses are refused", "error", errtext.Line(err), "", errtext.Detail(err))
		return err
	}
	if err := cfg.Paths.check(); err != nil {
		slog.Error("the path of what subflux keeps is refused", "error", errtext.Line(err))
		return err
	}
	proxy, err := outboundProxy()
	if err != nil {
		slog.Error("the outbound proxy settings are refused", "error", errtext.Line(err), "", errtext.Detail(err))
		return err
	}
	ctx, restart := context.WithCancel(ctx)
	defer restart()
	p := &process{restart: restart, health: health.NewStatus(), providers: providers.New(), proxy: proxy, orders: cfg.Orders, copied: olderCopy(&cfg.Paths), posters: cfg.Paths.Posters}
	if p.stores, err = openOrWait(ctx, &cfg, p); err != nil || p.stores == nil {
		return err
	}
	p.copied = p.copied || p.stores.leftBehind
	sv, err := serve(ctx, &cfg, p)
	if err != nil {
		slog.Error("could not start", "error", errtext.Line(err), "", errtext.Detail(err))
		return errors.Join(err, p.stores.close())
	}
	p.health.Set(true)
	sv.beginDrain = p.health.BeginDrain
	return supervise(ctx, sv)
}

// process is what Run sets up before serve: the health verdict, the provider
// table, the open databases, and the outbound proxy every outbound client takes.
type process struct {
	health    *health.Status
	proxy     proxyFunc
	providers *providers.Table
	stores    *stores
	orders    func(masked.Secret) []mediasource.OrderCatalogue
	// copied says that an older subflux has left a copy of what it kept.
	copied bool
	// posters is the folder of the titles' pictures.
	posters string
	// restart begins the drain, for Docker to start the container again.
	restart func()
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
	level := slogx.Setup(slogx.Options{Output: cfg.LogOutput, Format: first.library.Log.SlogFormat(), Level: first.library.Log.SlogLevel()})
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
	m, err := newMetrics(conditionRead(st), certs.RootExpiry)
	if err != nil {
		return nil, err
	}
	accts, err := newAccounts(ctx, p, m, proxies.live)
	if err != nil {
		return nil, err
	}
	det := clientaddr.NewDetector()
	w, err := newWork(p, st, accts.Hasher(), sourceDeps(slog.Default(), cfg.Paths.Store, p.proxy), first)
	if err != nil {
		return nil, errors.Join(err, accts.Run(canceled(ctx)))
	}
	enforcer := &enforcer{
		stores: p.stores, accounts: accts, level: level, format: first.library.Log.SlogFormat(), alerts: st, wake: make(chan struct{}, 1), applied: make(chan struct{}, 1),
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
	if err = enforcer.enforce(ctx); err != nil {
		slog.Error("the settings are not all in force at the start", "error", errtext.Line(err), "", errtext.Detail(err))
	}
	if !accts.SetUp(ctx) {
		slog.Warn("nobody has an account yet, so subflux waits for its first one; `subflux admin setup-token` prints the code for it, and docs/setup.md has the steps")
	}
	err = m.Register(w.collectors()...)
	if err != nil {
		return nil, err
	}
	backups := backup.New(backup.Deps{Backups: p.stores.backups, Status: st, Metrics: m, Logger: slog.Default(), Settings: enforcer.backups, Zone: p.stores.timeZone, SetUp: accts.SetUp})
	api, err := newAPI(ctx, cfg, p, accts, st, w, enforcer, det)
	if err != nil {
		return nil, err
	}
	https, plain, err := productServers(m, certs, proxies, det, api, cfg)
	if err != nil {
		return nil, err
	}
	ports, err := bindListeners(ctx, cfg, certs, opsConfig(cfg.OpsAddr, m, enforcer.hosts.ops.Load, servingCheck(p.health)))
	if err != nil {
		return nil, err
	}
	producers := []component{
		httpProducer([]httpserver.Served{{Server: https, Listener: ports.https}, {Server: plain, Listener: ports.plain}}, ports.ops, p.health.BeginDrain),
		{name: "settings", run: enforcer.run},
		{name: "live lists", run: func(ctx context.Context) error { return tellPages(ctx, api, store, st, enforcer.applied) }},
		{name: "media sources", run: w.scan},
		{name: "media refresh", run: w.refresher.Run},
		{name: "media servers", run: w.told.Run},
		{name: "posters", run: w.keepPosters},
		{name: "subtitle timing", run: w.aligner.Run},
		{name: "interrupted timing", run: w.resume},
		{name: "backups", run: backups.Run},
		{name: "databases", run: func(ctx context.Context) error {
			return untilStopped(ctx, store.Stopped(), p.stores.accounts.Stopped())
		}},
		{name: "store health", run: func(ctx context.Context) error {
			return storeHealth(ctx, store.WriteHealth, p.stores.accounts.State, st)
		}},
		{name: "trusted proxies", run: proxies.run},
		{name: "tls certificates", run: tlsConds.run},
	}
	if sockLn, ok := listenAdminSocket(cfg.Paths.Socket, st); ok {
		sock := adminsock.New(adminsock.Deps{
			Accounts: accessadmin.Handler(accessadmin.Config{Accounts: accts.Account, Logger: slog.Default(), Program: "subflux"}),
			Reach:    p.stores, Store: store, Certs: certs, Logger: slog.Default(),
		})
		producers = append(producers, component{name: "admin socket", run: func(ctx context.Context) error { return sock.Serve(ctx, sockLn) }})
	}
	if cfg.Running != nil {
		cfg.Running(&Running{
			Store: store, Settings: p.stores.settings, SignIn: p.stores.signIn, Accounts: accts, Status: st,
			Writer: w.live.writer, Health: p.health, Gather: m.Registry().Gather,
		})
	}
	slog.Info("HTTP server listening", "https_addr", ports.https.Addr().String(), "http_addr", ports.plain.Addr().String(), "ops_listener", ports.ops.Addr() != nil)
	return &supervision{
		producers: producers,
		sinks: []component{
			{name: "job records", run: st.Run},
			{name: "media writer", run: w.live.writer.Run, outstanding: w.live.writer.Outstanding},
			{name: "accounts", run: accts.Run},
		},
		secrets:        func() []string { return enforcer.now.Load().secrets() },
		closeProviders: p.providers.Close,
		closeStore:     p.stores.close,
		drainBudget:    drainBudget,
		httpGrace:      httpGrace,
	}, nil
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
func productServers(m *obs.Metrics, certs *httpserver.Certs, proxies *proxySet, det *clientaddr.Detector, api *httpwire.API, cfg *Config) (https, plain *http.Server, err error) {
	port, err := listenPort(cfg.HTTPS, httpsAddr)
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
	mux := productMux(api, cfg.Routes)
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
		slog.Warn("the live lists did not end in time", "error", errtext.Line(err), "", errtext.Detail(err))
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
		slog.Error("could not open the TLS certificates", "error", errtext.Line(said), "", errtext.Detail(err), "refusal", r)
	} else {
		slog.Error("could not open the TLS certificates", "error", errtext.Line(said), "", errtext.Detail(err))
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
		slog.Error("could not bind the HTTPS port", "error", errtext.Line(err), "", errtext.Detail(err))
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
		slog.Error("could not bind the HTTP port", "error", errtext.Line(err), "", errtext.Detail(err))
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
		slog.Error("could not bind the ops port", "setting", OpsAddrSetting, "error", errtext.Line(err), "", errtext.Detail(err))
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
		slog.Error("could not set up the admin socket; the local commands are unavailable", "error", errtext.Line(err), "", errtext.Detail(err))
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

// olderCopy reports whether p holds what people have left in it: backups, or a
// file of a version that kept its data and settings beside the databases' folder.
// What cannot be read counts as one.
func olderCopy(p *Paths) bool {
	backups, err := os.ReadDir(p.Backups)
	if len(backups) > 0 || err != nil && !errors.Is(err, fs.ErrNotExist) {
		return true
	}
	beside, err := os.ReadDir(filepath.Dir(p.Store))
	return err != nil && !errors.Is(err, fs.ErrNotExist) || slices.ContainsFunc(beside, func(e fs.DirEntry) bool {
		n := e.Name()
		return strings.Contains(n, ".bolt") || strings.Contains(n, ".db") || strings.HasPrefix(n, "config.y")
	})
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
func newAccounts(ctx context.Context, p *process, m *obs.Metrics, trusted func() []netip.Prefix) (*accounts.Service, error) {
	s, err := accounts.New(ctx, accounts.Deps{
		DB:        p.stores.accounts,
		Settings:  p.stores.signIn,
		Keys:      p.stores.keys.Sealer(),
		Resolver:  func() clientaddr.Resolver { return clientaddr.New(trusted()) },
		Forwarder: httpserver.NewForwarderCheck().IsForwarder,
		Copy:      func(context.Context) bool { return p.copied },
		Metrics:   m,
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
	return s, nil
}

// canceled is a context already ended, carrying ctx's values: a component's
// Run handed it stops at once.
func canceled(ctx context.Context) context.Context {
	c, cancel := context.WithCancel(context.WithoutCancel(ctx))
	cancel()
	return c
}
