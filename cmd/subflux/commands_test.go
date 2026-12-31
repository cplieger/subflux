package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/cplieger/subflux/internal/adminsock"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/statedb/statedbtest"
	"github.com/cplieger/subflux/internal/testrig"
)

// socketFake answers the admin socket's commands and records each call.
// The socket's goroutines read it, so a test changes it only through set.
type socketFake struct {
	err    error
	calls  []string
	verify []bool
	mu     sync.Mutex
}

// set changes f under its lock.
func (f *socketFake) set(change func(f *socketFake)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

func (f *socketFake) record(format string, a ...any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf(format, a...))
	return f.err
}

func (f *socketFake) take() ([]string, []bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	calls, opts := f.calls, f.verify
	f.calls, f.verify = nil, nil
	return calls, opts
}

// ServeHTTP stands in for access's commands.
func (f *socketFake) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	_ = f.record("accounts")
	w.WriteHeader(http.StatusInternalServerError)
}

func (f *socketFake) ResetReach(context.Context) error { return f.record("reach") }

func (f *socketFake) Inspect(_ context.Context, verify bool) (statedb.Inspection, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.verify = append(f.verify, verify)
	return statedb.Inspection{FileBytes: 8192, Miscounted: 1}, f.err
}

// The fake's fingerprints: root 0x0a, serving 0x0b and candidate 0x0c,
// each then zeros.
func (*socketFake) RootFingerprint() [32]byte    { return [32]byte{0x0a} }
func (*socketFake) ServingFingerprint() [32]byte { return [32]byte{0x0b} }

func (f *socketFake) StageRoot() ([32]byte, error) { return [32]byte{0x0c}, f.record("stage") }

func (f *socketFake) ActivateRoot(c [32]byte) error {
	return f.record("activate %s", adminsock.FingerprintText(c))
}

