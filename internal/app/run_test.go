package app

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/cplieger/access/accessadmin"
	"github.com/cplieger/go/core/lifecycle"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/sqlitestore"
	sections "github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/go/storewire/backupapi"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/adminsock"
	"github.com/cplieger/subflux/internal/backup"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/providers"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/statedb/statedbtest"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/tmdbcatalogue"
)

// syncBuffer is a log destination safe for the app's goroutines.
type syncBuffer struct {
	b  bytes.Buffer
	mu sync.Mutex
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// shorten sets a test seam for the test's duration.
func shorten[T any](t *testing.T, v *T, to T) {
	t.Helper()
	prev := *v
	*v = to
	t.Cleanup(func() { *v = prev })
}

type booted struct {
	*Running
	// stores are the process's own, for saves.
	stores *stores
	done   chan error
	cancel context.CancelFunc
	paths  Paths
	// jar keeps a browser's cookies between calls, nil for none, and hint is the
	// account it knows to be signed in.
	jar  http.CookieJar
	hint string
	// addr is the HTTPS port's address, plainAddr the HTTP port's.
	addr, plainAddr string
}

// boot runs Run on a temp directory, over what before saves in new stores when
// it is not nil, and waits for a healthy verdict; mutate edits the Config first.
func boot(t *testing.T, before func(*stores), mutate func(*Config)) *booted {
	t.Helper()
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })
	b := &booted{paths: testPaths(t, t.TempDir()), done: make(chan error, 1)}
	running := make(chan *Running, 1)
	cfg := Config{Paths: b.paths, LogOutput: io.Discard, Running: func(r *Running) { running <- r }, HTTPS: loopbackListener(t), Plain: loopbackListener(t)}
	if mutate != nil {
		mutate(&cfg)
	}
	b.paths = cfg.Paths
	if before != nil {
		s := openAll(t, b.paths)
		before(s)
		if err := s.close(); err != nil {
			t.Fatal(err)
		}
	}
	b.addr, b.plainAddr = cfg.HTTPS.Addr().String(), cfg.Plain.Addr().String()
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	b.cancel = cancel
	go func() { b.done <- Run(ctx, cfg) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-b.done:
		case <-time.After(waitBudget):
			t.Error("Run did not return at cleanup")
		}
	})
	select {
	case b.Running = <-running:
	case err := <-b.done:
		b.done <- err
		t.Fatalf("Run = %v before it served", err)
	}
	accts, err := b.Store.Accounts()
	if err != nil {
		t.Fatal(err)
	}
	b.stores = &stores{library: b.Store, accounts: accts, settings: b.Settings, signIn: b.SignIn}
	if !eventually(b.healthy) {
		t.Fatal("the health verdict never turned healthy")
	}
	return b
}

// openAll opens the stores at paths with every site subflux knows.
func openAll(t *testing.T, paths Paths) *stores {
	t.Helper()
	s, err := openStores(t.Context(), &paths, providers.New().Entries, false)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// put edits a section in its own save.
func put[T any](t *testing.T, db *sqlitestore.DB, s *sections.Section[T], edit func(*T)) {
	t.Helper()
	if err := db.Save(t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, err := s.Change(ctx, tx, "a test", func(v *T) error { edit(v); return nil })
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// tagOf is s's tag, which a save has to name.
func tagOf[T any](t *testing.T, tx *sqlitestore.Tx, s *sections.Section[T]) string {
	t.Helper()
	now, err := s.Stored(t.Context(), tx)
	if err != nil {
		t.Fatal(err)
	}
	return now.Tag
}

// reach saves how subflux is reached.
func (s *stores) reach(t *testing.T, r accounts.Reach) {
	t.Helper()
	put(t, s.accounts, s.signIn.Reach, func(v *accounts.Reach) { *v = r })
}

// named answers for names.
func named(t *testing.T, names ...string) func(*stores) {
	return func(s *stores) { s.reach(t, accounts.Reach{Names: names, TrustedProxies: []string{}}) }
}

// loopbackListener is a TCP listener on a free loopback port, closed when t
// ends unless Run took it.
func loopbackListener(t *testing.T) net.Listener {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln
}

// testPaths lays the files out in dir and the admin socket in a short
// directory of its own, since a Unix socket path is bounded at 108 bytes.
func testPaths(t *testing.T, dir string) Paths {
	t.Helper()
	sock, err := os.MkdirTemp("", "sfx")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sock) })
	return Paths{
		Store: filepath.Join(dir, "sqlite-live"), Backups: filepath.Join(dir, "backups"), Place: filepath.Join(dir, "shares"), Keys: filepath.Join(dir, "keys", "key"),
		Socket:  filepath.Join(sock, "admin.sock"),
		Posters: filepath.Join(dir, "posters"), TLSDir: filepath.Join(dir, "tls"), TrustBundle: filepath.Join(dir, "tls-public", "bundle.pem"),
	}
}

// waitBudget bounds every wait in these tests; a supervisor that misses a
// cause fails at it with a diagnostic instead of hanging.
const waitBudget = 20 * time.Second

func eventually(cond func() bool) bool {
	deadline := time.Now().Add(waitBudget)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return cond()
}

func (b *booted) wait(t *testing.T) error {
	t.Helper()
	select {
	case err := <-b.done:
		b.done <- err
		return err
	case <-time.After(waitBudget):
		t.Fatal("Run did not return")
		return nil
	}
}

// healthy reports the process's own verdict, the one GET /healthz reads
// first.
func (b *booted) healthy() bool { return b.Health.Healthy() }

