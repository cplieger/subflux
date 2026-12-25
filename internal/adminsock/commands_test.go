package adminsock

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/access/account"
	"github.com/cplieger/go/slogx/capture"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/statedb"
)

func TestCommandWords(t *testing.T) {
	want := []string{"temporary-password", "reset-second-factor", "relink-oidc", "create-user", "create-key", "setup-token", "enable-password-login", "store", "fingerprint", "stage-root", "activate-root"}
	if got := Words(); !slices.Equal(got, want) {
		t.Errorf("Words() = %v, want %v", got, want)
	}
	for _, w := range want {
		var c Command
		if err := c.UnmarshalText([]byte(w)); err != nil {
			t.Errorf("UnmarshalText(%q): %v", w, err)
			continue
		}
		b, err := json.Marshal(c)
		if err != nil || string(b) != `"`+w+`"` {
			t.Errorf("%q marshals as %s, %v", w, b, err)
		}
	}
	for _, c := range []Command{0, ActivateRoot + 1} {
		if _, err := c.MarshalText(); !errors.Is(err, errUnknownCommand) {
			t.Errorf("Command(%d).MarshalText: %v, want errUnknownCommand", c, err)
		}
	}
	var c Command
	if err := c.UnmarshalText([]byte("drop-tables")); !errors.Is(err, errUnknownCommand) {
		t.Errorf("an unknown word: %v, want errUnknownCommand", err)
	}
	if err := c.UnmarshalText(nil); !errors.Is(err, errUnknownCommand) {
		t.Errorf("an empty word: %v, want errUnknownCommand", err)
	}
}

// fakes records each call the socket makes and answers what it is set to.
type fakes struct {
	err     error
	login   PasswordLogin
	calls   []string
	options []statedb.InspectOptions
	mu      sync.Mutex
	panics  bool
}

func (f *fakes) record(format string, a ...any) error {
	if f.panics {
		panic("fake: " + format)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf(format, a...))
	return f.err
}

// take answers the calls and options recorded since the last take.
func (f *fakes) take() ([]string, []statedb.InspectOptions) {
	f.mu.Lock()
	defer f.mu.Unlock()
	calls, opts := f.calls, f.options
	f.calls, f.options = nil, nil
	return calls, opts
}

// fakeIssued is what the fake's temporary-password issue decided.
var fakeIssued = accounts.IssuedPassword{
	ExpiresAt: time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC), Secret: "temp-pw", UserID: 17,
	HTTPSOrigin: "https://subflux.example", Dormant: true, PasswordKept: true, Owner: true,
}

func (f *fakes) TemporaryPassword(_ context.Context, u string) (accounts.IssuedPassword, error) {
	return fakeIssued, f.record("temporary %s", u)
}

func (f *fakes) ResetSecondFactor(_ context.Context, u string) (int64, error) {
	return fakeIssued.UserID, f.record("reset %s", u)
}

func (f *fakes) RelinkOIDC(_ context.Context, u string) (accounts.IssuedPassword, error) {
	return fakeIssued, f.record("relink %s", u)
}

func (f *fakes) CreateUser(_ context.Context, u, r string) (accounts.IssuedPassword, error) {
	return fakeIssued, f.record("create %s %s", u, r)
}

func (f *fakes) CreateKey(_ context.Context, u, l string, s []string) (accounts.IssuedKey, error) {
	return accounts.IssuedKey{Secret: "sfx_key", UserID: fakeIssued.UserID, KeyID: 31}, f.record("key %s %s %v", u, l, s)
}

func (f *fakes) SetupToken(context.Context) (string, error) { return "setup", f.record("setup") }

func (f *fakes) EnablePasswordLogin(context.Context) (PasswordLogin, error) {
	return f.login, f.record("enable")
}

// The fake's root, serving and candidate fingerprints: 0x0a, 0x0b and
// 0x0c, each then zeros.
var fakeRoot, fakeServing, fakeCandidate = [32]byte{0x0a}, [32]byte{0x0b}, [32]byte{0x0c}

