package app

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cplieger/access/accessadmin"
	"github.com/cplieger/go/core/sealed"
	"github.com/cplieger/subflux/internal/status"
)

// TestKeyFileAway: while something is sealed subflux makes no other key in the place of one
// that is missing or takes that of another subflux. It goes on with what needs no secret and
// says which file it needs. Everything opens again once that is back, and only a person
// gives it up.
func TestKeyFileAway(t *testing.T) {
	paths, away := testPaths(t, t.TempDir()), filepath.Join(t.TempDir(), "key")
	logs := &syncBuffer{}
	var opsAt string
	start := func(before func(*stores)) *booted {
		t.Helper()
		bound := make(chan string, 1)
		b := boot(t, before, func(c *Config) {
			c.Paths, c.Orders, c.LogOutput, c.OpsAddr, c.Ops = paths, tvdbOnly, logs, "127.0.0.1:0", func(a net.Addr) { bound <- a.String() }
		})
		opsAt = <-bound
		return b
	}
	end := func(b *booted) {
		t.Helper()
		b.cancel()
		if err := b.wait(t); err != nil {
			t.Fatal(err)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	healthz := func() (int, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+opsAt+"/healthz", http.NoBody)
		must(err)
		resp, err := http.DefaultClient.Do(req)
		must(err)
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		must(err)
		return resp.StatusCode, string(body)
	}
	opens := func(b *booted) bool {
		t.Helper()
		r, _, err := b.Store.Source(t.Context(), "tv")
		must(err)
		return !r.APIKey.IsZero()
	}
	newKey := func(b *booted) (code int, said string) {
		var out bytes.Buffer
		code = accessadmin.Run(t.Context(), accessadmin.Command{Program: "subflux", Socket: b.paths.Socket, Args: []string{"new-key"}, Stdout: &out, Stderr: &out})
		return code, out.String()
	}

	b := start(func(s *stores) { addSource(t, s.library, "tv", "sonarr", "http://sonarr.invalid") })
	owner(t, b)
	key := apiKey(t, b, "view")
	if code, said := newKey(b); code != 1 || !strings.Contains(said, "key_there") {
		t.Errorf("new-key beside the file = %d %q, want it refused", code, said)
	}
	end(b)
	must(os.Rename(paths.Keys, away))

	locked := func(why status.ConditionCode, line string) *booted {
		t.Helper()
		b := start(nil)
		facts, stands := conditionFacts(b.Status, why)
		if at, _ := facts.Text(status.FactPath); !stands || at != paths.Keys || !strings.Contains(logs.String(), line) {
			t.Errorf("%s stands: %v, at %q; want it with the file's path, and a line in the log", why, stands, at)
		}
		if code, body := healthz(); code != http.StatusServiceUnavailable || !strings.Contains(body, string(why)) {
			t.Errorf("/healthz = %d %q, want 503 with %s", code, body, why)
		}
		if code, doc := askAPI(t, b, "/api/library/roots?limit=1", key); code != http.StatusOK {
			t.Errorf("the library = %d %v, want it listed", code, doc)
		}
		if opens(b) {
			t.Error("a key opens without the key file")
		}
		return b
	}
	b = locked(status.CodeKeyFileMissing, "store.key.missing")
	if _, err := os.Lstat(paths.Keys); err == nil {
		t.Error("subflux made another key by itself")
	}
	end(b)

	other, err := sealed.OpenKeyFile(t.Context(), paths.Keys)
	must(err)
	must(other.Create(context.WithoutCancel(t.Context())))
	must(other.Close())
	b = locked(status.CodeKeyFileForeign, "store.key.foreign")
	if code, said := newKey(b); code != 1 || !strings.Contains(said, "key_there") {
		t.Errorf("new-key beside another subflux's file = %d %q, want it refused", code, said)
	}
	end(b)

	must(os.Rename(away, paths.Keys))
	b = start(nil)
	if code, body := healthz(); !opens(b) || code != http.StatusOK || hasCondition(b.Status, status.CodeKeyFileForeign) {
		t.Errorf("with its own file again: a key opens: %v, /healthz = %d %q", opens(b), code, body)
	}
	end(b)

	must(os.Remove(paths.Keys))
	b = start(nil)
	if code, said := newKey(b); code != 0 {
		t.Fatalf("new-key = %d %q", code, said)
	}
	if code, said := newKey(b); code != 1 {
		t.Errorf("new-key again = %d %q, want it refused", code, said)
	}
	end(b)
	b = start(nil)
	if code, body := healthz(); opens(b) || code != http.StatusOK || hasCondition(b.Status, status.CodeKeyFileMissing) {
		t.Errorf("under the new key: the old one opens: %v, /healthz = %d %q", opens(b), code, body)
	}
}
