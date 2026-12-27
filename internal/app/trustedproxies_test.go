package app

import (
	"encoding/binary"
	"encoding/hex"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"testing"

	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/status"
	"go.yaml.in/yaml/v4"
)

const proxiesRefused = status.ConditionCode("trusted_proxies_refused")

// saveErrors is the field errors a Save of text answers.
func saveErrors(t *testing.T, b *booted, text string) []formschema.FieldError {
	t.Helper()
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		t.Fatal(err)
	}
	_, errs, err := b.svc.Save(t.Context(), doc.Content[0], b.svc.Snapshot().Revision())
	if err != nil {
		t.Fatalf("Save(%q) = %v", text, err)
	}
	return errs
}

// refusesAt reports whether errs hold exactly one error per index, each at
// server.trusted_proxies[i] and saying what an entry is.
func refusesAt(errs []formschema.FieldError, indexes ...string) bool {
	if len(errs) != len(indexes) {
		return false
	}
	for i, e := range errs {
		if e.Path != "server.trusted_proxies["+indexes[i]+"]" || !strings.Contains(e.Message, "IP address or its network") {
			return false
		}
	}
	return true
}

// defaultGateway is an IPv4 default gateway the host's route table names,
// read as httpserver reads it; the test skips on a host with none.
func defaultGateway(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("/proc/net/route")
	if err != nil {
		t.Skipf("no route table: %v", err)
	}
	for _, line := range strings.Split(string(data), "\n")[1:] {
		f := strings.Fields(line)
		if len(f) < 4 || f[1] != "00000000" {
			continue
		}
		raw, err := hex.DecodeString(f[2])
		if err != nil || len(raw) != 4 {
			continue
		}
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], binary.BigEndian.Uint32(raw))
		if a := netip.AddrFrom4(b); !a.IsUnspecified() {
			return a.String()
		}
	}
	t.Skip("the host has no IPv4 default gateway")
	return ""
}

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

func bootLogged(t *testing.T, text string) (*booted, *syncBuffer) {
	t.Helper()
	logs := &syncBuffer{}
	return boot(t, text, func(c *Config) { c.LogOutput = logs }), logs
}

func TestSaveRefusesEverybodyAsProxy(t *testing.T) {
	b := boot(t, validLanguages, nil)
	errs := saveErrors(t, b, validLanguages+"server:\n  trusted_proxies: [192.0.2.7, 0.0.0.0/0, '::/64', proxy]\n")
	if !refusesAt(errs, "1", "2", "3") {
		t.Errorf("Save = %v, want refusals at indexes 1 to 3", errs)
	}
	if srv, _ := b.svc.Snapshot().Server(); len(srv.TrustedProxies()) != 0 {
		t.Errorf("a refused Save left %v trusted", srv.TrustedProxies())
	}
}

// TestSaveTakesNetworksAndTheGateway: a network is a proxy entry, and so is the
// host's default gateway when it is listed by itself.
func TestSaveTakesNetworksAndTheGateway(t *testing.T) {
	gw := defaultGateway(t)
	b := boot(t, validLanguages, nil)
	if errs := saveErrors(t, b, validLanguages+"server:\n  trusted_proxies: [192.0.2.0/24, '2001:db8::/32', '"+gw+"']\n"); len(errs) != 0 {
		t.Errorf("Save = %v, want it committed", errs)
	}
}

// TestStoredRefusedEntryIsLeftOut seeds an entry that covers everybody beside a good
// one, as an existing file can hold it: start succeeds, the condition names its
// position, and the good one still counts.
func TestStoredRefusedEntryIsLeftOut(t *testing.T) {
	b, logs := bootLogged(t, validLanguages+"server:\n  trusted_proxies: [0.0.0.0/0, 127.0.0.1]\n")
	if !b.healthy() {
		t.Error("start with a stored refused entry is not healthy")
	}
	if !hasCondition(b.status, proxiesRefused, "0") || hasCondition(b.status, proxiesRefused, "1") {
		t.Error("trusted_proxies_refused does not name position 0 alone")
	}
	if !forwardedClient(t, b, logs) {
		t.Error("X-Forwarded-For from the good entry was not believed")
	}
}

// TestProxySaveTakesEffectWithoutRestart replaces a refused stored entry by
// the proxy's own address through a Save: the condition clears and the peer
// is believed, with no restart.
func TestProxySaveTakesEffectWithoutRestart(t *testing.T) {
	b, logs := bootLogged(t, validLanguages+"server:\n  trusted_proxies: [0.0.0.0/0]\n")
	if !hasCondition(b.status, proxiesRefused, "0") {
		t.Fatal("a stored refused entry raised no trusted_proxies_refused for position 0")
	}
	saveText(t, b.svc, validLanguages+"server:\n  trusted_proxies: [127.0.0.1]\n")
	if !eventually(func() bool { return !hasCondition(b.status, proxiesRefused, "0") }) {
		t.Error("trusted_proxies_refused stayed after a Save of one address")
	}
	if !forwardedClient(t, b, logs) {
		t.Error("X-Forwarded-For from the saved proxy was not believed")
	}
}

// TestStoredRefusedEntryLetsAnUnrelatedSaveThrough: a Save that leaves a stored
// refused entry as it was commits, and the condition still names it.
func TestStoredRefusedEntryLetsAnUnrelatedSaveThrough(t *testing.T) {
	b := boot(t, validLanguages+"server:\n  trusted_proxies: [0.0.0.0/0]\n", nil)
	if !hasCondition(b.status, proxiesRefused, "0") {
		t.Fatal("a stored refused entry raised no trusted_proxies_refused for position 0")
	}
	if errs := saveErrors(t, b, validLanguages+"server:\n  trusted_proxies: [0.0.0.0/0]\n  log_level: debug\n"); len(errs) != 0 {
		t.Fatalf("a Save that keeps the stored entry = %v, want it committed", errs)
	}
	if srv, _ := b.svc.Snapshot().Server(); srv.LogLevel() != slog.LevelDebug {
		t.Errorf("log_level %v after the Save, want debug", srv.LogLevel())
	}
	if !hasCondition(b.status, proxiesRefused, "0") {
		t.Error("trusted_proxies_refused cleared while the entry is still stored")
	}
}

// TestSaveAddingToAStoredRefusedEntryIsRefused: a Save that changes the list is
// checked whole, so the stored entry and the added one are both refused.
func TestSaveAddingToAStoredRefusedEntryIsRefused(t *testing.T) {
	b := boot(t, validLanguages+"server:\n  trusted_proxies: [0.0.0.0/0]\n", nil)
	errs := saveErrors(t, b, validLanguages+"server:\n  trusted_proxies: [0.0.0.0/0, '::/64']\n")
	if !refusesAt(errs, "0", "1") {
		t.Errorf("Save that changes the list = %v, want refusals at indexes 0 and 1", errs)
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