func (*fakes) RootFingerprint() [32]byte    { return fakeRoot }
func (*fakes) ServingFingerprint() [32]byte { return fakeServing }

func (f *fakes) StageRoot() ([32]byte, error) { return fakeCandidate, f.record("stage") }

func (f *fakes) ActivateRoot(c [32]byte) error {
	return f.record("activate %s", FingerprintText(c))
}

func (f *fakes) Inspect(_ context.Context, o statedb.InspectOptions) (statedb.Inspection, error) {
	f.mu.Lock()
	f.options = append(f.options, o)
	f.mu.Unlock()
	return statedb.Inspection{Rev: 7, FileBytes: 4096}, f.err
}

// post sends r over the socket at path and answers the raw status and the
// body's members, which must be one JSON object of distinct string members
// and nothing more, within maxReply.
func post(t *testing.T, path string, r *Request) (int, map[string]string) {
	t.Helper()
	body, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return postRaw(t, path, string(body))
}

// postRaw is post with the body as given.
func postRaw(t *testing.T, path, body string) (int, map[string]string) {
	t.Helper()
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", path)
		},
	}}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://admin-socket/", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxReply+1))
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > maxReply {
		t.Fatalf("answer %s is over %d bytes", resp.Status, maxReply)
	}
	out, err := members(raw)
	if err != nil {
		t.Fatalf("answer %s is not one JSON object of distinct string members and nothing more: %v: %q", resp.Status, err, raw)
	}
	return resp.StatusCode, out
}

// members reads raw as one JSON object whose members are distinct strings,
// with nothing after it.
func members(raw []byte) (map[string]string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, fmt.Errorf("no object: %v", err)
	}
	out := map[string]string{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, _ := tok.(string)
		if _, dup := out[key]; dup {
			return nil, fmt.Errorf("member %q twice", key)
		}
		var v string
		if err := dec.Decode(&v); err != nil {
			return nil, fmt.Errorf("member %q: %w", key, err)
		}
		out[key] = v
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("data after the object: %v", err)
	}
	return out, nil
}

// served serves a Server over f on a socket, answering its path and the
// log it writes.
func served(t *testing.T, f *fakes) (string, *capture.Recorder) {
	t.Helper()
	return servedDeps(t, Deps{Accounts: f, Settings: f, Store: f, Certs: f})
}

// servedDeps serves a Server over d, its Logger a capture, on a socket,
// answering its path and the log it writes.
func servedDeps(t *testing.T, d Deps) (string, *capture.Recorder) {
	t.Helper()
	var rec *capture.Recorder
	d.Logger, rec = capture.New()
	_, path := sockPaths(t)
	ln := listens(t, path)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- New(d).Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	return path, rec
}

// logged is every captured record rendered as text.
func logged(rec *capture.Recorder) string {
	var b strings.Builder
	for _, r := range rec.Records() {
		b.WriteString(r.Message)
		r.Attrs(func(a slog.Attr) bool {
			b.WriteString(" " + a.String())
			return true
		})
		b.WriteString("\n")
	}
	return b.String()
}

