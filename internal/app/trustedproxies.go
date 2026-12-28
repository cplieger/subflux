package app

import (
	"context"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/status"
)

// proxyRecheck is how often the condition is read again from the set. A network
// change re-checks the set itself at once and tells the app nothing, so only the
// condition lags, by at most this.
const proxyRecheck = 10 * time.Second

// proxySet is the live trusted-proxy set, whose entries the settings have
// checked, and the condition trusted_proxies_unverifiable while the gateway
// addresses cannot be read and a network is listed, which then counts for
// nothing.
type proxySet struct {
	set     *httpserver.TrustedProxies
	alerts  *status.Store
	entries []string
	mu      sync.Mutex
}

// newProxySet builds the set over entries; its route watch runs until ctx
// ends or run returns.
func newProxySet(ctx context.Context, entries []string, alerts *status.Store) *proxySet {
	set, _ := httpserver.NewTrustedProxies(ctx, entries, slog.Default())
	p := &proxySet{set: set, alerts: alerts, entries: slices.Clone(entries)}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reportLocked()
	return p
}

// live is the prefixes trusted now, what each request resolves against.
func (p *proxySet) live() []netip.Prefix { return p.set.Live() }

// apply swaps in entries when they differ from the set's, re-derives the
// condition and answers whether it did. The set is closed only at the end of
// the process, which is the one way it can fail.
func (p *proxySet) apply(entries []string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if slices.Equal(entries, p.entries) {
		return false
	}
	if _, err := p.set.Replace(entries); err != nil {
		slog.Info("the trusted_proxies change could not be applied", "err", errtext.Line(err), "error_type", errtext.Type(err))
		return false
	}
	p.entries = slices.Clone(entries)
	p.reportLocked()
	return true
}

// reportLocked raises the condition; p.mu is held.
func (p *proxySet) reportLocked() {
	p.alerts.Report(status.CodeTrustedProxiesUnverifiable, "", p.set.Refused().RoutesUnreadable && slices.ContainsFunc(p.entries, isNetwork), nil)
}

// isNetwork reports whether a trusted_proxies entry names more than one address.
func isNetwork(entry string) bool {
	p, err := netip.ParsePrefix(strings.TrimSpace(entry))
	return err == nil && !p.IsSingleIP()
}

// run re-derives the condition every proxyRecheck until ctx ends, then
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
