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

	"github.com/cplieger/access/accessadmin"
	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/core/slogx/capture"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/statedb"
)

func TestCommandWords(t *testing.T) {
	want := []string{"store-status", "allowed-hosts", "trusted-proxies", "fingerprint", "stage-root", "activate-root"}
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
	err    error
	calls  []string
	verify []bool
	mu     sync.Mutex
	panics bool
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
func (f *fakes) take() ([]string, []bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	calls, opts := f.calls, f.verify
	f.calls, f.verify = nil, nil
	return calls, opts
}

// ServeHTTP stands in for access's commands.
func (f *fakes) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	_ = f.record("accounts")
	w.WriteHeader(http.StatusNoContent)
}

func (f *fakes) AllowHosts(_ context.Context, names []string) error {
	return f.record("hosts %v", names)
}

func (f *fakes) TrustProxies(_ context.Context, proxies []string) error {
	return f.record("proxies %v", proxies)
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

func (f *fakes) Inspect(_ context.Context, verify bool) (statedb.Inspection, error) {
	f.mu.Lock()
	f.verify = append(f.verify, verify)
	f.mu.Unlock()
	return statedb.Inspection{FileBytes: 4096}, f.err
}

// post sends body over the socket at path and answers the raw status and the
// answer's members, which must be one JSON object of distinct string members
// and nothing more, within maxReply.
func post(t *testing.T, path, body string) (int, map[string]string) {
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
	return servedDeps(t, Deps{Accounts: f, Reach: f, Store: f, Certs: f})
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
	f := &fakes{}
	path, _ := served(t, f)
	for _, c := range []struct {
		req  Request
		call string
	}{
		{Request{Command: AllowedHosts, List: []string{"nas.lan"}}, "hosts [nas.lan]"},
		{Request{Command: TrustedProxies}, "proxies []"},
		{Request{Command: StageRoot}, "stage"},
		{Request{Command: ActivateRoot, Fingerprint: FingerprintText(fakeCandidate)}, "activate " + FingerprintText(fakeCandidate)},
	} {
		t.Run(c.req.Command.String(), func(t *testing.T) {
			if _, err := Call(t.Context(), path, &c.req); err != nil {
				t.Fatal(err)
			}
			if calls, _ := f.take(); !slices.Equal(calls, []string{c.call}) {
				t.Errorf("calls = %q, want %q", calls, c.call)
			}
		})
	}
	t.Run("the accounts' own", func(t *testing.T) {
		client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", path)
		}}}
		defer client.CloseIdleConnections()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://admin-socket"+accessadmin.Path, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if calls, _ := f.take(); resp.StatusCode != http.StatusNoContent || !slices.Equal(calls, []string{"accounts"}) {
			t.Errorf("%s = %d with the calls %q, want access's handler asked once", accessadmin.Path, resp.StatusCode, calls)
		}
	})
}

func TestServerStorePassesVerify(t *testing.T) {
	f := &fakes{}
	path, _ := served(t, f)
	for _, verify := range []bool{false, true} {
		reply, err := Call(t.Context(), path, &Request{Command: StoreStatus, Verify: verify})
		if err != nil {
			t.Fatal(err)
		}
		if reply.Inspection == nil || reply.Inspection.FileBytes != 4096 {
			t.Errorf("verify %v: inspection = %+v", verify, reply.Inspection)
		}
	}
	if _, got := f.take(); !slices.Equal(got, []bool{false, true}) {
		t.Errorf("verify passed as %v, want false, then true", got)
	}
}