func TestServerRunsEachCommand(t *testing.T) {
	f := &fakes{login: PasswordLogin{Fields: []formschema.FieldError{{Path: "auth.oidc_enabled", Message: "would leave 1 user without a method"}}}}
	path, rec := served(t, f)
	cases := []struct {
		req       Request
		call      string
		secret    string
		wantField bool
	}{
		{Request{Command: TemporaryPassword, Username: "alice"}, "temporary alice", "temp-pw", false},
		{Request{Command: ResetSecondFactor, Username: "alice"}, "reset alice", "", false},
		{Request{Command: RelinkOIDC, Username: "alice"}, "relink alice", "temp-pw", false},
		{Request{Command: CreateUser, Username: "bob", Role: "admin"}, "create bob admin", "temp-pw", false},
		{Request{Command: CreateKey, Username: "bob", Label: "ci", Scopes: []string{"read"}}, "key bob ci [read]", "sfx_key", false},
		{Request{Command: SetupToken}, "setup", "setup", false},
		{Request{Command: EnablePasswordLogin}, "enable", "", true},
		{Request{Command: StageRoot}, "stage", "", false},
		{Request{Command: ActivateRoot, Fingerprint: FingerprintText(fakeCandidate)}, "activate " + FingerprintText(fakeCandidate), "", false},
	}
	for _, c := range cases {
		t.Run(c.req.Command.String(), func(t *testing.T) {
			reply, err := Call(t.Context(), path, &c.req)
			if err != nil {
				t.Fatal(err)
			}
			if calls, _ := f.take(); !slices.Equal(calls, []string{c.call}) {
				t.Errorf("calls = %q, want %q", calls, c.call)
			}
			if reply.Secret != c.secret {
				t.Errorf("secret = %q, want %q", reply.Secret, c.secret)
			}
			if got := len(reply.Fields) == 1; got != c.wantField {
				t.Errorf("fields = %v", reply.Fields)
			}
		})
	}
	t.Run("an issued password carries what the issue decided", func(t *testing.T) {
		for _, c := range []Command{TemporaryPassword, RelinkOIDC, CreateUser} {
			reply, err := Call(t.Context(), path, &Request{Command: c, Username: "alice"})
			f.take()
			want := Issued{ExpiresAt: fakeIssued.ExpiresAt, HTTPSOrigin: fakeIssued.HTTPSOrigin, Dormant: true, PasswordKept: true, Owner: true}
			if err != nil || reply.Issued == nil || *reply.Issued != want {
				t.Errorf("%s: Issued = %+v, %v; want %+v", c, reply.Issued, err, want)
			}
		}
	})
	if strings.Contains(logged(rec), fakeIssued.Secret) {
		t.Errorf("a password reached the log:\n%s", logged(rec))
	}
}

func TestServerStorePassesFlags(t *testing.T) {
	f := &fakes{}
	path, _ := served(t, f)
	for _, o := range []statedb.InspectOptions{{}, {Verify: true}, {Verify: true, Repair: true}} {
		reply, err := Call(t.Context(), path, &Request{Command: Store, Verify: o.Verify, Repair: o.Repair})
		if err != nil {
			t.Fatal(err)
		}
		if reply.Inspection == nil || reply.Inspection.Rev != 7 {
			t.Errorf("%+v: inspection = %+v", o, reply.Inspection)
		}
	}
	if _, opts := f.take(); !slices.Equal(opts, []statedb.InspectOptions{{}, {Verify: true}, {Verify: true, Repair: true}}) {
		t.Errorf("options = %+v, want none, verify, verify and repair", opts)
	}
	_, err := Call(t.Context(), path, &Request{Command: Store, Repair: true})
	if e, ok := errors.AsType[*Error](err); !ok || e.Code != "bad_request" {
		t.Errorf("repair without verify: %v, want bad_request", err)
	}
	if _, opts := f.take(); len(opts) != 0 {
		t.Errorf("repair without verify reached Inspect with %+v", opts)
	}
}

