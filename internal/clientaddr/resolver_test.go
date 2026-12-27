package clientaddr

import (
	"crypto/tls"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/cplieger/access"
	"github.com/cplieger/access/account"
	"github.com/cplieger/go/httpserver/v3"
)

const proxyAddr = "192.0.2.2"

var listedProxy = []netip.Prefix{netip.MustParsePrefix(proxyAddr + "/32")}

func request(remote string, header ...string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
	req.RemoteAddr = remote
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Add(header[i], header[i+1])
	}
	return req
}

// noForwarder is a host with no forwarders.
func noForwarder(netip.Addr) bool { return false }

// local is the locality rule access applies to a resolved client.
func local(c access.ClientAddr, forwarder func(netip.Addr) bool) bool {
	return account.Locality{Forwarder: forwarder}.Local(c)
}

func TestLocalIsTheDirectSocketPeer(t *testing.T) {
	r := New(listedProxy)
	cases := []struct {
		name  string
		req   *http.Request
		local bool
	}{
		{"loopback with no header", request("127.0.0.1:5000"), true},
		{"IPv6 loopback with no header", request("[::1]:5000"), true},
		{"private with no header", request("192.168.1.5:5000"), true},
		{"unique local with no header", request("[fd00::5]:5000"), true},
		{"unlisted proxy adding no header", request("172.17.0.1:5000"), true},
		{"IPv4-mapped private peer", request("[::ffff:192.168.1.5]:5000"), true},
		{"listed proxy forwarding a private client", request(proxyAddr+":443", "X-Forwarded-For", "192.168.1.9"), false},
		{"listed proxy forwarding a loopback client", request(proxyAddr+":443", "X-Forwarded-For", "127.0.0.1"), false},
		{"IPv4-mapped listed proxy forwarding a private client", request("[::ffff:"+proxyAddr+"]:443", "X-Forwarded-For", "192.168.1.9"), false},
		{"listed proxy forwarding a public client", request(proxyAddr+":443", "X-Forwarded-For", "203.0.113.7"), false},
		{"listed proxy forwarding nothing", request(proxyAddr + ":443"), false},
		{"listed proxy forwarding only listed hops", request(proxyAddr+":443", "X-Forwarded-For", proxyAddr), false},
		{"listed proxy forwarding no usable address", request(proxyAddr+":443", "X-Forwarded-For", "unknown"), false},
		{"unlisted peer sending X-Forwarded-For", request("192.168.1.5:5000", "X-Forwarded-For", "192.168.1.9"), false},
		{"unlisted peer sending X-Real-IP", request("192.168.1.5:5000", "X-Real-IP", "127.0.0.1"), false},
		{"unlisted peer sending Forwarded", request("192.168.1.5:5000", "Forwarded", "for=127.0.0.1"), false},
		{"public client", request("203.0.113.7:5000"), false},
		{"IPv4-mapped public peer", request("[::ffff:203.0.113.7]:5000"), false},
		{"carrier-grade NAT peer", request("100.64.0.1:5000"), false},
		{"IPv4 link-local peer", request("169.254.1.1:5000"), false},
		{"IPv6 link-local peer", request("[fe80::1]:5000"), false},
		{"peer that is not an address", request("@"), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := local(r.Client(c.req), noForwarder); got != c.local {
				t.Errorf("local(Client) = %v, want %v (client %+v)", got, c.local, r.Client(c.req))
			}
		})
	}
	loop := netip.MustParseAddr("127.0.0.1")
	t.Run("only ViaDirect is local", func(t *testing.T) {
		for _, c := range []access.ClientAddr{
			{Peer: loop},
			{Peer: loop, Via: access.ViaProxy, Forwarded: loop},
			{Peer: loop, Via: access.ViaProxyNoClient},
			{Peer: loop, Via: access.ViaUntrustedForwarding},
		} {
			if local(c, noForwarder) {
				t.Errorf("local(%+v) = true, want false", c)
			}
		}
		if !local(access.ClientAddr{Peer: loop, Via: access.ViaDirect}, noForwarder) {
			t.Error("local(a direct loopback peer) = false, want true")
		}
	})
	t.Run("a direct peer that is a forwarder is not local", func(t *testing.T) {
		gateway := netip.MustParseAddr("172.17.0.1")
		var asked []netip.Addr
		forwarder := func(a netip.Addr) bool {
			asked = append(asked, a)
			return a == gateway
		}
		if local(r.Client(request("172.17.0.1:5000")), forwarder) {
			t.Error("local(the host's bridge gateway) = true, want false")
		}
		if !local(r.Client(request("192.168.1.5:5000")), forwarder) {
			t.Error("local(a private peer that is no forwarder) = false, want true")
		}
		if want := []netip.Addr{gateway, netip.MustParseAddr("192.168.1.5")}; !slices.Equal(asked, want) {
			t.Errorf("forwarder asked %v, want %v", asked, want)
		}
	})
	t.Run("a failed forwarder read is not local", func(t *testing.T) {
		quiet := httpserver.WithForwarderLogger(slog.New(slog.DiscardHandler))
		noIfaces := httpserver.WithInterfaceAddrs(func() ([]httpserver.InterfaceAddrs, error) { return nil, nil })
		direct := access.ClientAddr{Peer: netip.MustParseAddr("192.168.1.5"), Via: access.ViaDirect}
		failed := httpserver.NewForwarderCheck(httpserver.WithRouteFiles(filepath.Join(t.TempDir(), "absent"), ""), noIfaces, quiet)
		if local(direct, failed.IsForwarder) {
			t.Error("Local with an unreadable route table = true, want false")
		}
		routes := filepath.Join(t.TempDir(), "route")
		header := "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\tMTU\tWindow\tIRTT\n"
		if err := os.WriteFile(routes, []byte(header), 0o600); err != nil {
			t.Fatal(err)
		}
		read := httpserver.NewForwarderCheck(httpserver.WithRouteFiles(routes, filepath.Join(t.TempDir(), "absent6")), noIfaces, quiet)
		if !local(direct, read.IsForwarder) {
			t.Error("Local with a readable host that forwards nothing = false, want true")
		}
	})
	t.Run("a nil forwarder makes no client local", func(t *testing.T) {
		if local(access.ClientAddr{Peer: loop, Via: access.ViaDirect}, nil) {
			t.Error("local(direct loopback, nil) = true, want false")
		}
	})
	t.Run("the zero resolver trusts no proxy", func(t *testing.T) {
		var zero Resolver
		c := zero.Client(request(proxyAddr+":443", "X-Forwarded-For", "192.168.1.9"))
		if c.Via != access.ViaUntrustedForwarding || local(c, noForwarder) {
			t.Errorf("zero resolver: %+v, want an untrusted forwarding, non-local client", c)
		}
	})
}