// saidOnce holds that one line of logs says that a port could not be bound.
func saidOnce(t *testing.T, logs, setting string) {
	t.Helper()
	if strings.Count(logs, `"msg":"app.start.failed","stage":"ports"`) != 1 || strings.Count(logs, "app.start.failed") != 1 || !strings.Contains(logs, "("+setting+")") {
		t.Errorf("logs = %q, want one line that the start failed at the port of %s", logs, setting)
	}
}

// TestBindErrorWhileDatabasesAreAway: the ports that would say why the databases do not open
// cannot be bound either, and the log says both.
func TestBindErrorWhileDatabasesAreAway(t *testing.T) {
	shorten(t, &httpsAddr, loopbackListener(t).Addr().String())
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })
	paths := testPaths(t, t.TempDir())
	if err := os.MkdirAll(filepath.Join(paths.Store, "accounts.db"), 0o700); err != nil { // a folder is no database
		t.Fatal(err)
	}
	var logs syncBuffer
	if err := Run(t.Context(), Config{Paths: paths, LogOutput: &logs}); !errors.Is(err, syscall.EADDRINUSE) {
		t.Errorf("Run = %v, want an error holding EADDRINUSE", err)
	}
	if saidOnce(t, logs.String(), ListenSetting); !strings.Contains(logs.String(), "store.file.open_failed") {
		t.Errorf("logs = %q, want why the databases do not open", logs.String())
	}
}

func TestRunReturnsBindError(t *testing.T) {
	held, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	shorten(t, &httpsAddr, held.Addr().String())
	_, port, _ := net.SplitHostPort(held.Addr().String())
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })
	var logs syncBuffer
	paths := testPaths(t, t.TempDir())
	err = Run(t.Context(), Config{Paths: paths, LogOutput: &logs})
	if !errors.Is(err, syscall.EADDRINUSE) {
		t.Errorf("Run = %v, want an error holding EADDRINUSE", err)
	}
	if err != nil && strings.Contains(err.Error(), port) {
		t.Errorf("Run = %q, want no address or port", err)
	}
	saidOnce(t, logs.String(), ListenSetting)
	if strings.Contains(logs.String(), port) {
		t.Errorf("logs = %q, want no address or port", logs.String())
	}
	storeReleased(t, paths)
}

// logsName reports whether a JSON log record in logs holds dir in any key or
// string, its message included, read token by token so a repeated key and an
// escaped character in dir cannot hide it.
func logsName(t *testing.T, logs []byte, dir string) bool {
	t.Helper()
	for line := range bytes.Lines(logs) {
		dec := json.NewDecoder(bytes.NewReader(line))
		for {
			tok, err := dec.Token()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatalf("log line %q: %v", line, err)
			}
			if s, ok := tok.(string); ok && strings.Contains(s, dir) {
				return true
			}
		}
	}
	return false
}