func TestServerRefusals(t *testing.T) {
	t.Run("an unknown user is a JSON not_found error in the sentinel's words", func(t *testing.T) {
		path, _ := served(t, &fakes{err: fmt.Errorf("store MARKER: %w", account.ErrNotFound)})
		_, err := Call(t.Context(), path, &Request{Command: TemporaryPassword, Username: "nobody"})
		if e, ok := errors.AsType[*Error](err); !ok || e.Code != "not_found" || e.Message != "no user has that username" {
			t.Errorf("Call: %v, want a not_found Error in subflux's words and no wrapping text", err)
		}
	})
	for _, c := range []struct {
		err    error
		name   string
		code   string
		msg    string
		status int
	}{
		{fmt.Errorf("MARKER: %w", account.ErrSSOLinked), "an SSO-only linked user", "sso_linked", "the account signs in only by single sign-on while it is linked; relink-oidc replaces the link with a temporary password", http.StatusForbidden},
		{fmt.Errorf("MARKER: %w", accounts.ErrOwnerNeedsPasswordLogin), "an owner with password sign-in off", "no_recovery_method", "no sign-in could finish a temporary password: an owner replaces a temporary password only with a password; run `subflux enable-password-login` first", http.StatusConflict},
		{fmt.Errorf("MARKER: %w", account.ErrOwnerNeedsBreakGlass), "an owner it would leave without a password", "owner_needs_break_glass", "the owner would be left without a password to sign in with if their other sign-in methods stop working; issue them a temporary password instead", http.StatusConflict},
		{&account.PolicyError{Op: account.OpCreateUser, Reason: "first_owner_needs_password_login"}, "a refused first admin", "forbidden", "the first admin becomes the owner, whose temporary password only a password replaces; run `subflux enable-password-login` first", http.StatusForbidden},
		{&account.PolicyError{Op: account.OpCreateUser, Reason: account.ReasonNotAdmin}, "an access policy reason", "forbidden", "the account policy refuses the command: " + account.ReasonNotAdmin, http.StatusForbidden},
		{&account.PolicyError{Op: account.OpCreateUser, Reason: "MARKER"}, "an unknown policy reason", "forbidden", "the account policy refuses the command", http.StatusForbidden},
		{&account.UsernameError{Reason: account.ReasonTooLong}, "a long username", "username_invalid", "the username is too long", http.StatusBadRequest},
	} {
		t.Run("a temporary password for "+c.name+" is "+c.code, func(t *testing.T) {
			path, _ := served(t, &fakes{err: c.err})
			req := &Request{Command: TemporaryPassword, Username: "carol"}
			if _, err := Call(t.Context(), path, req); err == nil || err.Error() != c.msg {
				t.Errorf("Call: %v, want %q", err, c.msg)
			}
			status, body := post(t, path, req)
			if status != c.status || len(body) != 2 || body["code"] != c.code || body["message"] != c.msg {
				t.Errorf("answer = %d %v, want %d with only code %s and %q", status, body, c.status, c.code, c.msg)
			}
		})
	}
	for _, c := range []struct {
		err     error
		command Command
		code    string
	}{
		{accounts.ErrNoSecondFactor, ResetSecondFactor, "no_second_factor"},
		{accounts.ErrNotLinked, RelinkOIDC, "not_linked"},
	} {
		t.Run(c.command.String()+" answers "+c.code+" in the sentinel's words", func(t *testing.T) {
			path, _ := served(t, &fakes{err: c.err})
			status, body := post(t, path, &Request{Command: c.command, Username: "carol"})
			if status != http.StatusConflict || body["code"] != c.code || body["message"] != c.err.Error() {
				t.Errorf("answer = %d %v, want 409 with code %s and %q", status, body, c.code, c.err)
			}
		})
	}
	t.Run("a label another key of the user holds is label_taken", func(t *testing.T) {
		path, _ := served(t, &fakes{err: account.ErrKeyLabelTaken})
		_, err := Call(t.Context(), path, &Request{Command: CreateKey, Username: "alice", Label: "ci"})
		if e, ok := errors.AsType[*Error](err); !ok || e.Code != "label_taken" {
			t.Errorf("Call: %v, want a label_taken Error", err)
		}
	})
	t.Run("a backend failure is internal and logged", func(t *testing.T) {
		path, rec := served(t, &fakes{err: errtext.New("disk on fire")})
		_, err := Call(t.Context(), path, &Request{Command: SetupToken})
		if e, ok := errors.AsType[*Error](err); !ok || e.Code != "internal_error" || strings.Contains(e.Message, "disk") {
			t.Errorf("Call: %v, want an internal Error naming no cause", err)
		}
		if !rec.AttrContains("an admin socket command failed", "error", "disk on fire") {
			t.Error("the cause was not logged")
		}
	})
	t.Run("a panicking command is httpserver's internal_error", func(t *testing.T) {
		path, _ := served(t, &fakes{panics: true})
		_, err := Call(t.Context(), path, &Request{Command: SetupToken})
		if e, ok := errors.AsType[*Error](err); !ok || e.Code != "internal_error" || e.Message != "internal error" {
			t.Errorf("Call: %v, want the Recoverer's internal_error envelope", err)
		}
	})
	t.Run("a store refusal is answered with its text", func(t *testing.T) {
		path, rec := served(t, &fakes{err: errtext.New("could not verify the state store: no activation is in force yet")})
		_, err := Call(t.Context(), path, &Request{Command: Store, Verify: true})
		if e, ok := errors.AsType[*Error](err); !ok || e.Code != "inspect_failed" || !strings.Contains(e.Message, "no activation") {
			t.Errorf("Call: %v, want inspect_failed naming the cause", err)
		}
		if rec.CountLevel(slog.LevelError, "an admin socket command was refused") != 1 {
			t.Error("the store's refusal was not logged at ERROR")
		}
	})
	t.Run("a connection the listener did not peer-check is refused before the body is read", func(t *testing.T) {
		f := &fakes{}
		h := New(Deps{Accounts: f, Settings: f, Store: f, Logger: slog.New(slog.DiscardHandler)}).handler()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"command":"setup-token"}`)))
		var e Error
		if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil || w.Code != http.StatusForbidden || e.Code != "peer_unverified" || len(f.calls) != 0 {
			t.Errorf("status %d body %s calls %d, want 403 peer_unverified and no call", w.Code, w.Body, len(f.calls))
		}
	})
	path, _ := served(t, &fakes{})
	for _, c := range []struct{ name, body, code string }{
		{"an unknown command", `{"command":"drop-tables"}`, "bad_request"},
		{"no command", `{"username":"alice"}`, "unknown_command"},
		{"an unknown field", `{"command":"setup-token","admin":true}`, "bad_request"},
		{"two objects", `{"command":"setup-token"}{"command":"setup-token"}`, "bad_request"},
		{"a body over 4 KiB", `{"command":"create-key","username":"alice","label":"` + strings.Repeat("x", 4<<10) + `"}`, "body_too_large"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, body := postRaw(t, path, c.body); body["code"] != c.code {
				t.Errorf("answer %v, want code %s", body, c.code)
			}
		})
	}
	t.Run("a body at 4 KiB is read", func(t *testing.T) {
		f := &fakes{}
		path, _ := served(t, f)
		head := `{"command":"create-key","username":"alice","label":"`
		body := head + strings.Repeat("x", 4<<10-len(head)-2) + `"}`
		status, _ := postRaw(t, path, body)
		if calls, _ := f.take(); status != http.StatusOK || len(calls) != 1 {
			t.Errorf("status %d calls %d, want 200 and one call", status, len(calls))
		}
	})
}

