package app

import (
	"context"
	"log/slog"
	"net/netip"
	"slices"

	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/subflux/internal/errtext"
)

// proxySet is the live trusted-proxy set, whose entries the settings have checked.
type proxySet struct {
	set *httpserver.TrustedProxies
	// entries are those in force, which only apply changes.
	entries []string
}

// newProxySet builds the set over entries; its route watch runs until ctx
// ends or run returns.
func newProxySet(ctx context.Context, entries []string) *proxySet {
	set, _ := httpserver.NewTrustedProxies(ctx, entries, slog.Default())
	return &proxySet{set: set, entries: slices.Clone(entries)}
}

// live is the prefixes trusted now, what each request resolves against.
func (p *proxySet) live() []netip.Prefix { return p.set.Live() }

// apply swaps in entries when they differ from the set's and answers whether it
// did. The set is closed only at the end of the process, which is the one way it
// can fail.
func (p *proxySet) apply(entries []string) bool {
	if slices.Equal(entries, p.entries) {
		return false
	}
	if _, err := p.set.Replace(entries); err != nil {
		slog.Info("the trusted_proxies change could not be applied", "err", errtext.Line(err), "error_type", errtext.Type(err))
		return false
	}
	p.entries = slices.Clone(entries)
	return true
}

// run closes the set once ctx ends.
func (p *proxySet) run(ctx context.Context) error {
	<-ctx.Done()
	return p.close()
}

func (p *proxySet) close() error { return p.set.Close() }
