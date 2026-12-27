package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cplieger/access/account"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/adminsock"
	"github.com/cplieger/subflux/internal/app"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/statedb/statedbtest"
)

// socketFake answers the admin socket's commands and records each call.
// The socket's goroutines read it, so a test changes it only through set.
type socketFake struct {
	err    error
	issued accounts.IssuedPassword
	login  adminsock.PasswordLogin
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

// issue records the call and answers the set issue with its secret.
func (f *socketFake) issue(format string, a ...any) (accounts.IssuedPassword, error) {
	err := f.record(format, a...)
	f.mu.Lock()
	defer f.mu.Unlock()
	issued := f.issued
	issued.Secret = "temp-pw"
	return issued, err
}

func (f *socketFake) TemporaryPassword(_ context.Context, u string) (accounts.IssuedPassword, error) {
	return f.issue("temporary %s", u)
}

func (f *socketFake) ResetSecondFactor(_ context.Context, u string) (int64, error) {
	return 1, f.record("reset %s", u)
}

func (f *socketFake) RelinkOIDC(_ context.Context, u string) (accounts.IssuedPassword, error) {
	return f.issue("relink %s", u)
}

func (f *socketFake) CreateUser(_ context.Context, u, r string) (accounts.IssuedPassword, error) {
	return f.issue("create %s %s", u, r)
}

func (f *socketFake) CreateKey(_ context.Context, u, l string, s []string) (accounts.IssuedKey, error) {
	return accounts.IssuedKey{Secret: "sfx_key", UserID: 1, KeyID: 1}, f.record("key %s %s %v", u, l, s)
}

func (f *socketFake) SetupToken(context.Context) (string, error) {
	return "setup-tok", f.record("setup")
}

func (f *socketFake) EnablePasswordLogin(context.Context) (adminsock.PasswordLogin, error) {
	err := f.record("enable")
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.login, err
}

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
	serveSocket(t, adminsock.Deps{Accounts: f, Settings: f, Store: f, Certs: f})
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

func TestCommandsReachTheSocket(t *testing.T) {
	f := &socketFake{
		login:  adminsock.PasswordLogin{Fields: []formschema.FieldError{{Path: "languages", Message: "must be a mapping"}}},
		issued: accounts.IssuedPassword{ExpiresAt: time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)},
	}
	fakeSocket(t, f)
	for _, c := range []struct {
		args       []string
		call, out  string
		code       int
		errContain string
	}{
		{[]string{"temporary-password", "alice"}, "temporary alice", "temp-pw\n", 0, "alice signs in once with it before 2026-12-02T09:00:00Z, then sets a password or passkey; their password, authenticator app, recovery code, sessions and API keys are revoked\n"},
		{[]string{"reset-second-factor", "alice"}, "reset alice", "alice's authenticator app and recovery code are deleted and their sessions signed out; their password, passkeys and API keys are kept\n", 0, ""},
		{[]string{"relink-oidc", "alice"}, "relink alice", "temp-pw\n", 0, "alice signs in once with it before 2026-12-02T09:00:00Z, then sets a password or passkey; their single sign-on link is removed, and their password, authenticator app, recovery code, sessions and API keys are revoked\n"},
		{[]string{"create-key", "alice", "--label", "ci", "--scope", "read", "--scope", "operate"}, "key alice ci [read operate]", "sfx_key\n", 0, ""},
		{[]string{"create-user", "carol"}, "create carol user", "temp-pw\n", 0, "carol signs in once with it before 2026-12-02T09:00:00Z, then sets a password or passkey\n"},
		{[]string{"create-user", "dave", "--role", "admin"}, "create dave admin", "temp-pw\n", 0, "use it over HTTPS\n"},
		{[]string{"setup-token"}, "setup", "setup-tok\n", 0, ""},
		{[]string{"enable-password-login"}, "enable", "", 1, "password sign-in was not turned on:\n  languages: must be a mapping\n"},
	} {
		t.Run(c.args[0], func(t *testing.T) {
			code, out, errOut := cli(t, c.args...)
			if code != c.code || out != c.out || !strings.Contains(errOut, c.errContain) {
				t.Errorf("exit %d, stdout %q, stderr %q; want %d, %q, %q", code, out, errOut, c.code, c.out, c.errContain)
			}
			if calls, _ := f.take(); !slices.Equal(calls, []string{c.call}) {
				t.Errorf("calls = %q, want %q", calls, c.call)
			}
		})
	}
	t.Run("temporary-password names its transport and its use, and stdout holds the secret alone", func(t *testing.T) {
		at := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
		defer f.set(func(f *socketFake) { f.issued = accounts.IssuedPassword{ExpiresAt: at} })
		for _, c := range []struct {
			name   string
			issued accounts.IssuedPassword
			want   []string
			absent []string
		}{
			{"ordinary", accounts.IssuedPassword{ExpiresAt: at}, []string{"then sets a password or passkey", "use it over HTTPS\n"}, []string{"identity provider", "plain HTTP"}},
			{"with its address", accounts.IssuedPassword{ExpiresAt: at, HTTPSOrigin: "https://subflux.example"}, []string{"then sets a password or passkey", "use it over HTTPS, at https://subflux.example\n"}, []string{"plain HTTP"}},
			{"an owner's", accounts.IssuedPassword{ExpiresAt: at, Owner: true}, []string{"then sets a password;", "use it over HTTPS\n"}, []string{"passkey"}},
			{"dormant", accounts.IssuedPassword{ExpiresAt: at, Dormant: true, PasswordKept: true}, []string{"starts account recovery by single sign-on, then links this account with their user name and this password", "their own password is kept", "use it over HTTPS\n"}, []string{"sets a password", "plain HTTP"}},
		} {
			f.set(func(f *socketFake) { f.issued = c.issued })
			code, out, errOut := cli(t, "temporary-password", "alice")
			f.take()
			if code != 0 || out != "temp-pw\n" {
				t.Errorf("%s: exit %d, stdout %q; want 0 and the secret alone", c.name, code, out)
			}
			for _, w := range append(c.want, "this build serves no sign-in page") {
				if !strings.Contains(errOut, w) {
					t.Errorf("%s: stderr %q, want it to say %q", c.name, errOut, w)
				}
			}
			for _, w := range c.absent {
				if strings.Contains(errOut, w) {
					t.Errorf("%s: stderr %q says %q", c.name, errOut, w)
				}
			}
		}
	})
	t.Run("a dormant relink-oidc names the recovery start and the removed link", func(t *testing.T) {
		at := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
		defer f.set(func(f *socketFake) { f.issued = accounts.IssuedPassword{ExpiresAt: at} })
		f.set(func(f *socketFake) { f.issued = accounts.IssuedPassword{ExpiresAt: at, Dormant: true} })
		code, out, errOut := cli(t, "relink-oidc", "alice")
		f.take()
		want := "alice starts account recovery by single sign-on, then links this account with their user name and this password, once, before 2026-12-02T09:00:00Z; their single sign-on link is removed, and their sessions and API keys are revoked\n"
		if code != 0 || out != "temp-pw\n" || !strings.Contains(errOut, want) {
			t.Errorf("exit %d, stdout %q, stderr %q; want the secret and %q", code, out, errOut, want)
		}
	})
	t.Run("create-user's note revokes nothing", func(t *testing.T) {
		at := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
		defer f.set(func(f *socketFake) { f.issued = accounts.IssuedPassword{ExpiresAt: at} })
		for _, issued := range []accounts.IssuedPassword{{ExpiresAt: at}, {ExpiresAt: at, Dormant: true}} {
			f.set(func(f *socketFake) { f.issued = issued })
			code, out, errOut := cli(t, "create-user", "carol")
			f.take()
			if code != 0 || out != "temp-pw\n" || strings.Contains(errOut, "revoked") {
				t.Errorf("dormant %v: exit %d, stdout %q, stderr %q; want the secret alone and no revocation", issued.Dormant, code, out, errOut)
			}
		}
	})
	t.Run("enable-password-login with no file", func(t *testing.T) {
		f.set(func(f *socketFake) { f.login = adminsock.PasswordLogin{AlreadyOn: true} })
		code, out, _ := cli(t, "enable-password-login")
		if code != 0 || out != "password sign-in is already on: subflux runs with no config.yaml; nothing was written\n" {
			t.Errorf("exit %d, stdout %q", code, out)
		}
		f.take()
	})
	t.Run("an unknown user is a JSON error and exit 1", func(t *testing.T) {
		f.set(func(f *socketFake) { f.err = account.ErrNotFound })
		defer f.set(func(f *socketFake) { f.err = nil })
		code, out, errOut := cli(t, "temporary-password", "nobody")
		if e := jsonError(t, errOut); code != 1 || e.Code != "not_found" || out != "" {
			t.Errorf("exit %d, stdout %q, error %+v", code, out, e)
		}
		f.take()
	})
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
	code, _, errOut := cli(t, "setup-token")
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
	for _, args := range [][]string{{"temporary-password"}, {"reset-second-factor"}, {"relink-oidc"}, {"create-key"}, {"create-key", "alice"}, {"create-key", "alice", "--label", ""}, {"temporary-password", "a", "b"}, {"setup-token", "x"}, {"fingerprint", "x"}, {"stage-root", "x"}, {"activate-root"}, {"activate-root", "a", "b"}} {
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
	dir, was := t.TempDir(), paths
	t.Cleanup(func() { paths = was })
	paths = app.Paths{Store: filepath.Join(dir, "sqlite-live"), Backups: filepath.Join(dir, "backups")}
	st, err := statedb.Open(t.Context(), statedb.Config{Dir: paths.Store, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := cli(t, "store", "check"); code != 1 || errOut == "" {
		t.Errorf("beside a running subflux: exit %d, stderr %q; want a refusal", code, errOut)
	}
	if err := st.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"check"}, {"backup"}, {"backups"}} {
		if code, out, errOut := cli(t, append([]string{"store"}, args...)...); code != 0 {
			t.Fatalf("store %q: exit %d, %q, %q", args, code, out, errOut)
		}
	}
	made, err := filepath.Glob(filepath.Join(paths.Backups, "subflux-*.db"))
	if err != nil || len(made) != 1 {
		t.Fatalf("backups %q, %v; want one", made, err)
	}
	if code, out, errOut := cli(t, "store", "restore", filepath.Base(made[0])); code != 0 {
		t.Errorf("restore: exit %d, %q, %q", code, out, errOut)
	}
	if code, _, errOut := cli(t, "store", "restore", "nothing.db"); code != 1 || errOut == "" {
		t.Errorf("a backup nobody made: exit %d, stderr %q", code, errOut)
	}
}

func TestStoreCommandPrintsInspection(t *testing.T) {
	st := statedbtest.Open(t)
	serveSocket(t, adminsock.Deps{Store: st})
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
