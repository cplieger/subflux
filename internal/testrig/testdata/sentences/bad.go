// Package sentences breaks each of TestSentenceOperands' rules once, for
// TestSentenceChecker; ok lists what the rules admit.
package sentences

import (
	"errors"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
)

func bad(s string, b []byte, d time.Duration) []any {
	return []any{errtext.New(s),
		errtext.Errorf(s),
		errtext.Errorf("%s", s),
		errtext.Errorf("%s", b),
		errtext.Errorf("%v", d),
		errtext.Say("%s", s),
		errtext.Errorf,
	}
}

func ok(n int, err error) []any {
	const name = "a constant"
	return []any{
		errtext.New("text"),
		errtext.Errorf("%s %d %t: %w, %s, %s", name, n, n > 0, err, errtext.Own("id"), errtext.Say("said")),
		errors.New("not errtext"),
	}
}
