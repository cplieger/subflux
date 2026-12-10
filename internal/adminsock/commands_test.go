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
	want := []string{"temporary-password", "reset-second-factor", "relink-oidc", "create-user", "create-key", "setup-token", "enable-password-login", "store"}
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
	for _, c := range []Command{0, Store + 1} {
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
	ExpiresAt: time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC), Secret: "temp-pw",
	HTTPSOrigin: "https://subflux.example", Dormant: true, PasswordKept: true, Owner: true,
}

func (f *fakes) TemporaryPassword(_ context.Context, u string) (accounts.IssuedPassword, error) {
	return fakeIssued, f.record("temporary %s", u)
}

func (f *fakes) ResetSecondFactor(_ context.Context, u string) error {
	return f.record("reset %s", u)
}

func (f *fakes) RelinkOIDC(_ context.Context, u string) (accounts.IssuedPassword, error) {
	return fakeIssued, f.record("relink %s", u)
}

func (f *fakes) CreateUser(_ context.Context, u, r string) (accounts.IssuedPassword, error) {
	return fakeIssued, f.record("create %s %s", u, r)
}

func (f *fakes) CreateKey(_ context.Context, u, l string, s []string) (string, error) {
	return "sfx_key", f.record("key %s %s %v", u, l, s)
}

func (f *fakes) SetupToken(context.Context) (string, error) { return "setup", f.record("setup") }

func (f *fakes) EnablePasswordLogin(context.Context) (PasswordLogin, error) {
	return f.login, f.record("enable")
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
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", path)
		},
	}}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://admin-socket/", bytes.NewReader(body))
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
	logger, rec := capture.New()
	dir, path := sockPaths(t)
	ln := listens(t, dir, path)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- New(Deps{Accounts: f, Settings: f, Store: f, Logger: logger}).Serve(ctx, ln) }()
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
		if e, ok := errors.AsType[*Error](err); !ok || e.Code != "not_found" || e.Message != "the user does not exist" {
			t.Errorf("Call: %v, want a not_found Error in its words and no wrapping text", err)
		}
	})
	for _, c := range []struct {
		err    error
		name   string
		code   string
		words  string
		status int
	}{
		{account.ErrSSOLinked, "an SSO-only linked user", "sso_linked", "the user signs in only by single sign-on", http.StatusForbidden},
		{accounts.ErrNoRecoveryMethod, "a user no sign-in could finish it for", "no_recovery_method", accounts.ErrNoRecoveryMethod.Error(), http.StatusConflict},
	} {
		t.Run("a temporary password for "+c.name+" is "+c.code, func(t *testing.T) {
			path, _ := served(t, &fakes{err: c.err})
			req := &Request{Command: TemporaryPassword, Username: "carol"}
			if _, err := Call(t.Context(), path, req); err == nil || err.Error() != c.words {
				t.Errorf("Call: %v, want the refusal's words %q", err, c.words)
			}
			status, body := post(t, path, req)
			if status != c.status || len(body) != 2 || body["code"] != c.code || body["message"] != c.words {
				t.Errorf("answer = %d %v, want %d with only code %s and its message", status, body, c.status, c.code)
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
		if !rec.AttrContains("adminsock: command failed", "error", "disk on fire") {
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
		path, rec := served(t, &fakes{err: errtext.New("statedb: inspect: no activation in force")})
		_, err := Call(t.Context(), path, &Request{Command: Store, Verify: true})
		if e, ok := errors.AsType[*Error](err); !ok || e.Code != "inspect_failed" || !strings.Contains(e.Message, "no activation") {
			t.Errorf("Call: %v, want inspect_failed naming the cause", err)
		}
		if rec.CountLevel(slog.LevelError, "adminsock: command refused") != 1 {
			t.Error("the store's refusal was not logged at ERROR")
		}
	})
	h := New(Deps{Accounts: &fakes{}, Settings: &fakes{}, Store: &fakes{}, Logger: slog.New(slog.DiscardHandler)}).handler()
	for _, c := range []struct{ name, body, code string }{
		{"an unknown command", `{"command":"drop-tables"}`, "bad_request"},
		{"no command", `{"username":"alice"}`, "unknown_command"},
		{"an unknown field", `{"command":"setup-token","admin":true}`, "bad_request"},
		{"two objects", `{"command":"setup-token"}{"command":"setup-token"}`, "bad_request"},
		{"a body over 4 KiB", `{"command":"create-key","username":"alice","label":"` + strings.Repeat("x", 4<<10) + `"}`, "body_too_large"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(c.body)))
			var e Error
			if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil || e.Code != c.code {
				t.Errorf("status %d body %s, want code %s", w.Code, w.Body, c.code)
			}
		})
	}
	t.Run("a body at 4 KiB is read", func(t *testing.T) {
		f := &fakes{}
		h := New(Deps{Accounts: f, Settings: f, Store: f, Logger: slog.New(slog.DiscardHandler)}).handler()
		head := `{"command":"create-key","username":"alice","label":"`
		body := head + strings.Repeat("x", 4<<10-len(head)-2) + `"}`
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)))
		if w.Code != http.StatusOK || len(f.calls) != 1 {
			t.Errorf("status %d calls %d, want 200 and one call", w.Code, len(f.calls))
		}
	})
}

// TestRefusalWords pins each access refusal's answer and log line: fixed
// words, never the library's text or a Go type.
func TestRefusalWords(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("store MARKER: %w", account.ErrNotFound), "the user does not exist"},
		{access.ErrUsernameEmpty, "the username is empty"},
		{access.ErrUsernameInvalid, "the username holds a disallowed character"},
		{&account.UsernameError{Reason: account.ReasonEmpty}, "the username is empty"},
		{&account.UsernameError{Reason: account.ReasonDisallowedCharacter}, "the username holds a disallowed character"},
		{&account.UsernameError{Reason: account.ReasonTooLong}, "the username is too long"},
		{&account.UsernameError{Reason: "MARKER"}, "the username is refused"},
		{account.ErrUsernameTaken, "the username is taken"},
		{account.ErrUnknownScope, "a key scope is unknown"},
		{&account.TextError{Field: account.TextFieldLabel, Reason: account.ReasonEmpty}, "the label is empty"},
		{&account.TextError{Field: account.TextFieldDisplayName, Reason: account.ReasonTooLong}, "the display name is too long"},
		{&account.TextError{Field: "MARKER", Reason: "MARKER"}, "a text is refused"},
		{account.ErrKeyLabelTaken, "a key with this label already exists"},
		{account.ErrSetupComplete, "setup is already complete"},
		{account.ErrSSOLinked, "the user signs in only by single sign-on"},
		{account.ErrPolicyRefused, "the account policy refuses it"},
	} {
		t.Run(c.want, func(t *testing.T) {
			path, rec := served(t, &fakes{err: c.err})
			_, err := Call(t.Context(), path, &Request{Command: CreateKey, Username: "alice", Label: "ci"})
			if e, ok := errors.AsType[*Error](err); !ok || e.Message != c.want {
				t.Errorf("Call: %v, want the message %q", err, c.want)
			}
			if !rec.AttrContains("adminsock: command refused", "error", c.want) {
				t.Errorf("the refusal was not logged as %q", c.want)
			}
		})
	}
}
