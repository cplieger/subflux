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
	"github.com/cplieger/go/httpserver/v2"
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
	return addrOf(req, r.resolve(req))
}

func (r Resolver) resolve(req *http.Request) httpserver.ClientResolution {
	return httpserver.ResolveClient(req, r.trusted...)
}

// https reports req.TLS, or a peer res trusted saying the client reached it
// over TLS (res.ForwardedHTTPS): access.ClientAddr.Secure and the exposure
// detector's plain-HTTP rule. It is false behind an unlisted TLS proxy.
func https(req *http.Request, res httpserver.ClientResolution) bool {
	return req.TLS != nil || res.ForwardedHTTPS
}

func forwardedHTTPS(req *http.Request) bool {
	first, _, _ := strings.Cut(req.Header.Get("X-Forwarded-Proto"), ",")
	return strings.EqualFold(strings.TrimSpace(first), "https")
}

// addrOf maps res onto access's provenance: a trusted peer either forwarded
// a client or none, and an untrusted one either sent forwarding headers or
// is the client. Secure is https's answer for req.
func addrOf(req *http.Request, res httpserver.ClientResolution) access.ClientAddr {
	c := access.ClientAddr{Peer: res.Peer, Secure: https(req, res)}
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
