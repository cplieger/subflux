package errtext_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
	"unicode/utf8"

	"github.com/cplieger/arrapi/v3"
	"github.com/cplieger/plexapi/v3"
	"github.com/cplieger/subflux/internal/errtext"
)

// own is a Sentence over a field and what it wraps.
type own struct {
	err  error
	name string
}

func (e *own) Error() string { return "own " + e.name + ": " + errtext.Line(e.err) }
func (e *own) Unwrap() error { return e.err }
func (*own) OwnSentence()    {}

func decodeErr(t *testing.T, body string, into any) error {
	t.Helper()
	err := json.Unmarshal([]byte(body), into)
	if err == nil {
		t.Fatalf("decoding %q succeeded", body)
	}
	return err
}

func TestLineRendersTypedFactsOnly(t *testing.T) {
	marker := errors.New("MARKER")
	status := &arrapi.StatusError{Code: 500, Message: "MARKER", Body: `{"message":"MARKER"}`, Path: "/api/v3/MARKER"}
	cases := map[string]struct {
		err  error
		want string
	}{
		"nil":                        {nil, ""},
		"an untyped error":           {marker, "*errors.errorString"},
		"an untyped wrap":            {fmt.Errorf("dial https://u:MARKER@h: %w", marker), "*fmt.wrapError"},
		"an own sentence":            {fmt.Errorf("MARKER: %w", &own{name: "scan", err: status}), "own scan: HTTP 500"},
		"an arr status":              {fmt.Errorf("MARKER: %w", status), "HTTP 500"},
		"an arr status in a join":    {errors.Join(marker, status), "HTTP 500"},
		"an arr cap":                 {&arrapi.ResponseTooLargeError{Path: "/MARKER", Limit: 1024}, "the answer is over its 1024-byte limit"},
		"an arr decode":              {&arrapi.DecodeError{Err: marker, Path: "/api/v3/series"}, "arrapi: decode /api/v3/series: the answer does not decode"},
		"an arr unsupported version": {&arrapi.UnsupportedAPIError{Reason: arrapi.ReasonWrongApp, App: "MARKER", Version: "MARKER"}, "the URL answers as another application"},
		"an arr check":               {&arrapi.CheckError{Reason: arrapi.CheckKey, Err: &arrapi.StatusError{Code: 401, Message: "MARKER"}}, "the API key is refused: HTTP 401"},
		"an arr check without cause": {&arrapi.CheckError{Reason: arrapi.CheckServer}, "the server failed"},
		"an arr grab":                {&arrapi.GrabError{Reason: arrapi.GrabUnmapped, Err: &arrapi.StatusError{Code: 404, Body: "MARKER"}}, "grab refused (not mapped): HTTP 404"},
		"an arr grab without status": {&arrapi.GrabError{Reason: arrapi.GrabNotCached}, "grab refused (not in the search cache)"},
		"an arr server change":       {&arrapi.ServerChangedError{Origin: "https://MARKER", From: "MARKER", To: "MARKER2"}, "the server behind the URL changed"},
		"an arr command verdict":     {fmt.Errorf("MARKER: %w", arrapi.ErrCommandOutcomeUnknown), "the command's outcome is unknown"},
		"a plex status":              {&plexapi.StatusError{Code: 503, Status: "503 MARKER", Method: "GET", Path: "/MARKER"}, "HTTP 503"},
		"a plex cap":                 {&plexapi.ResponseTooLargeError{Path: "/MARKER", Limit: 2048}, "the answer is over its 2048-byte limit"},
		"a plex not found":           {fmt.Errorf("MARKER: %w", plexapi.ErrNotFound), "not found"},
		"a cancel":                   {fmt.Errorf("MARKER: %w", context.Canceled), "canceled"},
		"a deadline":                 {fmt.Errorf("MARKER: %w", context.DeadlineExceeded), "deadline exceeded"},
		"a path error":               {&fs.PathError{Op: "open", Path: "/srv/MARKER", Err: syscall.ENOENT}, "open: no such file or directory"},
		"a path error without errno": {&fs.PathError{Op: "open", Path: "/srv/MARKER", Err: marker}, "open: *errors.errorString"},
		"a link error":               {&os.LinkError{Op: "rename", Old: "/MARKER", New: "/MARKER2", Err: syscall.EXDEV}, "rename: invalid cross-device link"},
		"a syscall error":            {os.NewSyscallError("fsync", syscall.EIO), "fsync: input/output error"},
		"a bare errno":               {fmt.Errorf("MARKER: %w", syscall.ENOSPC), "no space left on device"},
		"a JSON syntax error":        {decodeErr(t, `{MARKER`, new(map[string]int)), "invalid JSON at byte 2"},
		"a JSON type error":          {decodeErr(t, `{"MARKER":"MARKER"}`, new(map[string]int)), "JSON does not decode into int"},
		"a DNS failure":              {&net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Name: "MARKER.invalid", Err: "MARKER"}}, "the host name did not resolve"},
		"a refusal":                  {&net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{Port: 1}, Err: syscall.ECONNREFUSED}, "the connection was refused"},
		"a cut answer":               {fmt.Errorf("MARKER: %w", io.ErrUnexpectedEOF), "the connection was reset"},
		"an end of input":            {fmt.Errorf("MARKER: %w", io.EOF), "end of input"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := errtext.Line(c.err); got != c.want {
				t.Errorf("Line = %q, want %q", got, c.want)
			}
		})
	}
}

