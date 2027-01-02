package app

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/access/accessadmin"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/settingscalls"
)

// forwardedClient sends GET / to b's product listener with X-Forwarded-For
// naming a documentation client, and reports whether that request's access
// line recorded the forwarded client.
func forwardedClient(t *testing.T, b *booted, logs *syncBuffer) bool {
	t.Helper()
	lines := func() []string {
		var out []string
		for l := range strings.SplitSeq(logs.String(), "\n") {
			if strings.Contains(l, `"path":"/"`) {
				out = append(out, l)
			}
		}
		return out
	}
	before := len(lines())
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+b.addr+"/", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	req.Header.Set("X-Forwarded-Proto", "https")
	resp, err := bundleClient(t, b).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if !eventually(func() bool { return len(lines()) > before }) {
		t.Fatal("the access log recorded no line for GET /")
	}
	got := lines()
	return strings.Contains(got[len(got)-1], `"client_ip":"203.0.113.9"`)
}

// TestProxySaveTakesEffectWithoutRestart: from the save on, a proxy's word for
// its client is believed, and no longer once it is taken off the list.
func TestProxySaveTakesEffectWithoutRestart(t *testing.T) {
	logs := &syncBuffer{}
	b := boot(t, nil, func(c *Config) { c.LogOutput = logs })
	if forwardedClient(t, b, logs) {
		t.Error("X-Forwarded-For of a peer nobody listed was believed")
	}
	b.stores.reach(t, accounts.Reach{Names: []string{}, TrustedProxies: []string{"127.0.0.1"}})
	if !eventually(func() bool { return forwardedClient(t, b, logs) }) {
		t.Error("X-Forwarded-For of the saved proxy was not believed")
	}
	b.stores.reach(t, accounts.Reach{Names: []string{}, TrustedProxies: []string{}})
	if !eventually(func() bool { return !forwardedClient(t, b, logs) }) {
		t.Error("X-Forwarded-For of a proxy taken off the list is still believed")
	}
}

// TestProxiesUnverifiable: a listed network that counts for nothing is said, and an
// address counts all the same.
func TestProxiesUnverifiable(t *testing.T) {
	set := newProxySet(t.Context(), []string{"192.0.2.9"})
	t.Cleanup(func() { _ = set.close() })
	set.unreadable = func() bool { return true }
	if set.blind() {
		t.Error("a list of one address needs no gateway, but is said not to count")
	}
	set.apply([]string{"192.0.2.9", "198.51.100.0/24"})
	if !set.blind() {
		t.Error("nobody says that the listed network does not count")
	}
	set.unreadable = func() bool { return false }
	if set.blind() {
		t.Error("it is still said once the host's addresses can be read")
	}
}

// TestReachesSaysWhatEnds: a save says which way into subflux it would end for the
// person who sends it, and when a proxy's address is one that strangers have too.
func TestReachesSaysWhatEnds(t *testing.T) {
	const proxy = "192.0.2.9"
	set := newProxySet(t.Context(), []string{proxy})
	t.Cleanup(func() { _ = set.close() })
	direct := tlsRequest(remotePeer, "nas.lan:29310", "/api/signin/reach")
	through := httptest.NewRequestWithContext(t.Context(), http.MethodPut, "http://subflux.example/api/signin/reach", http.NoBody)
	through.RemoteAddr = proxy + ":40000"
	through.Header.Set("X-Forwarded-Proto", "https")
	through.Header.Set("X-Forwarded-For", "203.0.113.9")
	named := func(names []string, proxies ...string) accounts.Reach {
		return accounts.Reach{Address: "https://subflux.example", Names: names, TrustedProxies: proxies}
	}
	nas := []string{"nas.lan"}
	for name, c := range map[string]struct {
		r    *http.Request
		next accounts.Reach
		want settingscalls.Ends
	}{
		"nothing changes":                   {direct, named(nas, proxy), settingscalls.Ends{}},
		"the name it came by goes":          {direct, named(nil, proxy), settingscalls.Ends{Name: true}},
		"no proxy, for who came without it": {direct, named(nas), settingscalls.Ends{}},
		"the proxy it came by goes":         {through, named(nas), settingscalls.Ends{Proxy: true}},
		"the proxy as part of its network":  {through, named(nas, "192.0.2.0/24"), settingscalls.Ends{}},
		"another proxy beside it":           {through, named(nas, proxy, "192.0.2.10"), settingscalls.Ends{}},
	} {
		t.Run(name, func(t *testing.T) {
			if got := set.reaches(c.r, c.next); got != c.want {
				t.Errorf("%+v, want %+v", got, c.want)
			}
		})
	}
	t.Run("an address of this host", func(t *testing.T) {
		if got, own := set.reaches(direct, named(nas, ownAddress(t))), (settingscalls.Ends{Relay: true}); got != own {
			t.Errorf("%+v, want %+v", got, own)
		}
	})
}

// ownAddress is an address of this host that a published port can hand strangers on
// under.
func ownAddress(t *testing.T) string {
	t.Helper()
	all, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range all {
		if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() && !p.Addr().IsLoopback() {
			return p.Addr().String()
		}
	}
	t.Skip("this host has no address but loopback")
	return ""
}

// TestProxyFromTheServer: a command on the server lets a new subflux be reached through its
// proxy, and another one forgets what keeps people out.
func TestProxyFromTheServer(t *testing.T) {
	b := boot(t, nil, nil)
	owner(t, b)
	now := func() accounts.Reach {
		t.Helper()
		var r accounts.Reach
		if err := b.stores.accounts.Read(t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) (err error) {
			r, err = b.stores.signIn.Reach.Get(ctx, tx)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return r
	}
	for range 2 { // the same proxy twice is one
		onServer(t, b, "set-address", "https://subflux.example", "--proxy", "192.0.2.5")
	}
	if r := now(); r.Address != "https://subflux.example" || !slices.Equal(r.TrustedProxies, []string{"192.0.2.5"}) {
		t.Errorf("after set-address with a proxy: %+v", r)
	}
	for proxy, want := range map[string]string{" 198.51.100.0/24": "whole network", ownAddress(t): "its gateway"} {
		var said strings.Builder
		trust := accessadmin.Command{Program: "subflux", Socket: b.paths.Socket, Args: []string{"set-address", "https://subflux.example", "--proxy", proxy}, Stdout: &said, Stderr: &said}
		if code := accessadmin.Run(t.Context(), trust); code != 0 || !strings.Contains(said.String(), want) {
			t.Errorf("trusting %q = %d %q, want it to say what comes with it", proxy, code, &said)
		}
	}
	if err := b.stores.AllowHosts(t.Context(), []string{"nas.example"}); err != nil {
		t.Fatal(err)
	}
	if r := now(); len(r.TrustedProxies) != 3 || len(r.Names) != 1 {
		t.Fatalf("before reset-reach: %+v, want three proxies and a name", r)
	}
	onServer(t, b, "reset-reach")
	if r := now(); r.Address != "https://subflux.example" || len(r.TrustedProxies)+len(r.Names) != 0 {
		t.Errorf("after reset-reach: %+v, want the address alone", r)
	}
	if err := b.stores.accounts.Save(t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, err := tx.ExecContext(ctx, `update settings_sections set body = '{"address' where name = 'reach'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	onServer(t, b, "set-address", "https://other.example")
	if r := now(); r.Address != "https://other.example" {
		t.Errorf("over a section that nobody can read: %+v, want the address", r)
	}
}