// TestServerLogsNoUsername pins that neither a command's log line nor its
// refusal's carries the username the request named, since an owner can
// paste a secret into it: the line names the peer and the IDs the store
// resolved.
// TestFingerprintVerb pins the fingerprint command: both fingerprints in
// FingerprintText's form, and a log line naming only the command and the
// peer.
func TestFingerprintVerb(t *testing.T) {
	path, rec := served(t, &fakes{})
	reply, err := Call(t.Context(), path, &Request{Command: Fingerprint})
	if err != nil {
		t.Fatal(err)
	}
	want := Fingerprints{Root: FingerprintText(fakeRoot), Serving: FingerprintText(fakeServing)}
	if reply.Fingerprints == nil || *reply.Fingerprints != want || reply.Secret != "" {
		t.Errorf("reply = %+v with fingerprints %+v, want %+v alone", reply, reply.Fingerprints, want)
	}
	records := rec.Records()
	if len(records) != 1 || records[0].Message != "admin socket command" {
		t.Fatalf("log:\n%s", logged(rec))
	}
	var keys []string
	records[0].Attrs(func(a slog.Attr) bool {
		keys = append(keys, a.Key)
		if a.Key == "command" && a.Value.String() != "fingerprint" {
			t.Errorf("command = %s, want fingerprint", a.Value)
		}
		return true
	})
	if !slices.Equal(keys, []string{"command", "peer_uid"}) {
		t.Errorf("log attributes %v, want command and peer_uid alone", keys)
	}
}

