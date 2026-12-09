package mediasource

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/subflux/internal/errtext"
)

func TestSourceErrorUnwraps(t *testing.T) {
	t.Run("errors.Is sees the deadline", func(t *testing.T) {
		err := error(&SourceError{Source: "sonarr", Op: "Items", Cause: Unreachable, Err: context.DeadlineExceeded})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("errors.Is(%v, DeadlineExceeded) = false", err)
		}
	})
	t.Run("httpclient.IsTransient sees a wrapped 503", func(t *testing.T) {
		err := error(&SourceError{Source: "sonarr", Op: "Items", Cause: Unreachable, Err: &httpclient.StatusError{Code: 503}})
		if !httpclient.IsTransient(err) {
			t.Errorf("httpclient.IsTransient(%v) = false", err)
		}
	})
}

func TestSourceErrorText(t *testing.T) {
	cases := map[string]struct {
		err  *SourceError
		want string
	}{
		"every field":  {&SourceError{Source: "sonarr-4k", Op: "Root", Cause: NotFound, Err: errtext.New("HTTP 404")}, "source sonarr-4k Root: not_found: HTTP 404"},
		"no source":    {&SourceError{Op: "Ping", Cause: Unauthorized}, "source Ping: unauthorized"},
		"cause alone":  {&SourceError{Cause: Expired}, "source: expired"},
		"no cause set": {&SourceError{Source: "radarr", Err: context.Canceled}, "source radarr: cause(0): canceled"},
		"untyped wrap": {&SourceError{Source: "sonarr", Op: "Items", Cause: Unreachable, Err: fmt.Errorf("HTTP 500: %s", "MARKER")}, "source sonarr Items: unreachable: *errors.errorString"},
		"untyped text": {&SourceError{Source: "sonarr", Cause: Protocol, Err: errors.New("MARKER")}, "source sonarr: protocol: *errors.errorString"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := c.err.Error(); got != c.want {
				t.Errorf("Error() = %q; want %q", got, c.want)
			}
		})
	}
}

func TestOrderUnavailableErrorText(t *testing.T) {
	err := &OrderUnavailableError{Root: "7", Err: fmt.Errorf("MARKER: %w", ErrOrderUnavailable)}
	if got, want := err.Error(), "the episode order of root 7 cannot be read now: order unavailable"; got != want {
		t.Errorf("Error() = %q; want %q", got, want)
	}
}

func TestCauseString(t *testing.T) {
	want := map[Cause]string{
		Unreachable:   "unreachable",
		Unauthorized:  "unauthorized",
		NotFound:      "not_found",
		Protocol:      "protocol",
		Unsupported:   "unsupported",
		UnknownSource: "unknown_source",
		Expired:       "expired",
		0:             "cause(0)",
		Expired + 1:   "cause(8)",
	}
	for c, s := range want {
		if got := c.String(); got != s {
			t.Errorf("Cause(%d).String() = %q; want %q", uint8(c), got, s)
		}
	}
}