func TestClientCarriesProvenance(t *testing.T) {
	r := New(append(slices.Clone(listedProxy), netip.MustParsePrefix("192.0.2.3/32")))
	proxy, peer := netip.MustParseAddr(proxyAddr), netip.MustParseAddr("192.168.1.5")
	cases := []struct {
		name string
		req  *http.Request
		want access.ClientAddr
	}{
		{
			name: "a listed proxy forwarding a client",
			req:  request(proxyAddr+":443", "X-Forwarded-For", "203.0.113.7"),
			want: access.ClientAddr{Peer: proxy, Forwarded: netip.MustParseAddr("203.0.113.7"), Via: access.ViaProxy},
		},
		{
			name: "a listed proxy forwarding nothing",
			req:  request(proxyAddr + ":443"),
			want: access.ClientAddr{Peer: proxy, Via: access.ViaProxyNoClient},
		},
		{
			name: "a listed proxy forwarding only listed hops",
			req:  request(proxyAddr+":443", "X-Forwarded-For", "192.0.2.3"),
			want: access.ClientAddr{Peer: proxy, Via: access.ViaProxyNoClient},
		},
		{
			name: "an unlisted peer forwarding",
			req:  request("192.168.1.5:5000", "X-Forwarded-For", "203.0.113.7"),
			want: access.ClientAddr{Peer: peer, Via: access.ViaUntrustedForwarding},
		},
		{
			name: "an unlisted peer sending nothing",
			req:  request("192.168.1.5:5000"),
			want: access.ClientAddr{Peer: peer, Via: access.ViaDirect},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := r.Client(c.req); got != c.want {
				t.Errorf("Client = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestNewCopiesTrusted(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix(proxyAddr + "/32")}
	r := New(trusted)
	trusted[0] = netip.MustParsePrefix("192.0.2.0/24")
	if r.Client(request(proxyAddr+":443", "X-Forwarded-For", "192.168.1.9")).Via != access.ViaProxy {
		t.Error("a change to the caller's slice reached the resolver")
	}
}

// TestSecureFollowsTheMap: a request a trusted peer forwards is secure when the peer
// says https, any other only over TLS, a trusted peer's own included. The
// trusted set is the resolver's input, whatever its prefixes.
func TestSecureFollowsTheMap(t *testing.T) {
	overTLS := func(req *http.Request) *http.Request {
		req.TLS = &tls.ConnectionState{}
		return req
	}
	const peer = "198.51.100.2"
	sets := map[string][]netip.Prefix{
		"one address":                    {netip.MustParsePrefix(peer + "/32")},
		"the peer within a wider prefix": {netip.MustParsePrefix("198.51.100.0/30")},
	}
	cases := []struct {
		name string
		req  *http.Request
		want bool
	}{
		{"trusted peer forwarding https", request(peer+":80", "X-Forwarded-Proto", "https"), true},
		{"trusted peer forwarding http", request(peer+":80", "X-Forwarded-Proto", "http"), false},
		{"trusted peer over TLS calling for itself", overTLS(request(peer + ":443")), true},
		{"trusted plain peer calling for itself", request(peer + ":80"), false},
		{"trusted peer over TLS forwarding a client it names no scheme for", overTLS(request(peer+":443", "X-Forwarded-For", "203.0.113.9")), false},
		{"untrusted peer over TLS", overTLS(request("203.0.113.7:5000")), true},
		{"untrusted peer forwarding https", request("203.0.113.7:80", "X-Forwarded-Proto", "https"), false},
		{"untrusted plain peer", request("203.0.113.7:5000"), false},
		{"trusted peer forwarding HTTPS in any case", request(peer+":80", "X-Forwarded-Proto", " HTTPS "), true},
		{"trusted peer forwarding a list starting https", request(peer+":80", "X-Forwarded-Proto", "https, http"), false},
		{"trusted peer repeating the field", request(peer+":80", "X-Forwarded-Proto", "https", "X-Forwarded-Proto", "https"), false},
		{"IPv4-mapped trusted peer forwarding https", request("[::ffff:"+peer+"]:80", "X-Forwarded-Proto", "https"), true},
		{"zoned IPv4-mapped peer forwarding https", request("[::ffff:"+peer+"%eth0]:80", "X-Forwarded-Proto", "https"), false},
	}
	for set, trusted := range sets {
		r := New(trusted)
		for _, c := range cases {
			t.Run(set+" "+c.name, func(t *testing.T) {
				if got := r.Client(c.req).Secure; got != c.want {
					t.Errorf("Secure = %v, want %v", got, c.want)
				}
			})
		}
	}
}
