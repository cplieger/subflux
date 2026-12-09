// Package clientaddr resolves a request's client address against
// trusted_proxies, decides whether that client is local and watches for
// public exposure. It imports no subflux package.
package clientaddr

import (
	"net/http"
	"net/netip"
	"slices"
	"strings"

	"github.com/cplieger/access"
	"github.com/cplieger/go/httpserver/v3"
)

// Resolver is one trusted-proxy list; its zero value trusts no proxy.
type Resolver struct{ trusted []netip.Prefix }

// New takes settings.Server's trusted-proxy prefixes; nil trusts no proxy.
func New(trusted []netip.Prefix) Resolver {
	return Resolver{trusted: slices.Clone(trusted)}
}

// Client is the one client resolver access is given: the
// httpserver.ResolveClient walk over the trusted list, with its provenance.
func (r Resolver) Client(req *http.Request) access.ClientAddr {
	return r.addrOf(req, r.resolve(req))
}

func (r Resolver) resolve(req *http.Request) httpserver.ClientResolution {
	return httpserver.ResolveClient(req, r.trusted...)
}

// https is access.ClientAddr.Secure for req, resolved as res, and the
// exposure detector's plain-HTTP rule. A trusted peer's request is HTTPS when
// the peer says the client reached it over TLS (res.ForwardedHTTPS) and a
// single-address entry lists it: port 8374 serves plain HTTP, so a wider
// entry would let any host inside it vouch for a plain request. Any other
// peer's request is HTTPS only over TLS.
func (r Resolver) https(req *http.Request, res httpserver.ClientResolution) bool {
	if res.PeerTrusted {
		return res.ForwardedHTTPS && r.listsAlone(res.Peer)
	}
	return req.TLS != nil
}

// listsAlone reports a single-address trusted entry holding peer, matched as
// httpserver.ResolveClient matches it, an IPv4 peer against its IPv4-mapped
// form too.
func (r Resolver) listsAlone(peer netip.Addr) bool {
	mapped := netip.AddrFrom16(peer.As16())
	return slices.ContainsFunc(r.trusted, func(p netip.Prefix) bool {
		return p.IsSingleIP() && (p.Contains(peer) || (peer.Is4() && p.Contains(mapped)))
	})
}

func forwardedHTTPS(req *http.Request) bool {
	first, _, _ := strings.Cut(req.Header.Get("X-Forwarded-Proto"), ",")
	return strings.EqualFold(strings.TrimSpace(first), "https")
}

// addrOf maps res onto access's provenance: a trusted peer either forwarded
// a client or none, and an untrusted one either sent forwarding headers or
// is the client. Secure is https's answer for req.
func (r Resolver) addrOf(req *http.Request, res httpserver.ClientResolution) access.ClientAddr {
	c := access.ClientAddr{Peer: res.Peer, Secure: r.https(req, res)}
	switch {
	case res.Forwarded:
		c.Via, c.Forwarded = access.ViaProxy, res.IP
	case res.PeerTrusted:
		c.Via = access.ViaProxyNoClient
	case res.UntrustedForwarding:
		c.Via = access.ViaUntrustedForwarding
	default:
		c.Via = access.ViaDirect
	}
	return c
}
