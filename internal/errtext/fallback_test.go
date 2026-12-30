package errtext_test

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"strings"
	"syscall"
	"testing"

	"github.com/cplieger/go/core/slogx/capture"
	"github.com/cplieger/subflux/internal/errtext"
)

// TestTypeFallback holds an error with no words to fixed words in its line,
// with its Go type only in the log attribute Type gives.
func TestTypeFallback(t *testing.T) {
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
			log.Error("the scan failed", "error", errtext.Line(c.err), "error_type", errtext.Type(c.err))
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

// quiet is a Sentence whose Said need not print the error it unwraps.
type quiet struct {
	err  error
	said errtext.Said
}

func (e *quiet) Error() string      { return e.said.String() }
func (e *quiet) Said() errtext.Said { return e.said }
func (e *quiet) Unwrap() error      { return e.err }
