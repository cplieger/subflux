package app

import (
	"context"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/storewire/reachapi"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/settingscalls"
)

// proxySet is the live trusted-proxy set, whose entries the settings have checked.
type proxySet struct {
	set *httpserver.TrustedProxies
	// unreadable says that the host's own addresses cannot be read, so the set trusts no
	// network.
	unreadable func() bool
	// entries are those in force, which only apply changes.
	entries  []string
	networks atomic.Bool // entries hold a network
}

// proxyRecheck is how often blind is asked: the set tells nobody when it changes.
const proxyRecheck = 10 * time.Second

// newProxySet builds the set over entries; its route watch runs until ctx
// ends or run returns.
func newProxySet(ctx context.Context, entries []string) *proxySet {
	set, _ := httpserver.NewTrustedProxies(ctx, entries, slog.Default())
	p := &proxySet{set: set, unreadable: func() bool { return set.Refused().RoutesUnreadable }}
	p.keep(entries)
	return p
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
		slog.Info("proxy.trusted.unapplied", "error", errtext.Line(err), "", errtext.Detail(err))
		return false
	}
	p.keep(entries)
	return true
}

func (p *proxySet) keep(entries []string) {
	p.entries = slices.Clone(entries)
	p.networks.Store(slices.ContainsFunc(entries, func(e string) bool {
		n, err := netip.ParsePrefix(strings.TrimSpace(e))
		return err == nil && !n.IsSingleIP()
	}))
}

// blind reports whether a listed network counts for nothing.
func (p *proxySet) blind() bool { return p.networks.Load() && p.unreadable() }

// reaches answers which way of r into subflux would end with next. It reads the
// host's routes anew.
func (p *proxySet) reaches(r *http.Request, next accounts.Reach) settingscalls.Ends {
	names, _ := httpserver.NewAuthorities(nil, origins(next.Hosts()))
	found, admits := p.set.Check(r, next.TrustedProxies)
	return settingscalls.Ends{Name: !names.Admits(r), Proxy: !admits, Relay: len(found.Relays) > 0}
}

// judge answers what comes with trusting proxy too, or that nobody can tell.
func (p *proxySet) judge(proxy string) ([]errcode.Code, error) {
	found, _ := p.set.Check(nil, []string{proxy})
	n, err := netip.ParsePrefix(strings.TrimSpace(proxy))
	switch {
	case found.RoutesUnreadable:
		return nil, errcode.FieldErrors{{Path: reachProxies, Code: reachapi.CodeAddressesUnread}}
	case len(found.Relays) > 0:
		return []errcode.Code{reachapi.CodeGateway}, nil
	case err == nil && !n.IsSingleIP():
		return []errcode.Code{reachapi.CodeNetwork}, nil
	}
	return nil, nil
}

// run tells whether the set is blind until ctx ends, and closes it then.
func (p *proxySet) run(ctx context.Context, tell func(blind bool)) error {
	t := time.NewTicker(proxyRecheck)
	defer t.Stop()
	for {
		tell(p.blind())
		select {
		case <-ctx.Done():
			return p.close()
		case <-t.C:
		}
	}
}

func (p *proxySet) close() error { return p.set.Close() }
