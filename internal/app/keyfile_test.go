package app

import (
	"bytes"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/access/accessadmin"
	"github.com/cplieger/go/core/sealed"
	"github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// TestKeyFileAway: while something is sealed subflux makes no other key in the place of one
// that is missing, and takes none of another subflux, from its first start on. It goes on
// with what needs no secret and says which file it needs, and not that keys have to be given
// again. It starts again by itself once the file is back, and only a person gives it up.
func TestKeyFileAway(t *testing.T) {
	paths, away := testPaths(t, t.TempDir()), filepath.Join(t.TempDir(), "key")
	shorten(t, &outageRetry, 10*time.Millisecond)
	logs := &syncBuffer{}
	var opsAt, key string
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	start := func() *booted {
		t.Helper()
		bound := make(chan string, 1)
		b := boot(t, nil, func(c *Config) {
			c.Paths, c.Orders, c.LogOutput, c.OpsAddr, c.Ops = paths, tvdbOnly, logs, "127.0.0.1:0", func(a net.Addr) { bound <- a.String() }
		})
		opsAt = <-bound
		return b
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
	locked := func(why status.ConditionCode, line string) *booted {
		t.Helper()
		b := start()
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
			t.Error("a stored key opens")
		}
		if got := gathered(t, b.Gather, "subflux_errors_logged_total"); got[line] == 0 {
			t.Errorf("the metrics count %v, want the line %s", got, line)
		}
		body := `{"id":"films","type":"radarr","url":"http://radarr.invalid","api_key":"a-key","enabled":true,"path_mappings":[]}`
		if code, doc := sendAPI(t, b, http.MethodPost, "/api/sources", key, body); code != http.StatusServiceUnavailable || doc["code"] != "secret_without_key" {
			t.Errorf("another source = %d %v, want 503 secret_without_key", code, doc)
		}
		if hasCondition(b.Status, status.CodeSource, "tv") {
			t.Error("somebody is asked for the source's key again")
		}
		return b
	}
	byItself := func(b *booted) {
		t.Helper()
		if err := b.wait(t); !errors.Is(err, errAgain) {
			t.Fatalf("Run = %v, want an end that Docker starts again after", err)
		}
	}

	b := start()
	addSource(t, b.Store, "tv", "sonarr", "http://sonarr.invalid")
	owner(t, b)
	key = apiKey(t, b, access.RightView, access.RightConnections)
	if code, said := newKey(b); code != 1 || !strings.Contains(said, "key_there") {
		t.Errorf("new-key beside the file = %d %q, want it refused", code, said)
	}
	b.cancel()
	must(b.wait(t))
	must(os.Rename(paths.Keys, away))
	other, err := sealed.OpenKeyFile(t.Context(), paths.Keys)
	must(err)
	must(other.Create(t.Context()))
	must(other.Close())

	b = locked(status.CodeKeyFileForeign, "store.key.foreign")
	if code, said := newKey(b); code != 1 || !strings.Contains(said, "key_there") {
		t.Errorf("new-key beside another subflux's file = %d %q, want it refused", code, said)
	}
	b.cancel()
	must(b.wait(t))

	must(os.WriteFile(paths.Keys, []byte("rubbish"), 0o600))
	b = locked(status.CodeKeyFileUnusable, "store.key.unusable")
	facts, _ := conditionFacts(b.Status, status.CodeKeyFileUnusable)
	if why, _ := facts.Text(status.FactReason); why != "damaged" {
		t.Errorf("the file cannot be used because %q, want damaged", why)
	}
	if now, err := os.ReadFile(paths.Keys); string(now) != "rubbish" {
		t.Errorf("the damaged file holds %q, %v; want it left alone", now, err)
	}
	must(os.Remove(paths.Keys))
	byItself(b)

	b = locked(status.CodeKeyFileMissing, "store.key.missing")
	if _, err := os.Lstat(paths.Keys); err == nil {
		t.Error("subflux made another key by itself")
	}
	must(os.Rename(away, paths.Keys))
	byItself(b)
	b = start()
	if code, body := healthz(); !opens(b) || code != http.StatusOK {
		t.Errorf("with its own file again: the key opens: %v, /healthz = %d %q", opens(b), code, body)
	}
	b.cancel()
	must(b.wait(t))

	must(os.Remove(paths.Keys))
	b = start()
	if code, said := newKey(b); code != 0 {
		t.Fatalf("new-key = %d %q", code, said)
	}
	byItself(b)
	b = start()
	if code, body := healthz(); opens(b) || code != http.StatusOK || hasCondition(b.Status, status.CodeKeyFileForeign) {
		t.Errorf("under the new key: the old one opens: %v, /healthz = %d %q", opens(b), code, body)
	}
	if !eventually(func() bool { return hasCondition(b.Status, status.CodeSource, "tv") }) {
		t.Error("nobody is asked for the source's key")
	}
}

// TestOlderKeyFile: a key file from before the one in use is told apart, and nothing is
// sealed with it.
func TestOlderKeyFile(t *testing.T) {
	paths, older := testPaths(t, t.TempDir()), filepath.Join(t.TempDir(), "key")
	s := openAll(t, paths)
	addSource(t, s.library, "tv", "sonarr", "http://sonarr.invalid")
	if err := errors.Join(s.close(), os.Rename(paths.Keys, older)); err != nil {
		t.Fatal(err)
	}
	s = openAll(t, paths)
	if _, err := s.newKey(t.Context(), paths.Keys); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(s.close(), openAll(t, paths).close(), os.Rename(older, paths.Keys)); err != nil {
		t.Fatal(err)
	}
	s = openAll(t, paths)
	defer func() { _ = s.close() }()
	if s.locked != status.CodeKeyFileOlder || s.keys.Sealer().KeyIDs().Current != "" {
		t.Errorf("with the key from before: locked by %q, holding the key %q; want it told apart", s.locked, s.keys.Sealer().KeyIDs().Current)
	}
	if later, _ := s.facts.Instant(status.FactLaterKeyAt); time.Since(later) > time.Hour {
		t.Errorf("the later key is from %v, want today", later)
	}
}

// TestKeyOfAnEmptyLibrary: a key file that is lost while nothing is sealed is made anew, and
// what is sealed then opens after the next start.
func TestKeyOfAnEmptyLibrary(t *testing.T) {
	paths := testPaths(t, t.TempDir())
	if err := errors.Join(openAll(t, paths).close(), openAll(t, paths).close(), os.Remove(paths.Keys)); err != nil {
		t.Fatal(err)
	}
	s := openAll(t, paths)
	if s.locked != "" {
		t.Errorf("with nothing sealed and no key file: locked by %q, want a new one", s.locked)
	}
	addSource(t, s.library, "tv", "sonarr", "http://sonarr.invalid")
	if err := s.close(); err != nil {
		t.Fatal(err)
	}
	s = openAll(t, paths)
	defer func() { _ = s.close() }()
	if s.locked != "" {
		t.Errorf("under the new key: locked by %q", s.locked)
	}
}

// TestFoldersOfASourceWithoutItsKey: while the key of a source does not open, nobody knows
// all media folders, so no write that waits for one is given up.
func TestFoldersOfASourceWithoutItsKey(t *testing.T) {
	rows := []statedb.SourceRow{{ID: "tv", Enabled: true}, {ID: "films", Enabled: false}}
	if !keyless(rows) {
		t.Error("a source that is on and has no key counts as one that has")
	}
	if rows[0].Key = settings.Usable; keyless(rows) {
		t.Error("a source that is off and has no key holds the others up")
	}
	set, err := mediasource.NewSet(nil, nil, mediasource.Deps{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(set.Close)
	l := &liveSources{}
	l.set.Store(set)
	for _, away := range []bool{true, false} {
		l.keyless.Store(away)
		if _, complete := l.MediaRoots(t.Context()); complete == away {
			t.Errorf("a key away: %v; the folders are complete: %v", away, complete)
		}
	}
}