// TestDatabaseDoesNotOpen: while the accounts do not open, or neither database does, the
// ports say why, to a person and to a program, under the names from before and with no
// path, nobody can set subflux up anew, and subflux goes on by itself once the files are
// whole.
func TestDatabaseDoesNotOpen(t *testing.T) {
	const name = "subs.example.org"
	for lost, c := range map[string]struct {
		which string
		files []string
	}{
		"accounts": {which: "could not open the accounts", files: []string{"accounts.db"}},
		"both":     {which: "could not open the state store", files: []string{"subflux.db", "accounts.db"}},
	} {
		which := c.which
		t.Run(lost, func(t *testing.T) {
			shorten(t, &httpsAddr, freeAddr(t))
			shorten(t, &plainAddr, freeAddr(t))
			shorten(t, &outageRetry, 10*time.Millisecond)
			before := boot(t, named(t, name), nil)
			before.cancel()
			if err := before.wait(t); err != nil {
				t.Fatal(err)
			}
			paths := before.paths
			whole := map[string][]byte{}
			for _, file := range c.files {
				at := filepath.Join(paths.Store, file)
				data, err := os.ReadFile(at)
				if err != nil {
					t.Fatal(err)
				}
				whole[at] = data
				if err := os.WriteFile(at, bytes.Repeat([]byte("no database "), 1000), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			var logs syncBuffer
			ops, serves, done := make(chan string, 2), make(chan *Running, 1), make(chan error, 1)
			ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
			go func() {
				done <- Run(ctx, Config{Paths: paths, LogOutput: &logs, OpsAddr: "127.0.0.1:0", Ops: func(a net.Addr) { ops <- a.String() }, Running: func(r *Running) { serves <- r }})
			}()
			t.Cleanup(func() {
				cancel()
				if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
					t.Errorf("Run = %v at its end", err)
				}
				if logsName(t, []byte(logs.String()), paths.Store) {
					t.Errorf("a log line names the folder:\n%s", logs.String())
				}
			})
			opsAddr := func() string {
				t.Helper()
				select {
				case a := <-ops:
					return a
				case err := <-done:
					done <- err
					t.Fatalf("Run = %v before its ports were open", err)
				case <-time.After(waitBudget):
					t.Fatal("no port was opened")
				}
				return ""
			}
			root, err := os.ReadFile(paths.TrustBundle)
			if err != nil {
				t.Fatal(err)
			}
			trusted := x509.NewCertPool()
			trusted.AppendCertsFromPEM(root)
			send := func(method, url, addr string) (int, string) {
				t.Helper()
				client := &http.Client{Transport: &http.Transport{
					TLSClientConfig: &tls.Config{RootCAs: trusted},
					DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
						return (&net.Dialer{}).DialContext(ctx, network, addr)
					},
					DisableKeepAlives: true,
				}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
				req, err := http.NewRequestWithContext(t.Context(), method, url, http.NoBody)
				if err != nil {
					t.Fatal(err)
				}
				resp, err := client.Do(req)
				if err != nil {
					t.Fatalf("%s %s: %v", method, url, err)
				}
				defer resp.Body.Close()
				body, _ := io.ReadAll(resp.Body)
				return resp.StatusCode, string(body)
			}
			opsAt := opsAddr()
			why := which + ": the database is damaged"
			for _, c := range []struct{ method, url, addr, want string }{
				{http.MethodGet, "https://" + name + "/", httpsAddr, why},
				{http.MethodGet, "https://" + name + "/", httpsAddr, "docker compose run --rm subflux store help"},
				{http.MethodGet, "http://" + name + "/library", plainAddr, why},
				{http.MethodGet, "http://" + plainAddr + "/", plainAddr, why},
				{http.MethodGet, "https://" + name + "/api/status", httpsAddr, `"accounts_unavailable"`},
				{http.MethodGet, "https://" + name + "/api/status", httpsAddr, "docker compose run --rm subflux store help"},
				{http.MethodPost, "https://" + name + "/api/auth/setup", httpsAddr, `"accounts_unavailable"`},
				{http.MethodGet, "http://" + name + "/healthz", opsAt, ""},
			} {
				if status, body := send(c.method, c.url, c.addr); status != http.StatusServiceUnavailable || !strings.Contains(body, c.want) || strings.Contains(body, paths.Store) {
					t.Errorf("%s %s = %d %s, want 503 with %q and no path", c.method, c.url, status, body, c.want)
				}
			}
			if status, body := send(http.MethodGet, "http://other.example.org/", plainAddr); status != http.StatusForbidden {
				t.Errorf("under a name nobody saved: %d %s, want 403", status, body)
			}
			const condition = `subflux_condition{code="store_unreadable",id="accounts"} 1`
			library := `subflux_condition{code="store_unreadable",id="subflux"} 1`
			if _, body := send(http.MethodGet, "http://"+name+"/metrics", opsAt); !strings.Contains(body, condition) {
				t.Errorf("/metrics lacks %s:\n%s", condition, body)
			} else if got := strings.Contains(body, library); got != (len(c.files) == 2) {
				t.Errorf("/metrics names the library: %v, with %q broken", got, c.files)
			}
			if !strings.Contains(logs.String(), `accounts damaged"]`) {
				t.Errorf("the log lacks the reason:\n%s", logs.String())
			}
			if !eventually(func() bool { _, err := os.Stat(filepath.Join(paths.Store, "keep-all.json")); return err == nil }) {
				t.Error("old backups may go though nobody can sign in")
			}

			for at := range whole {
				if err := os.Remove(at); err != nil {
					t.Fatal(err)
				}
			}
			if !eventually(func() bool {
				_, body := send(http.MethodGet, "https://"+name+"/", httpsAddr)
				return !strings.Contains(body, why) && strings.Contains(body, which+": the database&#39;s file is missing")
			}) {
				_, body := send(http.MethodGet, "https://"+name+"/", httpsAddr)
				t.Errorf("with the file missing the page says %s", body)
			}
			if n := strings.Count(logs.String(), `"msg":"store.file.open_failed`); n != 2 {
				t.Errorf("%d ERROR lines, want one for each reason:\n%s", n, logs.String())
			}

			away := paths.Store + ".away"
			if err := os.Rename(paths.Store, away); err != nil {
				t.Fatal(err)
			}
			time.Sleep(20 * outageRetry)
			if status, body := send(http.MethodGet, "https://"+name+"/api/auth/state", httpsAddr); status != http.StatusServiceUnavailable {
				t.Errorf("with the whole folder taken away: %d %s, want no new database and no first setup", status, body)
			}
			if err := errors.Join(os.RemoveAll(paths.Store), os.Rename(away, paths.Store)); err != nil {
				t.Fatal(err)
			}
			slow, err := net.Dial("tcp", plainAddr) // a client that never sends what it promises
			if err != nil {
				t.Fatal(err)
			}
			defer slow.Close()
			if _, err := io.WriteString(slow, "POST / HTTP/1.1\r\nHost: "+name+"\r\nContent-Length: 100\r\n\r\n"); err != nil {
				t.Fatal(err)
			}
			time.Sleep(50 * time.Millisecond)

			for _, file := range c.files { // the accounts last, since they alone would do
				at := filepath.Join(paths.Store, file)
				if err := os.WriteFile(at, whole[at], 0o600); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case r := <-serves:
				if !eventually(r.Health.Healthy) {
					t.Error("it is not healthy after the repair")
				}
			case <-time.After(waitBudget):
				t.Fatal("it did not go on once the file was whole")
			}
			opsAt = opsAddr()
			if status, body := send(http.MethodGet, "https://"+name+"/api/auth/state", httpsAddr); status != http.StatusOK {
				t.Errorf("after the repair: %d %s", status, body)
			}
			if _, body := send(http.MethodGet, "http://"+name+"/metrics", opsAt); strings.Contains(body, condition) {
				t.Error("/metrics still has the condition after the repair")
			}
		})
	}
}

// TestHasDatabases: only what is surely not there counts as absent, or a new database
// would take its place.
func TestHasDatabases(t *testing.T) {
	for name, c := range map[string]struct {
		files []string
		want  bool
	}{
		"no folder":               {nil, false},
		"a lock alone":            {[]string{"live/lock"}, false},
		"a database":              {[]string{"live/subflux.db"}, true},
		"its newest saves alone":  {[]string{"live/accounts.db-wal"}, true},
		"a folder it cannot read": {[]string{"live"}, true}, // a file in its place, which root cannot read as a folder either
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for _, f := range c.files {
				at := filepath.Join(dir, f)
				if err := errors.Join(os.MkdirAll(filepath.Dir(at), 0o700), os.WriteFile(at, nil, 0o600)); err != nil {
					t.Fatal(err)
				}
			}
			if got := hasDatabases(&Paths{Store: filepath.Join(dir, "live")}); got != c.want {
				t.Errorf("hasDatabases = %v, want %v", got, c.want)
			}
		})
	}
}