func TestServerLogsNoUsername(t *testing.T) {
	const pasted = "SECRET-MARKER-0123-4567"
	t.Run("a command", func(t *testing.T) {
		path, rec := served(t, &fakes{})
		for _, req := range []Request{
			{Command: TemporaryPassword, Username: pasted},
			{Command: ResetSecondFactor, Username: pasted},
			{Command: CreateKey, Username: pasted, Label: "ci"},
		} {
			if _, err := Call(t.Context(), path, &req); err != nil {
				t.Fatalf("%s: %v", req.Command, err)
			}
		}
		log := logged(rec)
		if strings.Contains(log, "SECRET-MARKER") {
			t.Errorf("the username reached the log:\n%s", log)
		}
		for _, want := range []string{"user=17", "key=31", "peer_uid="} {
			if !strings.Contains(log, want) {
				t.Errorf("the log does not hold %s:\n%s", want, log)
			}
		}
	})
	t.Run("a refusal and a failure", func(t *testing.T) {
		for _, err := range []error{account.ErrNotFound, errtext.New("disk on fire")} {
			path, rec := served(t, &fakes{err: err})
			if _, callErr := Call(t.Context(), path, &Request{Command: TemporaryPassword, Username: pasted}); callErr == nil {
				t.Fatal("Call succeeded")
			}
			if log := logged(rec); strings.Contains(log, "SECRET-MARKER") || !strings.Contains(log, "peer_uid=") {
				t.Errorf("%v: the log holds the username or no peer:\n%s", err, log)
			}
		}
	})
}

