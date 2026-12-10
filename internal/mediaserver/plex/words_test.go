package plex

import (
	"context"
	"fmt"
	"testing"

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