// freeAddr is a loopback address nobody listens on.
func freeAddr(t *testing.T) string {
	t.Helper()
	ln := loopbackListener(t)
	defer ln.Close()
	return ln.Addr().String()
}

func TestRunRefusesOpsAddrOnTheProductPort(t *testing.T) {
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })
	t.Run("default_product_port", func(t *testing.T) {
		paths := testPaths(t, t.TempDir())
		err := Run(t.Context(), Config{Paths: paths, LogOutput: io.Discard, OpsAddr: " :29310"})
		if err == nil || !strings.Contains(err.Error(), "OPS_LISTEN_ADDR") || !strings.Contains(err.Error(), "one socket at port 29310") {
			t.Errorf("Run = %v, want the address check naming OPS_LISTEN_ADDR and port 29310", err)
		}
		if _, statErr := os.Stat(paths.Store); !os.IsNotExist(statErr) {
			t.Errorf("the store exists after the refusal (%v); it is refused before any boot work", statErr)
		}
	})
	t.Run("given_listener", func(t *testing.T) {
		ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		_, port, _ := net.SplitHostPort(ln.Addr().String())
		err = Run(t.Context(), Config{Paths: testPaths(t, t.TempDir()), HTTPS: ln, LogOutput: io.Discard, OpsAddr: ":" + port})
		if err == nil || !strings.Contains(err.Error(), "OPS_LISTEN_ADDR") || !strings.Contains(err.Error(), "one socket at port "+port) {
			t.Errorf("Run = %v, want the address check naming OPS_LISTEN_ADDR and port %s", err, port)
		}
	})
	t.Run("default_http_port", func(t *testing.T) {
		err := Run(t.Context(), Config{Paths: testPaths(t, t.TempDir()), LogOutput: io.Discard, OpsAddr: ":29312"})
		if err == nil || !strings.Contains(err.Error(), "OPS_LISTEN_ADDR and PLAIN_LISTEN_ADDR") || !strings.Contains(err.Error(), "one socket at port 29312") {
			t.Errorf("Run = %v, want the address check naming both settings and port 29312", err)
		}
	})
	t.Run("given_http_listener", func(t *testing.T) {
		plain := loopbackListener(t)
		_, port, _ := net.SplitHostPort(plain.Addr().String())
		err := Run(t.Context(), Config{Paths: testPaths(t, t.TempDir()), HTTPS: loopbackListener(t), Plain: plain, LogOutput: io.Discard, OpsAddr: ":" + port})
		if err == nil || !strings.Contains(err.Error(), "OPS_LISTEN_ADDR and PLAIN_LISTEN_ADDR") || !strings.Contains(err.Error(), "one socket at port "+port) {
			t.Errorf("Run = %v, want the address check naming both settings and port %s", err, port)
		}
	})
	t.Run("both product ports", func(t *testing.T) {
		err := Run(t.Context(), Config{Paths: testPaths(t, t.TempDir()), LogOutput: io.Discard, HTTPSAddr: ":9443", PlainAddr: "127.0.0.1:9443"})
		if err == nil || !strings.Contains(err.Error(), "PLAIN_LISTEN_ADDR and LISTEN_ADDR") || !strings.Contains(err.Error(), "one socket at port 9443") {
			t.Errorf("Run = %v, want both settings and port 9443", err)
		}
	})
	t.Run("host_name", func(t *testing.T) {
		err := Run(t.Context(), Config{Paths: testPaths(t, t.TempDir()), LogOutput: io.Discard, OpsAddr: "MARKER.invalid:29310"})
		if err == nil || !strings.Contains(err.Error(), "set its host as an IP literal") || strings.Contains(err.Error(), "MARKER") {
			t.Errorf("Run = %v, want the IP literal hint and no ops value", err)
		}
	})
}

func TestRunReturnsOpsBindError(t *testing.T) {
	held, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })
	_, port, _ := net.SplitHostPort(held.Addr().String())
	var logs syncBuffer
	paths := testPaths(t, t.TempDir())
	plain := loopbackListener(t)
	err = Run(t.Context(), Config{Paths: paths, HTTPS: ln, Plain: plain, LogOutput: &logs, OpsAddr: held.Addr().String()})
	if err == nil || !strings.Contains(err.Error(), "OPS_LISTEN_ADDR") || !strings.Contains(err.Error(), "address already in use") || strings.Contains(err.Error(), port) {
		t.Errorf("Run = %v, want an error naming OPS_LISTEN_ADDR and the bind's errno, not port %s", err, port)
	}
	if saidOnce(t, logs.String(), OpsAddrSetting); strings.Contains(logs.String(), port) {
		t.Errorf("logs = %q, want no address or port", logs.String())
	}
	for name, l := range map[string]net.Listener{"HTTPS": ln, "HTTP": plain} {
		if c, dialErr := (&net.Dialer{}).DialContext(t.Context(), "tcp", l.Addr().String()); dialErr == nil {
			_ = c.Close()
			t.Errorf("the %s port is still open after the ops bind failed", name)
		}
	}
	storeReleased(t, paths)
}

