package plex

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/plexapi/v3"
	"github.com/cplieger/subflux/internal/errtext"
)

func TestPlexErrorWords(t *testing.T) {
	status := &plexapi.StatusError{Code: 503, Status: "503 MARKER", Method: "GET", Path: "/MARKER"}
	cases := map[string]struct {
		err  error
		want string
	}{
		"a status":         {plexError(status), "HTTP 503"},
		"a cap":            {plexError(&plexapi.ResponseTooLargeError{Path: "/MARKER", Limit: 2048}), "the answer is over its 2048-byte limit"},
		"a not found":      {plexError(fmt.Errorf("MARKER: %w", plexapi.ErrNotFound)), "not found"},
		"no plexapi fact":  {plexError(fmt.Errorf("MARKER: %w", context.Canceled)), "canceled"},
		"under a sentence": {errtext.Errorf("reading item %s: %w", errtext.Numeric("7"), plexError(status)), "reading item 7: HTTP 503"},
		"not wrapped":      {status, "*plexapi.StatusError"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := errtext.Line(c.err); got != c.want {
				t.Errorf("Line = %q, want %q", got, c.want)
			}
		})
	}
}

// TestPlexCallsInOwnWords: each plexapi call the adapter makes, failing with
// a 503 after the calls before it succeeded, names the status in its Line.
func TestPlexCallsInOwnWords(t *testing.T) {
	calls := map[string]struct {
		fails func(r *http.Request) bool
		call  func(t *testing.T, a *adapter) error
	}{
		"the section list": {
			func(r *http.Request) bool { return r.URL.Path == "/library/sections" },
			func(t *testing.T, a *adapter) error { _, err := a.walk(t.Context()); return err },
		},
		"a section walk": {
			func(r *http.Request) bool { return strings.HasSuffix(r.URL.Path, "/all") },
			func(t *testing.T, a *adapter) error { _, err := a.walk(t.Context()); return err },
		},
		"an item read": {
			func(r *http.Request) bool {
				return r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/library/metadata/")
			},
			func(t *testing.T, a *adapter) error { _, err := a.confirm(t.Context(), "101", showPath); return err },
		},
		"a refresh": {
			func(r *http.Request) bool { return r.Method == http.MethodPut },
			func(t *testing.T, a *adapter) error { return a.Refresh(t.Context(), showPath) },
		},
		"a merge": {
			func(r *http.Request) bool { return strings.HasSuffix(r.URL.Path, "/all") },
			func(t *testing.T, a *adapter) error { time.Sleep(deltaReuse); return a.merge(t.Context()) },
		},
	}
	for name, c := range calls {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakePlex()
				f.addSection("2", "show")
				now := time.Now().Unix()
				f.put("2", row("101", "episode", now-3600, now-3600, showPath))
				a := inProcess(t, f)
				if keys, err := locate(t, a, showPath, time.Minute); err != nil || len(keys) != 1 {
					t.Fatalf("locate = %v %v, want the one key", keys, err)
				}
				f.hook = func(r *http.Request) int {
					if c.fails(r) {
						return http.StatusServiceUnavailable
					}
					return 0
				}
				if line := errtext.Line(c.call(t, a)); !strings.Contains(line, "HTTP 503") {
					t.Errorf("Line = %q, want it to name HTTP 503", line)
				}
			})
		})
	}
}
