package search

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/providercalls"
)

// TestAnswerCauseIsErrtext: an error outside Failure, Skipped and Backoff
// fails the answer with its errtext line as Cause, so an untyped error's
// text never reaches the manual-search answer and the funnel's own
// refusals keep their words.
func TestAnswerCauseIsErrtext(t *testing.T) {
	budget := time.Now().Add(time.Minute)
	a := answerOf(context.Background(), budget, "p", 0, fmt.Errorf("wrapped: %w", errors.New("MARKER")))
	if a.Answer != Failed || a.Cause == "" || strings.Contains(a.Cause, "MARKER") {
		t.Errorf("answer %+v, want Failed with a cause naming no error text", a)
	}
	a = answerOf(context.Background(), budget, "p", 0, providercalls.ErrReleased)
	if a.Answer != Failed || a.Cause != providercalls.ErrReleased.Error() {
		t.Errorf("answer %+v, want Failed with the funnel's own refusal", a)
	}
}
