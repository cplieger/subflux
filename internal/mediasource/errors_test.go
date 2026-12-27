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
		err := error(&SourceError{Source: "sonarr", Op: "Items", Cause: Unreachable, Err: httpclient.NewStatusError(503, 0)})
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
		"every field":  {&SourceError{Source: "sonarr-4k", Op: "Root", Cause: NotFound, Err: errtext.New("HTTP 404")}, "source sonarr-4k does not answer at this address (a 404, or a web page): check the address in its settings: HTTP 404"},
		"no source":    {&SourceError{Op: "Ping", Cause: Unauthorized}, "a media source refused subflux's credentials"},
		"cause alone":  {&SourceError{Cause: Expired}, "a media source no longer serves the change position subflux holds"},
		"no cause set": {&SourceError{Source: "radarr", Err: context.Canceled}, "source radarr cannot be reached: canceled"},
		"untyped wrap": {&SourceError{Source: "sonarr", Op: "Items", Cause: Unreachable, Err: fmt.Errorf("HTTP 500: %s", "MARKER")}, "source sonarr cannot be reached: an unexpected error"},
		"untyped text": {&SourceError{Source: "sonarr", Cause: Protocol, Err: errors.New("MARKER")}, "source sonarr answered something subflux cannot read: an unexpected error"},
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
	err := &OrderUnavailableError{Err: fmt.Errorf("MARKER: %w", ErrOrderUnavailable)}
	if got, want := err.Error(), "the episode order of a root cannot be read now: order unavailable"; got != want {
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
		Shrunk:        "shrunk",
		0:             "cause(0)",
		Shrunk + 1:    "cause(9)",
	}
	for c, s := range want {
		if got := c.String(); got != s {
			t.Errorf("Cause(%d).String() = %q; want %q", uint8(c), got, s)
		}
	}
}

func TestCauseWords(t *testing.T) {
	const fallback = "cannot be reached"
	for c := Unauthorized; c <= Shrunk; c++ {
		if got := causeWords(c); got == "" || got == fallback {
			t.Errorf("Cause %s has no words of its own: %q", c, got)
		}
	}
	for _, c := range []Cause{0, Unreachable, Shrunk + 1} {
		if got := causeWords(c); got != fallback {
			t.Errorf("causeWords(Cause(%d)) = %q; want %q", uint8(c), got, fallback)
		}
	}
}
