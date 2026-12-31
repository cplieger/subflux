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

// Resolver is one trusted-proxy set; its zero value trusts no proxy.
type Resolver struct{ trusted []netip.Prefix }

// New takes the live trusted-proxy set, httpserver.TrustedProxies.Live; nil
// trusts no proxy.
func New(trusted []netip.Prefix) Resolver {
	return Resolver{trusted: slices.Clone(trusted)}
}

// Client is the one client resolver access is given: the
// httpserver.ResolveClient walk over the trusted set, with its provenance.
func (r Resolver) Client(req *http.Request) access.ClientAddr {
	return addrOf(req, r.resolve(req))
}

func (r Resolver) resolve(req *http.Request) httpserver.ClientResolution {
	return httpserver.ResolveClient(req, r.trusted...)
}

// secure is access.ClientAddr.Secure for req, resolved as res, and the
// exposure detector's plain-HTTP rule: a request a trusted peer forwards is HTTPS
// when the peer says the client reached it over TLS (res.ForwardedHTTPS), any
// other only over TLS. A trusted peer that writes no forwarding header is a
// neighbour of the proxy in a trusted network, which calls for itself; from a
// proxy trusted by its own address httpserver's gate refuses such a request.
func secure(req *http.Request, res httpserver.ClientResolution) bool {
	if res.PeerTrusted && res.ForwardingSeen {
		return res.ForwardedHTTPS
	}
	return req.TLS != nil
}

func forwardedHTTPS(req *http.Request) bool {
	first, _, _ := strings.Cut(req.Header.Get("X-Forwarded-Proto"), ",")
	return strings.EqualFold(strings.TrimSpace(first), "https")
}

// addrOf maps res onto access's provenance. The peer is the client itself unless
// the request carries a forwarding header, whoever wrote it, or the peer is a
// trusted proxy: one that forwards no client may still carry somebody else.
// Secure is secure's answer for req.
func addrOf(req *http.Request, res httpserver.ClientResolution) access.ClientAddr {
	c := access.ClientAddr{Peer: res.Peer, Direct: !res.PeerTrusted && !res.ForwardingSeen, Secure: secure(req, res)}
	if res.Forwarded {
		c.Forwarded = res.IP
	}
	return c
}
