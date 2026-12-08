package accounts

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/cplieger/access"
	"github.com/cplieger/access/webauthn"
	"github.com/cplieger/subflux/internal/errtext"
)

// TestAccessWordsNameNoValue: every access error accessError reads renders
// its fixed words, never the value access's own text quotes.
func TestAccessWordsNameNoValue(t *testing.T) {
	const marker = "MARKERa1b2c3d4"
	for _, s := range sentinelWords {
		t.Run(s.words, func(t *testing.T) {
			got := errtext.Line(accessError{fmt.Errorf("%w: %q", s.err, marker)})
			if got != s.words {
				t.Errorf("Line = %q, want %q", got, s.words)
			}
		})
	}
	t.Run("origins", func(t *testing.T) {
		_, err := webauthn.New(webauthn.RPConfig{ID: "nas.example", Origins: []string{"http://" + marker + ".nas.example"}})
		if got := errtext.Line(accessError{err}); got != "passkey origin 0 is refused (insecure_scheme)" {
			t.Errorf("Line = %q", got)
		}
	})
	t.Run("own_sentence_first", func(t *testing.T) {
		err := fmt.Errorf("%w: %w", access.ErrAuthBackend, errtext.New("statedb: the store is closed"))
		if got := errtext.Line(accessError{err}); got != "statedb: the store is closed" {
			t.Errorf("Line = %q", got)
		}
	})
	t.Run("unknown", func(t *testing.T) {
		if got := errtext.Line(accessError{errors.New(marker)}); strings.Contains(got, marker) {
			t.Errorf("Line = %q, holds the error's text", got)
		}
	})
}