// TestRefusalWords pins each refusal row's answer and log line: fixed
// words, never the text of the error's chain, which MARKER stands for.
func TestRefusalWords(t *testing.T) {
	const noRecovery = "no sign-in could finish a temporary password: %s"
	for _, c := range []struct {
		err  error
		want string
	}{
		{errTooLarge, "the admin socket request is over 4 KiB"},
		{errMalformed, "the admin socket request is not one JSON object of known fields"},
		{errUnknownCommand, errtext.Line(errUnknownCommand)},
		{errRepairNeedsVerify, "a store repair needs a verify"},
		{fmt.Errorf("store MARKER: %w", account.ErrNotFound), "no user has that username"},
		{fmt.Errorf("MARKER: %w", access.ErrUsernameEmpty), "the username is empty"},
		{fmt.Errorf("MARKER: %w", access.ErrUsernameInvalid), "the username holds a disallowed character"},
		{&account.UsernameError{Reason: account.ReasonEmpty}, "the username is empty"},
		{&account.UsernameError{Reason: account.ReasonDisallowedCharacter}, "the username holds a disallowed character"},
		{&account.UsernameError{Reason: account.ReasonTooLong}, "the username is too long"},
		{&account.UsernameError{Reason: "MARKER"}, "the username is refused"},
		{fmt.Errorf("MARKER: %w", account.ErrUsernameTaken), "the username is taken"},
		{fmt.Errorf("MARKER: %w", accounts.ErrUnknownRole), "the role must be admin or user"},
		{fmt.Errorf("MARKER: %w", account.ErrUnknownScope), "a key scope is unknown"},
		{&account.TextError{Field: account.TextFieldLabel, Reason: account.ReasonEmpty}, "the key label is empty"},
		{&account.TextError{Field: account.TextFieldDisplayName, Reason: account.ReasonTooLong}, "the display name is too long"},
		{&account.TextError{Field: "MARKER", Reason: "MARKER"}, "a text is refused"},
		{fmt.Errorf("MARKER: %w", account.ErrKeyLabelTaken), "the user already has a key with that label"},
		{fmt.Errorf("MARKER: %w", account.ErrSetupComplete), "setup is complete: a user exists, so create users with create-user"},
		{fmt.Errorf("MARKER: %w", account.ErrSSOLinked), "the account signs in only by single sign-on while it is linked; relink-oidc replaces the link with a temporary password"},
		{fmt.Errorf("MARKER: %w", accounts.ErrOwnerNeedsPasswordLogin), fmt.Sprintf(noRecovery, "an owner replaces a temporary password only with a password; run `subflux enable-password-login` first")},
		{fmt.Errorf("MARKER: %w", accounts.ErrNoCredentialToSet), fmt.Sprintf(noRecovery, "run `subflux enable-password-login`, or list an https passkey origin in auth.passkey_origins, so the user can set a credential")},
		{fmt.Errorf("MARKER: %w", accounts.ErrAuthSectionUnloaded), fmt.Sprintf(noRecovery, "the auth section failed to load and the account links single sign-on; repair config.yaml first")},
		{fmt.Errorf("MARKER: %w", accounts.ErrSSOOff), fmt.Sprintf(noRecovery, "the account links single sign-on with it, which needs auth.oidc_enabled")},
		{fmt.Errorf("MARKER: %w", accounts.ErrSSOUnavailable), fmt.Sprintf(noRecovery, "the account links single sign-on with it, and the identity provider is unavailable; the server log names why")},
		{errtext.Errorf("%w: MARKER", accounts.ErrNoRecoveryMethod), "no sign-in could finish a temporary password"},
		{fmt.Errorf("MARKER: %w", accounts.ErrNoSecondFactor), "the user has no authenticator app or recovery code"},
		{fmt.Errorf("MARKER: %w", accounts.ErrNotLinked), "the user links no single sign-on identity"},
		{fmt.Errorf("MARKER: %w", account.ErrOwnerNeedsBreakGlass), "the owner would be left without a password to sign in with if their other sign-in methods stop working; issue them a temporary password instead"},
		{&account.PolicyError{Op: account.OpCreateUser, Reason: "first_account_admin"}, "the first account must be an admin, which becomes the owner"},
		{&account.PolicyError{Op: account.OpCreateUser, Reason: "first_owner_needs_auth_settings"}, "the auth section of config.yaml failed to load; repair it, then create the first admin"},
		{&account.PolicyError{Op: account.OpCreateUser, Reason: "first_owner_needs_password_login"}, "the first admin becomes the owner, whose temporary password only a password replaces; run `subflux enable-password-login` first"},
		{&account.PolicyError{Op: account.OpCreateUser, Reason: "first_owner_pending"}, "an admin created earlier is still to become the owner; restart subflux, which marks it, then retry"},
		{&account.PolicyError{Op: account.OpCreateUser, Reason: "account_disabled"}, "the account is disabled, so no sign-in could spend a temporary password"},
		{&account.PolicyError{Op: account.OpCreateUser, Reason: account.ReasonNotAdmin}, "the account policy refuses the command: " + account.ReasonNotAdmin},
		{&account.PolicyError{Op: account.OpCreateUser, Reason: "MARKER"}, "the account policy refuses the command"},
		{fmt.Errorf("MARKER: %w", account.ErrPolicyRefused), "the account policy refuses the command"},
	} {
		t.Run(c.want, func(t *testing.T) {
			path, rec := served(t, &fakes{err: c.err})
			_, err := Call(t.Context(), path, &Request{Command: CreateKey, Username: "alice", Label: "ci"})
			if e, ok := errors.AsType[*Error](err); !ok || e.Message != c.want {
				t.Errorf("Call: %v, want the message %q", err, c.want)
			}
			if !rec.AttrContains("an admin socket command was refused", "error", c.want) {
				t.Errorf("the refusal was not logged as %q", c.want)
			}
		})
	}
}
