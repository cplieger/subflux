package errtext_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/url"
	"strings"
	"syscall"
	"testing"

	"github.com/cplieger/go/core/slogx/capture"
	"github.com/cplieger/subflux/internal/errtext"
)

// TestDetailTypes holds an error with no words to fixed words in its line,
// with its Go type only in the log attributes Detail gives.
func TestDetailTypes(t *testing.T) {
	marker := errors.New("MARKER")
	cases := map[string]struct {
		err        error
		line, kind string
	}{
		"an untyped error":           {marker, "an unexpected error", "*errors.errorString"},
		"under a caller's wrap":      {fmt.Errorf("MARKER: %w", marker), "an unexpected error", "*errors.errorString"},
		"in a sentence":              {errtext.Errorf("the scan failed: %w", marker), "the scan failed: an unexpected error", "*errors.errorString"},
		"in a join":                  {errors.Join(errtext.New("one"), marker), "one; an unexpected error", "*errors.errorString"},
		"a path error without errno": {&fs.PathError{Op: "open", Path: "/srv/MARKER", Err: marker}, "could not open the file: an unexpected error", "*errors.errorString"},
		"an errno":                   {fmt.Errorf("MARKER: %w", syscall.ENOSPC), "no space left on device", ""},
		"own words":                  {errtext.New("the store is closed"), "the store is closed", ""},
		"an unprinted unwrap":        {&quiet{said: errtext.Say("the store is closed"), err: marker}, "the store is closed", ""},
		"a Said operand":             {errtext.Errorf("the search was skipped: %s", errtext.Say("%w", marker)), "the search was skipped: an unexpected error", "*errors.errorString"},
		"a printed unwrap":           {&quiet{said: errtext.Say("the store is closed: %w", marker), err: marker}, "the store is closed: an unexpected error", "*errors.errorString"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := errtext.Line(c.err); got != c.line {
				t.Errorf("Line = %q, want %q", got, c.line)
			}
			if got := errtext.Of(c.err).String(); got != c.line {
				t.Errorf("Of = %q, want %q", got, c.line)
			}
			log, rec := capture.New()
			log.Error("the scan failed", "error", errtext.Line(c.err), "", errtext.Detail(c.err))
			var got []string
			for _, r := range rec.Records() {
				r.Attrs(func(a slog.Attr) bool {
					if a.Key == "error_type" {
						got = append(got, a.Value.String())
					}
					if a.Key == "error" && strings.Contains(a.Value.String(), "*") {
						t.Errorf("error = %q names a Go type", a.Value)
					}
					return true
				})
			}
			if c.kind == "" && len(got) != 0 || c.kind != "" && (len(got) != 1 || got[0] != c.kind) {
				t.Errorf("error_type = %q, want %q", got, c.kind)
			}
		})
	}
}

// TestDetailIsTopLevel holds what a log line carries beside a call's sentence:
// error_type and cause as fields of the line itself, each only when known, and
// none of the error's text.
func TestDetailIsTopLevel(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{Port: 1}, Err: syscall.ECONNREFUSED}
	marker := errors.New("MARKER")
	cases := map[string]struct {
		err  error
		want string
	}{
		"nil":                {nil, ""},
		"own words":          {errtext.New("the store is closed"), ""},
		"a cancel":           {context.Canceled, ""},
		"a refused call":     {&url.Error{Op: "Get", URL: "https://h/MARKER", Err: refused}, `,"cause":"refused"`},
		"in a sentence":      {errtext.Errorf("could not read the library: %w", refused), `,"cause":"refused"`},
		"an untyped error":   {marker, `,"error_type":"*errors.errorString"`},
		"a call and another": {errors.Join(errtext.New("one"), marker, refused), `,"error_type":"*errors.errorString","cause":"refused"`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			var out strings.Builder
			slog.New(slog.NewJSONHandler(&out, nil)).Error("m", "", errtext.Detail(c.err), "n", 1)
			_, got, _ := strings.Cut(strings.TrimSpace(out.String()), `"msg":"m"`)
			if want := c.want + `,"n":1}`; got != want {
				t.Errorf("the line's fields = %s, want %s", got, want)
			}
		})
	}
}

// quiet is a Sentence whose Said need not print the error it unwraps.
type quiet struct {
	err  error
	said errtext.Said
}

func (e *quiet) Error() string      { return e.said.String() }
func (e *quiet) Said() errtext.Said { return e.said }
func (e *quiet) Unwrap() error      { return e.err }
