package app

import (
	"context"
	"log/slog"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/status"
)

// proxyRecheck is how often the trusted-proxy conditions re-read the set's
// refusals. A network change re-checks the set itself at once and tells the
// app nothing, so only the conditions lag, by at most this.
const proxyRecheck = 10 * time.Second

// proxySet is the live trusted-proxy set over the server section in force
// and the conditions its refusals raise: trusted_proxies_refused for each
// refused position, and trusted_proxies_unverifiable while the gateway
// addresses cannot be read and an entry is stored. A refusal trusts no
// proxy and never fails start.
type proxySet struct {
	set     *httpserver.TrustedProxies
	alerts  *status.Store
	entries []string
	mu      sync.Mutex
}

// newProxySet builds the set over entries; its route watch runs until ctx
// ends or run returns.
func newProxySet(ctx context.Context, entries []string, alerts *status.Store) *proxySet {
	set, refused := httpserver.NewTrustedProxies(ctx, entries, slog.Default())
	p := &proxySet{set: set, alerts: alerts, entries: slices.Clone(entries)}
	warnRefused(refused)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reportLocked()
	return p
}

// live is the prefixes trusted now, what each request resolves against.
func (p *proxySet) live() []netip.Prefix { return p.set.Live() }

// apply swaps in entries through Replace when they differ from the set's,
// with no restart, and re-derives the conditions. A Replace error (the set
// closed at shutdown) leaves the set and its conditions as they were and is
// logged: the activation that called apply has already reached the store,
// so the next start checks the saved entries.
func (p *proxySet) apply(entries []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if slices.Equal(entries, p.entries) {
		return
	}
	refused, err := p.set.Replace(entries)
	if err != nil {
		slog.Info("the trusted_proxies change is not applied now; the next start checks the saved entries", "err", errtext.Line(err), "error_type", errtext.Type(err))
		return
	}
	p.entries = slices.Clone(entries)
	warnRefused(refused)
	p.reportLocked()
}

func warnRefused(positions []int) {
	if len(positions) > 0 {
		slog.Warn("a trusted_proxies entry is refused, so no proxy is trusted", "positions", positions)
	}
}

// reportLocked raises the conditions from the set's refusals, each stored
// entry's position a configured trusted_proxy id; p.mu is held.
func (p *proxySet) reportLocked() {
	r := p.set.Refused()
	ids := make([]string, len(p.entries))
	for i := range p.entries {
		ids[i] = strconv.Itoa(i)
	}
	p.alerts.Configure(status.SubjectTrustedProxy, ids)
	for i, id := range ids {
		p.alerts.Report(status.CodeTrustedProxiesRefused, id, slices.Contains(r.Positions, i), nil)
	}
	p.alerts.Report(status.CodeTrustedProxiesUnverifiable, "", r.RoutesUnreadable && len(ids) > 0, nil)
}

// run re-derives the conditions every proxyRecheck until ctx ends, then
// closes the set.
func (p *proxySet) run(ctx context.Context) error {
	t := time.NewTicker(proxyRecheck)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return p.set.Close()
		case <-t.C:
			p.mu.Lock()
			p.reportLocked()
			p.mu.Unlock()
		}
	}
}

// close stops the route watch for a serve that failed before run started.
func (p *proxySet) close() error { return p.set.Close() }