func TestLineIsOneCappedLine(t *testing.T) {
	long := &own{name: strings.Repeat("x\n", 400)}
	got := errtext.Line(long)
	if len(got) > 256 || strings.ContainsAny(got, "\r\n") || !utf8.ValidString(got) || !strings.HasPrefix(got, "own x x") {
		t.Errorf("Line = %q (%d bytes), want one valid line of at most 256 bytes", got, len(got))
	}
}

func TestText(t *testing.T) {
	t.Run("a code word", func(t *testing.T) {
		if got := errtext.Code("provider_failed").String(); got != "provider_failed" {
			t.Errorf("Code = %q, want provider_failed", got)
		}
	})
	t.Run("a word outside the code grammar", func(t *testing.T) {
		for _, w := range []string{"", "MARKER", "no space", "a-b", "https://h", strings.Repeat("a", 65)} {
			if got := errtext.Code(w); got != (errtext.Text{}) {
				t.Errorf("Code(%q) = %q, want the zero Text", w, got)
			}
		}
	})
	t.Run("an error", func(t *testing.T) {
		if got := errtext.Of(errors.New("MARKER")).String(); got != "*errors.errorString" {
			t.Errorf("Of = %q, want the type name", got)
		}
		if got := errtext.Of(nil); got != (errtext.Text{}) {
			t.Errorf("Of(nil) = %q, want the zero Text", got)
		}
	})
	t.Run("a list", func(t *testing.T) {
		got := errtext.List(errtext.Code("no_candidate"), errtext.Text{}, errtext.Code("different_cut"))
		if got.String() != "no_candidate,different_cut" {
			t.Errorf("List = %q, want the two words", got)
		}
	})
	t.Run("a stored text", func(t *testing.T) {
		b, err := errtext.Code("sync_failed").MarshalText()
		var back errtext.Text
		if err != nil || back.UnmarshalText(b) != nil || back != errtext.Code("sync_failed") {
			t.Errorf("round trip = %q, %v; want sync_failed", back, err)
		}
		var edited errtext.Text
		_ = edited.UnmarshalText([]byte(strings.Repeat("y\n", 400)))
		if s := edited.String(); len(s) > 512 || len(s) < 500 || strings.ContainsAny(s, "\r\n") {
			t.Errorf("edited text = %q (%d bytes), want one line cut at 512 bytes", s, len(s))
		}
	})
}
