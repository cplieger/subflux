package app

import (
	"net/http"
	"strings"
	"testing"

	"github.com/cplieger/subflux/internal/accounts"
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

// TestIsNetwork: only a network is in doubt while the gateway addresses cannot be read.
func TestIsNetwork(t *testing.T) {
	for entry, want := range map[string]bool{"192.0.2.7": false, "192.0.2.7/32": false, "2001:db8::1": false, "proxy": false, " 172.18.0.0/16 ": true, "2001:db8::/32": true} {
		if got := isNetwork(entry); got != want {
			t.Errorf("isNetwork(%q) = %v, want %v", entry, got, want)
		}
	}
}