// TestRunReturnsHTTPPortBindError pins a held HTTP port: Run returns the
// bind's errno with no address, and the HTTPS port bound before it is closed.
func TestRunReturnsHTTPPortBindError(t *testing.T) {
	held := loopbackListener(t)
	shorten(t, &plainAddr, held.Addr().String())
	_, port, _ := net.SplitHostPort(held.Addr().String())
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })
	var logs syncBuffer
	paths := testPaths(t, t.TempDir())
	ln := loopbackListener(t)
	err := Run(t.Context(), Config{Paths: paths, HTTPS: ln, LogOutput: &logs, OpsAddr: "127.0.0.1:0"})
	if !errors.Is(err, syscall.EADDRINUSE) || !strings.Contains(err.Error(), "could not bind the HTTP port") || strings.Contains(err.Error(), port) {
		t.Errorf("Run = %v, want the HTTP port's bind error holding EADDRINUSE and no port", err)
	}
	if saidOnce(t, logs.String(), PlainListenSetting); strings.Contains(logs.String(), port) {
		t.Errorf("logs = %q, want no address or port", logs.String())
	}
	if c, dialErr := (&net.Dialer{}).DialContext(t.Context(), "tcp", ln.Addr().String()); dialErr == nil {
		_ = c.Close()
		t.Error("the HTTPS port is still open after the HTTP port's bind failed")
	}
	storeReleased(t, paths)
}

// storeReleased fails t unless the key file and both databases open, so Run closed
// them: a lock Run kept fails one of them.
func storeReleased(t *testing.T, paths Paths) {
	t.Helper()
	if err := openAll(t, paths).close(); err != nil {
		t.Error(err)
	}
}

func TestBootFailureClosesStore(t *testing.T) {
	shorten(t, &statusPersister, func(s *statedb.Store) status.Persister {
		return &faultyPersister{Persister: s, unfinished: errors.New("read failed")}
	})
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })
	paths := testPaths(t, t.TempDir())
	err := Run(t.Context(), Config{Paths: paths, HTTPS: loopbackListener(t), Plain: loopbackListener(t), LogOutput: io.Discard})
	if err == nil || !strings.Contains(err.Error(), "unfinished jobs") {
		t.Errorf("Run = %v, want the job records named", err)
	}
	storeReleased(t, paths)
}

// faultyPersister fails UnfinishedJobs with unfinished, and the next
// putFails PutJob calls.
type faultyPersister struct {
	status.Persister
	unfinished error
	putFails   atomic.Int32
}

func (f *faultyPersister) UnfinishedJobs(ctx context.Context) ([]status.Job, error) {
	if f.unfinished != nil {
		return nil, f.unfinished
	}
	return f.Persister.UnfinishedJobs(ctx)
}

func (f *faultyPersister) PutJob(ctx context.Context, j status.Job) error {
	if f.putFails.Add(-1) >= 0 {
		return errors.New("put failed")
	}
	return f.Persister.PutJob(ctx, j)
}

// failingListener accepts one connection, then fails once fail closes.
type failingListener struct {
	net.Listener
	fail     chan struct{}
	accepted atomic.Bool
}

func (l *failingListener) Accept() (net.Conn, error) {
	if l.accepted.CompareAndSwap(false, true) {
		return l.Listener.Accept()
	}
	<-l.fail
	return nil, errtext.New("the listener was torn down")
}

