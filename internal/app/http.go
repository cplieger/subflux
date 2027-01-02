package app

import (
	"context"
	_ "embed"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"time"

	"github.com/cplieger/go/core/lifecycle"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/health/v2/probe"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/subflux/internal/clientaddr"
	"github.com/cplieger/subflux/internal/obs"
	"github.com/cplieger/subflux/internal/wirecodes"
	"github.com/cplieger/subflux/internal/wirespec"
)

//go:embed placeholder.html
var placeholder []byte

// csp is every product answer's Content-Security-Policy.
const csp = "default-src 'self'; script-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'"

// productMux is the mux both product ports serve: the page, the API, and the
// routes routes adds.
func productMux(api http.Handler, routes func(*http.ServeMux)) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		_, _ = w.Write(placeholder)
	})
	mux.Handle(wirespec.Prefix+"/", api)
	mux.Handle("/.well-known/", api)
	if routes != nil {
		routes(mux)
	}
	return mux
}

// handler is a product port's chain over mux, behind gate. The address
// middleware is outermost, resolving against trusted's set per request, so
// the access log and every later reader see one client address; it replaces
// the request, so it sits above Logging, whose request the gate copies the
// matched route back to. /healthz, /readyz and /metrics are the ops
// listener's (opsConfig).
func handler(m *obs.Metrics, gate httpserver.Middleware, trusted func() []netip.Prefix, det *clientaddr.Detector, mux http.Handler) http.Handler {
	resolver := func() clientaddr.Resolver { return clientaddr.New(trusted()) }
	logOpt, recoverOpt := httpMetrics(m)
	return httpserver.Chain(mux,
		clientaddr.Middleware(resolver, det),
		httpserver.Logging(append(pathParts(), logOpt, httpserver.WithClientIPFunc(clientIP))...),
		httpserver.Recoverer(recoverOpt, httpserver.WithRecoverResponder(wirecodes.Refuse())),
		gate,
		httpserver.NoStore(),
		httpserver.Gzip(),
	)
}

// shownParts are the parts of a path whose value the log of a request shows, in the order of
// the alphabet: names and numbers, and nothing that lets anybody in.
var shownParts = []string{"attempt", "id", "instance", "key", "name", "root", "round", "run", "server", "site", "source", "target", "try", "variant"}

func pathParts() (opts []httpserver.LogOption) {
	for _, part := range shownParts {
		opts = append(opts, httpserver.WithPathValue(part, func(string) bool { return true }))
	}
	return opts
}

// hstsMaxAge is the Strict-Transport-Security max-age, the one year
// httpserver's gates take at least.
const hstsMaxAge = 365 * 24 * time.Hour

// gateConfig is the one GateConfig both product ports' gates take: the
// authority list certs holds, the trusted set, what the API takes for a
// credential, the security headers and HSTS, every refusal
// answered through the catalog.
func gateConfig(certs *httpserver.Certs, trusted *httpserver.TrustedProxies, names func() httpserver.CredentialNames) httpserver.GateConfig {
	return httpserver.GateConfig{
		Certs:           certs,
		Trusted:         trusted,
		CredentialNames: names,
		Security:        []httpserver.SecurityOption{httpserver.WithCSP(csp), httpserver.WithReferrerPolicy("no-referrer")},
		HSTS:            httpserver.HSTS{MaxAge: hstsMaxAge},
		Errors:          wirecodes.Refuse(),
		Logger:          slog.Default(),
	}
}

// clientIP is the address clientaddr.Middleware resolved for r.
func clientIP(r *http.Request) string {
	a, ok := clientaddr.From(r.Context())
	if !ok {
		return ""
	}
	return a.IP().String()
}

// opsConfig is the ops listener on addr: GET /readyz over ready alone, GET /healthz
// over it and alive, and GET /metrics. It admits hosts, read per request
// so a save applies to the next scrape, and its requests stay out of
// http_requests_total, which counts the product ports' alone.
func opsConfig(addr string, m *obs.Metrics, hosts func() *httpserver.HostPolicy, ready health.Check, alive ...health.Check) httpserver.OpsConfig {
	return httpserver.OpsConfig{
		HostPolicy: hosts,
		Metrics:    m.Handler(),
		Healthz:    health.CheckHandler(append([]health.Check{ready}, alive...)...),
		Readyz:     health.CheckHandler(ready),
		Errors:     wirecodes.Refuse(),
		Setting:    OpsAddrSetting,
		Addr:       addr,
	}
}

func httpMetrics(m *obs.Metrics) (httpserver.LogOption, httpserver.RecoverOption) {
	return httpserver.WithRecordRouteMetric(m.RecordHTTP),
		httpserver.WithPanicHook(func(any, []byte) { m.RecordPanic() })
}

// httpPart serves the product ports, the HTTPS and the HTTP one, and ops beside them,
// through httpserver.RunWithOps: on ctx's end it waits within httpGrace for the product
// requests in flight while /healthz keeps answering, then stops ops within that
// listener's own grace. Either Serve returning first (a failed Accept) drains the same
// way before Run returns that error, so BeginDrain runs as the first shutdown starts and
// the verdict turns unhealthy before the requests in flight finish.
func (p *process) httpPart(product []httpserver.Served, ops *httpserver.Ops) lifecycle.Part {
	for i := range product {
		product[i].Server.RegisterOnShutdown(p.health.BeginDrain)
		product[i].Options = []httpserver.RunOption{httpserver.WithShutdownGrace(httpGrace)}
	}
	return lifecycle.Part{Name: "http server", Run: func(ctx context.Context) error {
		err := httpserver.RunWithOps(ctx, ops, product...)
		p.overran.Store(errors.Is(err, httpserver.ErrShutdownGraceExpired))
		return err
	}}
}

// servingCheck is the process's own verdict: Run sets it once the store is
// open and both product listeners are bound, so each serves from the first
// request the kernel queues, and the drain clears it before either product
// listener stops serving. Its reason is a fixed sentence, since the ops
// routes answer with no sign-in.
func servingCheck(verdict *health.Status) health.Check {
	return health.Check{Signal: verdict, Reason: "subflux is starting or shutting down"}
}

// healthProbeTimeout is the health subcommand's budget, below the image's
// HEALTHCHECK --timeout of 6 s, so the probe writes its reason before Docker
// stops it.
const healthProbeTimeout = probe.Budget

// The ops listener's setting and its address when that setting is blank.
const (
	OpsAddrSetting = "OPS_LISTEN_ADDR"
	defaultOpsAddr = ":29311"
)

// OpsAddr is the ops listener's address from OPS_LISTEN_ADDR's raw value:
// httpserver.ListenAddr's edge trim, and defaultOpsAddr when blank.
func OpsAddr(value string) string { return httpserver.ListenAddr(value, defaultOpsAddr) }

// ProbeHealth is the health subcommand: it GETs /healthz on addr, the ops
// listener's address, over loopback, answers 0 on a 2xx and 1 otherwise, and
// writes a failure to w naming OPS_LISTEN_ADDR, never its value.
func ProbeHealth(w io.Writer, addr string) int {
	return probe.CheckSetting(w, healthProbeTimeout, OpsAddrSetting, addr, "/healthz")
}