func TestServerRefusals(t *testing.T) {
	t.Run("a backend failure is internal and logged", func(t *testing.T) {
		path, rec := served(t, &fakes{err: errtext.New("disk on fire")})
		_, err := Call(t.Context(), path, &Request{Command: TrustedProxies})
		if e, ok := errors.AsType[*Error](err); !ok || e.Code != "internal_error" || strings.Contains(e.Message, "disk") {
			t.Errorf("Call: %v, want an internal Error naming no cause", err)
		}
		if !rec.AttrContains("an admin socket command failed", "error", "disk on fire") {
			t.Error("the cause was not logged")
		}
	})
	t.Run("a list with entries it cannot hold is answered with their places", func(t *testing.T) {
		for want, fields := range map[string]errcode.FieldErrors{
			"entry 2, 4": {{Path: "names[1]", Code: errcode.FieldMalformed}, {Path: "names[3]", Code: errcode.FieldMalformed}},
			"too long":   {{Path: "names", Code: errcode.FieldRange}},
		} {
			path, _ := served(t, &fakes{err: errtext.Errorf("no save: %w", fields)})
			_, err := Call(t.Context(), path, &Request{Command: AllowedHosts, List: []string{"a", "b"}})
			if e, ok := errors.AsType[*Error](err); !ok || e.Code != "invalid_request" || !strings.Contains(e.Message, want) {
				t.Errorf("Call: %v, want invalid_request with %q", err, want)
			}
		}
	})
	t.Run("a panicking command is httpserver's internal_error", func(t *testing.T) {
		path, _ := served(t, &fakes{panics: true})
		_, err := Call(t.Context(), path, &Request{Command: TrustedProxies})
		if e, ok := errors.AsType[*Error](err); !ok || e.Code != "internal_error" || e.Message != "internal error" {
			t.Errorf("Call: %v, want the Recoverer's internal_error envelope", err)
		}
	})
	t.Run("a store refusal is answered with its text", func(t *testing.T) {
		path, rec := served(t, &fakes{err: errtext.New("could not verify the state store: no activation is in force yet")})
		_, err := Call(t.Context(), path, &Request{Command: StoreStatus, Verify: true})
		if e, ok := errors.AsType[*Error](err); !ok || e.Code != "inspect_failed" || !strings.Contains(e.Message, "no activation") {
			t.Errorf("Call: %v, want inspect_failed naming the cause", err)
		}
		if rec.CountLevel(slog.LevelError, "an admin socket command was refused") != 1 {
			t.Error("the store's refusal was not logged at ERROR")
		}
	})
	t.Run("a connection the listener did not peer-check is refused before the body is read", func(t *testing.T) {
		f := &fakes{}
		h := New(Deps{Accounts: f, Reach: f, Store: f, Logger: slog.New(slog.DiscardHandler)}).handler()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"command":"trusted-proxies"}`)))
		var e Error
		if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil || w.Code != http.StatusForbidden || e.Code != "peer_unverified" || len(f.calls) != 0 {
			t.Errorf("status %d body %s calls %d, want 403 peer_unverified and no call", w.Code, w.Body, len(f.calls))
		}
	})
	path, _ := served(t, &fakes{})
	for _, c := range []struct{ name, body, code string }{
		{"an unknown command", `{"command":"drop-tables"}`, "bad_request"},
		{"no command", `{"verify":true}`, "unknown_command"},
		{"an unknown field", `{"command":"reach","admin":true}`, "bad_request"},
		{"two objects", `{"command":"reach"}{"command":"reach"}`, "bad_request"},
		{"a fingerprint that is none", `{"command":"activate-root","fingerprint":"zz"}`, "bad_request"},
		{"a body over 4 KiB", `{"command":"activate-root","fingerprint":"` + strings.Repeat("0", 4<<10) + `"}`, "body_too_large"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, body := post(t, path, c.body); body["code"] != c.code {
				t.Errorf("answer %v, want code %s", body, c.code)
			}
		})
	}
	t.Run("a body at 4 KiB is read", func(t *testing.T) {
		f := &fakes{}
		path, _ := served(t, f)
		const body = `{"command":"trusted-proxies"}`
		status, _ := post(t, path, body+strings.Repeat(" ", 4<<10-len(body)))
		if calls, _ := f.take(); status != http.StatusOK || len(calls) != 1 {
			t.Errorf("status %d calls %d, want 200 and one call", status, len(calls))
		}
	})
}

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
	if reply.Fingerprints == nil || *reply.Fingerprints != want {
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