// serveSocket serves d on a socket the CLI's paths point at.
func serveSocket(t *testing.T, d adminsock.Deps) {
	t.Helper()
	root, err := os.MkdirTemp("", "cl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	dir := filepath.Join(root, "d")
	sock := filepath.Join(dir, "s.sock")
	ln, err := adminsock.Listen(sock, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	d.Logger = slog.New(slog.DiscardHandler)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- adminsock.New(d).Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	prev := paths
	paths.Socket = sock
	t.Cleanup(func() { paths = prev })
}

func fakeSocket(t *testing.T, f *socketFake) {
	t.Helper()
	serveSocket(t, adminsock.Deps{Accounts: f, Reach: f, Store: f, Certs: f})
}

// cli runs args and answers the exit code, stdout and stderr.
func cli(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr strings.Builder
	code := run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// jsonError is the CLI's one-line stderr refusal.
func jsonError(t *testing.T, stderr string) adminsock.Error {
	t.Helper()
	var e adminsock.Error
	if err := json.Unmarshal([]byte(stderr), &e); err != nil || strings.Count(stderr, "\n") != 1 {
		t.Fatalf("stderr %q is not one JSON error line", stderr)
	}
	return e
}

func TestReachReset(t *testing.T) {
	f := &socketFake{}
	fakeSocket(t, f)
	code, out, errOut := cli(t, "reach", "reset")
	if calls, _ := f.take(); code != 0 || errOut != "" || !strings.Contains(out, "trusts no proxy") || !slices.Equal(calls, []string{"reach"}) {
		t.Errorf("exit %d, stdout %q, stderr %q, calls %q; want 0, what is left, and one reset", code, out, errOut, calls)
	}
	f.set(func(f *socketFake) { f.err = errtext.New("disk on fire") })
	code, out, errOut = cli(t, "reach", "reset")
	if e := jsonError(t, errOut); code != 1 || e.Code != "internal_error" || out != "" {
		t.Errorf("a failed reset: exit %d, stdout %q, error %+v", code, out, e)
	}
}

// TestAdminCommands: `subflux admin` is access's own, over the same socket.
func TestAdminCommands(t *testing.T) {
	f := &socketFake{}
	fakeSocket(t, f)
	if code, _, errOut := cli(t, "admin", "setup-token"); code != 1 || errOut == "" {
		t.Errorf("a refused command: exit %d, stderr %q; want 1 with words", code, errOut)
	}
	if calls, _ := f.take(); !slices.Equal(calls, []string{"accounts"}) {
		t.Errorf("calls = %q, want access's handler asked", calls)
	}
	if code, _, errOut := cli(t, "admin", "no-such-command"); code != 2 || !strings.Contains(errOut, "temporary-password") {
		t.Errorf("an unknown one: exit %d, stderr %q; want 2 with the list", code, errOut)
	}
}

func TestFingerprintCommandPrintsBothLines(t *testing.T) {
	fakeSocket(t, &socketFake{})
	zeros := strings.Repeat(":00", 31)
	code, out, errOut := cli(t, "fingerprint")
	if want := "root: 0A" + zeros + "\nserving: 0B" + zeros + "\n"; code != 0 || out != want || errOut != "" {
		t.Errorf("exit %d, stdout %q, stderr %q; want 0 and %q", code, out, errOut, want)
	}
}

// TestRootCommandsPrintFingerprints pins stage-root's three lines, the
// candidate last, and activate-root passing its argument and printing the
// live root's two.
func TestRootCommandsPrintFingerprints(t *testing.T) {
	f := &socketFake{}
	fakeSocket(t, f)
	zeros := strings.Repeat(":00", 31)
	code, out, errOut := cli(t, "stage-root")
	if want := "root: 0A" + zeros + "\nserving: 0B" + zeros + "\ncandidate: 0C" + zeros + "\n"; code != 0 || out != want || errOut != "" {
		t.Errorf("stage-root: exit %d, stdout %q, stderr %q; want 0 and %q", code, out, errOut, want)
	}
	code, out, errOut = cli(t, "activate-root", "0c"+zeros)
	if want := "root: 0A" + zeros + "\nserving: 0B" + zeros + "\n"; code != 0 || out != want || errOut != "" {
		t.Errorf("activate-root: exit %d, stdout %q, stderr %q; want 0 and %q", code, out, errOut, want)
	}
	if calls, _ := f.take(); !slices.Equal(calls, []string{"stage", "activate 0C" + zeros}) {
		t.Errorf("calls = %q, want the stage and the activation of the candidate", calls)
	}
}

func TestCommandsWithoutSocketFail(t *testing.T) {
	prev := paths
	paths.Socket = filepath.Join(t.TempDir(), "absent.sock")
	t.Cleanup(func() { paths = prev })
	code, _, errOut := cli(t, "fingerprint")
	if e := jsonError(t, errOut); code != 1 || !strings.Contains(e.Message, "is subflux running") {
		t.Errorf("exit %d, error %+v", code, e)
	}
}

func TestEachWordDispatches(t *testing.T) {
	for _, w := range adminsock.Words() {
		code, out, errOut := cli(t, w, "--no-such-flag")
		if code != 2 || out != "" || !strings.Contains(errOut, "usage: subflux "+w) {
			t.Errorf("%s --no-such-flag: exit %d, stdout %q, stderr %q; want 2 with its own usage", w, code, out, errOut)
		}
	}
	for _, args := range [][]string{{"reach"}, {"reach", "x"}, {"reach", "reset", "x"}, {"fingerprint", "x"}, {"stage-root", "x"}, {"activate-root"}, {"activate-root", "a", "b"}} {
		if code, _, _ := cli(t, args...); code != 2 {
			t.Errorf("%q: exit %d, want 2", args, code)
		}
	}
}

func TestStoreCommandPassesVerify(t *testing.T) {
	f := &socketFake{}
	fakeSocket(t, f)
	for _, c := range []struct {
		args []string
		want bool
	}{
		{[]string{"store"}, false},
		{[]string{"store", "--verify"}, true},
	} {
		code, out, errOut := cli(t, c.args...)
		if code != 0 {
			t.Fatalf("%q: exit %d, stderr %q", c.args, code, errOut)
		}
		if _, opts := f.take(); !slices.Equal(opts, []bool{c.want}) {
			t.Errorf("%q passed %v, want %v", c.args, opts, c.want)
		}
		var got statedb.Inspection
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("%q printed %q: %v", c.args, out, err)
		}
		if got.FileBytes != 8192 || got.Miscounted != 1 {
			t.Errorf("%q printed %+v, want the fake's inspection", c.args, got)
		}
		var fields map[string]any
		_ = json.Unmarshal([]byte(out), &fields)
		for k := range fields {
			if strings.Contains(strings.ToLower(k), "secret") || strings.Contains(strings.ToLower(k), "key") {
				t.Errorf("%q printed the field %s", c.args, k)
			}
		}
	}
}

// TestStoreCommandRestores: with subflux stopped a person makes a backup, sees it in the
// list and brings it back; while it runs the same words refuse.
func TestStoreCommandRestores(t *testing.T) {
	was := paths
	t.Cleanup(func() { paths = was })
	r := testrig.Start(t, testrig.Options{})
	paths = r.Paths
	if code, _, errOut := cli(t, "store", "check"); code != 1 || errOut == "" {
		t.Errorf("beside a running subflux: exit %d, stderr %q; want a refusal", code, errOut)
	}
	if err := r.Stop(); err != nil {
		t.Fatal(err)
	}
	before, err := filepath.Glob(filepath.Join(paths.Backups, "*.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"check"}, {"backup"}, {"backups"}} {
		if code, out, errOut := cli(t, append([]string{"store"}, args...)...); code != 0 {
			t.Fatalf("store %q: exit %d, %q, %q", args, code, out, errOut)
		}
	}
	made, err := filepath.Glob(filepath.Join(paths.Backups, "*.db"))
	if err != nil {
		t.Fatal(err)
	}
	made = slices.DeleteFunc(made, func(name string) bool { return slices.Contains(before, name) })
	i := slices.IndexFunc(made, func(name string) bool { return strings.Contains(filepath.Base(name), "subflux") })
	if len(made) != 2 || i < 0 {
		t.Fatalf("backups %q; want one of each database", made)
	}
	if code, out, errOut := cli(t, "store", "restore", filepath.Base(made[i])); code != 0 {
		t.Errorf("restore: exit %d, %q, %q", code, out, errOut)
	}
	if code, _, errOut := cli(t, "store", "restore", "nothing.db"); code != 1 || errOut == "" {
		t.Errorf("a backup nobody made: exit %d, stderr %q", code, errOut)
	}
}

func TestStoreCommandPrintsInspection(t *testing.T) {
	st := statedbtest.Open(t)
	serveSocket(t, adminsock.Deps{Accounts: http.NotFoundHandler(), Store: st})
	code, out, errOut := cli(t, "store")
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	var got statedb.Inspection
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("printed %q: %v", out, err)
	}
	if len(got.Tables) == 0 || got.FileBytes == 0 || got.Verified {
		t.Errorf("printed %+v, want the store's tables and size, unverified", got)
	}
}