// holdRequest boots with a route that blocks until release closes, sends
// one request to it and returns once the handler is running.
func holdRequest(t *testing.T, mutate func(*Config)) (b *booted, release chan struct{}) {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	b = boot(t, nil, func(c *Config) {
		c.Routes = func(mux *http.ServeMux) {
			mux.HandleFunc("GET /slow", func(http.ResponseWriter, *http.Request) {
				close(entered)
				<-release
			})
		}
		if mutate != nil {
			mutate(c)
		}
	})
	c := bundleClient(t, b)
	go func() {
		req, _ := http.NewRequestWithContext(context.WithoutCancel(t.Context()), http.MethodGet, "https://"+b.addr+"/slow", http.NoBody)
		if resp, err := c.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()
	<-entered
	return b, release
}

// readyzOn makes mutate also run the ops listener on a loopback port and
// returns a GET /readyz on it, answering the status code, or 0 when the ops
// listener has stopped.
func readyzOn(t *testing.T, mutate func(*Config)) (func() int, func(*Config)) {
	t.Helper()
	addr := make(chan string, 1)
	get := func() int {
		a := <-addr
		addr <- a
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+a+"/readyz", http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			return 0
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	return get, func(c *Config) {
		c.OpsAddr, c.Ops = "127.0.0.1:0", func(a net.Addr) { addr <- a.String() }
		if mutate != nil {
			mutate(c)
		}
	}
}

// TestReadyzFollowsServing pins that GET /readyz answers 200 once the store
// is open and the product listener serves, and 503 as soon as a drain
// starts, while the ops listener still answers.
func TestReadyzFollowsServing(t *testing.T) {
	t.Run("termination", func(t *testing.T) {
		readyz, use := readyzOn(t, nil)
		b, release := holdRequest(t, use)
		defer close(release)
		if code := readyz(); code != http.StatusOK {
			t.Fatalf("GET /readyz while serving = %d, want 200", code)
		}
		b.cancel()
		if !eventually(func() bool { return readyz() == http.StatusServiceUnavailable }) {
			t.Error("GET /readyz stayed 200 while the drain waited on a request")
		}
	})
	t.Run("listener_failure", func(t *testing.T) {
		ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		fl := &failingListener{Listener: ln, fail: make(chan struct{})}
		readyz, use := readyzOn(t, func(c *Config) { c.HTTPS = fl })
		_, release := holdRequest(t, use)
		defer close(release)
		if code := readyz(); code != http.StatusOK {
			t.Fatalf("GET /readyz while serving = %d, want 200", code)
		}
		close(fl.fail)
		if !eventually(func() bool { return readyz() == http.StatusServiceUnavailable }) {
			t.Error("GET /readyz stayed 200 after the product listener failed")
		}
	})
}

// TestBootLogsNoOpsAddress pins that the listening line says whether the
// ops listener runs and never its address, OPS_LISTEN_ADDR's value.
func TestBootLogsNoOpsAddress(t *testing.T) {
	free, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	opsAddr := free.Addr().String()
	if err := free.Close(); err != nil {
		t.Fatal(err)
	}
	var logs syncBuffer
	boot(t, nil, func(c *Config) { c.LogOutput, c.OpsAddr = &logs, opsAddr })
	if out := logs.String(); !strings.Contains(out, `"ops_listener":true`) || strings.Contains(out, opsAddr) {
		t.Errorf("logs %q, want the ops listener named running without %s", out, opsAddr)
	}
}

func TestListenerFailureAfterReadiness(t *testing.T) {
	failing := func(t *testing.T) (*failingListener, func(*Config)) {
		ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		fl := &failingListener{Listener: ln, fail: make(chan struct{})}
		return fl, func(c *Config) { c.HTTPS = fl }
	}
	t.Run("active_request_finishes", func(t *testing.T) {
		shorten(t, &drainBudget, 2*time.Second)
		shorten(t, &httpGrace, time.Second)
		fl, use := failing(t)
		b, release := holdRequest(t, use)
		close(fl.fail)
		if !eventually(func() bool { return !b.healthy() }) {
			t.Fatal("the verdict stayed healthy after the listener failed")
		}
		select {
		case err := <-b.done:
			t.Fatalf("Run returned %v with a request in flight", err)
		case <-time.After(100 * time.Millisecond):
		}
		close(release)
		err := b.wait(t)
		if err == nil || !strings.Contains(err.Error(), "listener was torn down") || strings.Contains(err.Error(), "shutdown") {
			t.Errorf("Run = %v, want the accept error alone", err)
		}
	})
	t.Run("active_request_overruns_grace", func(t *testing.T) {
		shorten(t, &drainBudget, time.Second)
		shorten(t, &httpGrace, 200*time.Millisecond)
		fl, use := failing(t)
		b, release := holdRequest(t, use)
		t.Cleanup(func() { close(release) })
		close(fl.fail)
		err := b.wait(t)
		if err == nil || !strings.HasPrefix(err.Error(), "the http server component failed: the listener was torn down") || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Run = %v, want the accept error first, joined with the shutdown's overrun", err)
		}
	})
}

func TestTerminationDrains(t *testing.T) {
	t.Run("unhealthy_before_http_shutdown", func(t *testing.T) {
		b, release := holdRequest(t, nil)
		b.cancel()
		if !eventually(func() bool { return !b.healthy() }) {
			t.Fatal("the verdict stayed healthy while the drain waited on a request")
		}
		close(release)
		if err := b.wait(t); err != nil {
			t.Errorf("Run = %v, want nil", err)
		}
	})
	t.Run("handler_ignoring_cancellation", func(t *testing.T) {
		shorten(t, &httpGrace, 200*time.Millisecond)
		shorten(t, &drainBudget, time.Second)
		b, release := holdRequest(t, nil)
		t.Cleanup(func() { close(release) })
		b.cancel()
		err := b.wait(t)
		if !errors.Is(err, httpserver.ErrShutdownGraceExpired) || strings.Contains(err.Error(), "overran") {
			t.Errorf("Run = %v with a handler past the grace, want the shutdown's overrun alone", err)
		}
		if _, err := b.Store.Sources(t.Context()); err != nil {
			t.Errorf("the store under the request that goes on: %v, want it open", err)
		}
		if err := b.stores.close(); err != nil {
			t.Error(err)
		}
	})
	t.Run("slow_body_cut_at_read_timeout", func(t *testing.T) {
		shorten(t, &readTimeout, 200*time.Millisecond)
		readErr := make(chan error, 1)
		b := boot(t, nil, func(c *Config) {
			c.Routes = func(mux *http.ServeMux) {
				mux.HandleFunc("POST /upload", func(_ http.ResponseWriter, r *http.Request) {
					_, err := io.Copy(io.Discard, r.Body)
					readErr <- err
				})
			}
		})
		conn, err := (&tls.Dialer{Config: bundleClient(t, b).Transport.(*http.Transport).TLSClientConfig}).DialContext(t.Context(), "tcp", b.addr)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if _, err := io.WriteString(conn, "POST /upload HTTP/1.1\r\nHost: localhost\r\nContent-Length: 1048576\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		stop := make(chan struct{})
		defer close(stop)
		go func() {
			chunk := bytes.Repeat([]byte("a"), 1024)
			tick := time.NewTicker(time.Second)
			defer tick.Stop()
			for {
				if _, err := conn.Write(chunk); err != nil {
					return
				}
				select {
				case <-stop:
					return
				case <-tick.C:
				}
			}
		}()
		select {
		case err := <-readErr:
			if err == nil {
				t.Error("a 1 KiB/s body was read to the end")
			}
		case <-time.After(3 * time.Second):
			t.Error("a 1 KiB/s body was still being read after the read timeout")
		}
	})
}

// hasCondition reports whether code's condition for an id among ids, or
// for "" when none is given, is active.
func hasCondition(st *status.Store, code status.ConditionCode, ids ...string) bool {
	_, ok := conditionFacts(st, code, ids...)
	return ok
}

// conditionFacts are the facts of code's active condition for its first
// id, or for "" when none is given, false when none is active.
func conditionFacts(st *status.Store, code status.ConditionCode, ids ...string) (health.Facts, bool) {
	id := ""
	if len(ids) > 0 {
		id = ids[0]
	}
	snap, _ := st.Snapshot()
	i := slices.IndexFunc(snap.Conditions, func(c health.Condition) bool { return c.Code == string(code) && c.ID == id })
	if i < 0 {
		return nil, false
	}
	return snap.Conditions[i].Facts, true
}

func TestJobEndedDuringHTTPDrainIsPersisted(t *testing.T) {
	faulty := &faultyPersister{}
	shorten(t, &statusPersister, func(s *statedb.Store) status.Persister {
		faulty.Persister = s
		return faulty
	})
	entered, release := make(chan status.JobID, 1), make(chan struct{})
	var st atomic.Pointer[status.Store]
	b := boot(t, nil, func(c *Config) {
		c.Routes = func(mux *http.ServeMux) {
			mux.HandleFunc("POST /job", func(w http.ResponseWriter, r *http.Request) {
				j, err := st.Load().Begin(r.Context(), status.Job{Kind: status.Scan, Owner: status.SystemOwner}, nil)
				if err != nil {
					http.Error(w, err.Error(), http.StatusServiceUnavailable)
					return
				}
				entered <- j.ID
				<-release
				st.Load().Update(j.ID, func(j *status.Job) { j.State, j.Outcome = status.Done, status.Succeeded })
			})
		}
	})
	st.Store(b.Status)
	faulty.putFails.Store(1)
	c := bundleClient(t, b)
	go func() {
		req, _ := http.NewRequestWithContext(context.WithoutCancel(t.Context()), http.MethodPost, "https://"+b.addr+"/job", http.NoBody)
		if resp, err := c.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()
	var id status.JobID
	select {
	case id = <-entered:
	case <-time.After(waitBudget):
		t.Fatal("the job never started")
	}
	b.cancel()
	if !eventually(func() bool { return !b.healthy() }) {
		t.Fatal("the drain never began")
	}
	close(release)
	if err := b.wait(t); err != nil {
		t.Fatalf("Run = %v, want nil", err)
	}
	after := openAll(t, b.paths)
	defer func() { _ = after.close() }()
	j, ok, err := after.library.GetJob(t.Context(), id)
	if err != nil || !ok || j.State != status.Done || j.Outcome != status.Succeeded {
		t.Errorf("the job's record after the drain = %+v, %v, %v; want Done, Succeeded", j, ok, err)
	}
}

func TestSocketSetupFailureDegrades(t *testing.T) {
	t.Run("another file in its place", func(t *testing.T) {
		logs := &syncBuffer{}
		b := boot(t, nil, func(c *Config) {
			c.LogOutput = logs
			if err := os.WriteFile(c.Paths.Socket, []byte("kept"), 0o600); err != nil {
				t.Fatal(err)
			}
		})
		if !hasCondition(b.Status, status.CodeAdminSocket) {
			t.Error("boot ran without the admin socket and raised no admin_socket")
		}
		if !strings.Contains(logs.String(), `"level":"ERROR","msg":"admin.socket.unavailable"`) {
			t.Errorf("no ERROR for the refused socket:\n%s", logs.String())
		}
		if logsName(t, []byte(logs.String()), filepath.Dir(b.paths.Socket)) {
			t.Errorf("a log line names the socket's directory:\n%s", logs.String())
		}
	})
	t.Run("a socket set up answers", func(t *testing.T) {
		b := boot(t, nil, nil)
		if hasCondition(b.Status, status.CodeAdminSocket) {
			t.Error("admin_socket raised with the socket set up")
		}
		reply, err := adminsock.Call(t.Context(), b.paths.Socket, &adminsock.Request{Command: adminsock.StoreStatus})
		if err != nil || reply.Inspection == nil {
			t.Errorf("store over the socket = %+v, %v; want an inspection", reply, err)
		}
		var token, said bytes.Buffer
		if code := accessadmin.Run(t.Context(), accessadmin.Command{Program: "subflux", Socket: b.paths.Socket, Args: []string{"setup-token"}, Stdout: &token, Stderr: &said}); code != 0 || token.Len() == 0 {
			t.Errorf("admin setup-token = %d, %q; want a token", code, said.String())
		}
	})
}

// TestStopDuringTheStart: whoever stops subflux while it starts reads of no fault.
func TestStopDuringTheStart(t *testing.T) {
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	shorten(t, &statusPersister, func(s *statedb.Store) status.Persister { stop(); return s })
	logs := &syncBuffer{}
	err := Run(ctx, Config{Paths: testPaths(t, t.TempDir()), HTTPS: loopbackListener(t), Plain: loopbackListener(t), LogOutput: logs})
	if err != nil || strings.Contains(logs.String(), `"level":"ERROR"`) {
		t.Errorf("Run = %v, want nil and no ERROR line in %s", err, logs)
	}
}

// TestPartsEndWhenTold: each of them ends at once when it is told to, with no error.
func TestPartsEndWhenTold(t *testing.T) {
	paths := testPaths(t, t.TempDir())
	all := openAll(t, paths)
	t.Cleanup(func() { _ = all.close() })
	st, err := status.New(t.Context(), all.library)
	if err != nil {
		t.Fatal(err)
	}
	accts, err := newAccounts(t.Context(), &process{stores: all}, noProxies)
	if err != nil {
		t.Fatal(err)
	}
	backups := backup.New(backup.Deps{Backups: all.backups, Status: st, Settings: func() backupapi.Settings { return backupapi.Settings{} }, Zone: all.timeZone})
	sock := adminsock.New(adminsock.Deps{Accounts: http.NotFoundHandler(), Reach: all, Store: all.library})
	ln, err := adminsock.Listen(paths.Socket, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []lifecycle.Part{
		{Name: "accounts", Run: accts.Run},
		{Name: "backups", Run: backups.Run},
		{Name: "admin socket", Run: func(ctx context.Context) error { return sock.Serve(ctx, ln) }},
		{Name: "store health", Run: func(ctx context.Context) error {
			return watchHealth(ctx, storeHealth(st, all.library.Conditions))
		}},
	} {
		if err := p.Run(canceled(t.Context())); err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("%s = %v on its context's end", p.Name, err)
		}
	}
}

// TestBootRunsBackups: also while nobody has an account, as after a restore into a new
// installation. Its own backups do not make the setup at home ask for the code.
func TestBootRunsBackups(t *testing.T) {
	b := boot(t, nil, nil)
	if !eventually(func() bool { return len(copies(t, b.paths.Backups)) == 2 }) {
		t.Errorf("the first start made %q, want a backup of each database", copies(t, b.paths.Backups))
	}
	if code, state := askAPI(t, b, "/api/auth/state", ""); code != http.StatusOK || state["setup_required"] != true || state["setup_token_required"] != false {
		t.Errorf("the setup beside them = %d %v, want no code asked for", code, state)
	}
}

// firstBackup waits until b has made the one of its first start: a second is refused
// meanwhile.
func firstBackup(t *testing.T, b *booted) {
	t.Helper()
	if !eventually(func() bool {
		snap, _ := b.Status.Snapshot()
		return slices.ContainsFunc(snap.Jobs, func(j status.Job) bool { return j.Kind == status.Backup && j.State == status.Done })
	}) {
		t.Fatal("the first start makes no backup")
	}
}

// copies are the names of the backups in dir.
func copies(t *testing.T, dir string) []string {
	t.Helper()
	names, err := filepath.Glob(filepath.Join(dir, "subflux-*.db"))
	if err != nil {
		t.Fatal(err)
	}
	return names
}

// Every stored password and key is a secret of the log, so a folder one source
// answers never shows another's key in the drain's overrun.
func TestConfiguredSecrets(t *testing.T) {
	all := openAll(t, testPaths(t, t.TempDir()))
	t.Cleanup(func() { _ = all.close() })
	statedbtest.AddSources(t, all.library, "tv") // with the key "key"
	secret := func(db *sqlitestore.DB, set func(ctx context.Context, tx *sqlitestore.Tx) error) {
		t.Helper()
		if err := db.Save(t.Context(), set); err != nil {
			t.Fatal(err)
		}
	}
	change := func(name, text string) map[string]sections.SecretChange {
		return map[string]sections.SecretChange{name: sections.Replace(masked.NewSecret(text))}
	}
	secret(all.library.DB(), func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, err := all.settings.Metadata.Set(ctx, tx, "me", sections.Input[tmdbcatalogue.Metadata]{Tag: tagOf(t, tx, all.settings.Metadata), Secrets: change("tmdb_token", "tmdb-token")})
		i := slices.IndexFunc(all.settings.Sites, func(s settings.Site) bool { return s.Entry.ID == "subdl" })
		if err == nil {
			_, err = all.settings.Sites[i].Section.Set(ctx, tx, "me", sections.Input[provider.Site]{Tag: tagOf(t, tx, all.settings.Sites[i].Section), Secrets: change("api_key", "subdl-key")})
		}
		return err
	})
	secret(all.accounts, func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, err := all.signIn.SingleSignOn.Set(ctx, tx, "me", sections.Input[accounts.SingleSignOn]{Tag: tagOf(t, tx, all.signIn.SingleSignOn), Value: accounts.SingleSignOn{AllowedGroups: []string{}}, Secrets: change("client_secret", "sso-secret")})
		return err
	})
	now, err := all.read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(slices.Values(now.secrets())); !slices.Equal(got, []string{"key", "sso-secret", "subdl-key", "tmdb-token"}) {
		t.Errorf("secrets = %q, want every stored one", got)
	}
}

// TestBesideOldFiles: beside the files of version 0.9 subflux starts as a new one and
// leaves them as they are, since going back needs them.
func TestBesideOldFiles(t *testing.T) {
	dir := t.TempDir()
	old := map[string]string{
		"config.yaml": "sonarr:\n  api_key: made-up-sentinel\n", "subflux.bolt": "a file of bbolt", "subflux.bolt.lock": "", "subflux.bolt.old": "an older one",
		"subflux.db": "SQLite format 3\x00", "subflux.db-wal": "the log of SQLite",
	}
	for name, text := range old {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rights, err := os.Stat(filepath.Join(dir, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	b := boot(t, nil, func(c *Config) { c.Paths, c.LogOutput = testPaths(t, dir), logs })
	if b.Store.Lost() || hasCondition(b.Status, status.CodeUnconfirmed) {
		t.Error("the files of version 0.9 count as what a lost subflux has left")
	}
	owner(t, b) // the first setup is open
	b.cancel()
	if err := b.wait(t); err != nil {
		t.Fatal(err)
	}
	for name, text := range old {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != text {
			t.Errorf("%s is now %q, %v", name, got, err)
		}
		if st, err := os.Stat(filepath.Join(dir, name)); err != nil || st.Mode() != rights.Mode() {
			t.Errorf("the rights of %s have changed: %v", name, err)
		}
	}
	if strings.Contains(logs.String(), "made-up-sentinel") {
		t.Error("the log shows a key of the old settings")
	}
}
