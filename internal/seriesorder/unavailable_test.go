package seriesorder

import (
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"github.com/cplieger/subflux/internal/errtext"
)

// TestUnavailableErrorType holds error_type to the error the line printed:
// a hung fetch reads as the service's errHung, so the untyped fetch error beside it, which
// the error only unwraps, never reaches the attribute.
func TestUnavailableErrorType(t *testing.T) {
	marker := errors.New("MARKER")
	s := New(skyReader{}, nil, nil)
	errHung := s.errHung
	hung := s.unavailable(nil, nil, fmt.Errorf("%w: %w", errHung, marker))
	if got, want := errtext.Line(hung), errtext.Line(errHung); got != want {
		t.Errorf("Line = %q, want errHung's %q", got, want)
	}
	if got := errtext.Detail(hung); !got.Equal(errtext.Detail(errHung)) {
		t.Errorf("Detail = %v, want errHung's %v, not the fetch error's", got, errtext.Detail(errHung))
	}
	failed := s.unavailable(nil, nil, marker)
	if got, want := errtext.Detail(failed), slog.GroupValue(slog.String("error_type", "*errors.errorString")); !got.Equal(want) {
		t.Errorf("Detail of a printed fetch error = %v, want %v", got, want)
	}
}
