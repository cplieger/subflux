package seriesorder

import (
	"errors"
	"fmt"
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
	if got := errtext.Type(hung); got.Kind() != errtext.Type(errHung).Kind() || got.String() != errtext.Type(errHung).String() {
		t.Errorf("Type = %q, want errHung's %q, not the fetch error's", got, errtext.Type(errHung))
	}
	failed := s.unavailable(nil, nil, marker)
	if got := errtext.Type(failed).String(); got != "*errors.errorString" {
		t.Errorf("Type of a printed fetch error = %q, want *errors.errorString", got)
	}
}
