package statedb

import (
	"errors"
	"fmt"
	"syscall"
	"testing"

	"github.com/cplieger/bolttable"
	"github.com/cplieger/subflux/internal/errtext"
)

func TestStoreErrorsInOwnWords(t *testing.T) {
	t.Run("a write", func(t *testing.T) {
		s := faultyStore(t, syscall.ENOSPC)
		err := s.write(markFailing(t.Context()), "put cursor", s.db.Update, putCursor(s, "a"))
		if got, want := errtext.Line(err), "the store write did not commit; no space left on device"; got != want {
			t.Errorf("Line = %q, want %q", got, want)
		}
		if got, want := errtext.Line(fmt.Errorf("MARKER: %w", err)), "the store write did not commit: no space left on device"; got != want {
			t.Errorf("Line of a caller's wrap = %q, want %q", got, want)
		}
	})
	t.Run("a corrupt row", func(t *testing.T) {
		_, _, err := parseRootSubject(bolttable.Subject{bolttable.SyntheticPrefix})
		if got, want := errtext.Line(err), "a stored row does not decode: a change subject of 1 bytes"; got != want {
			t.Errorf("Line = %q, want %q", got, want)
		}
		if !errors.Is(err, ErrCorrupt) {
			t.Errorf("%v does not match ErrCorrupt", err)
		}
	})
	t.Run("a read", func(t *testing.T) {
		s := newStore(t)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		_, _, err := s.CredentialDisable(t.Context(), "MARKER")
		if got, want := errtext.Line(err), "statedb: credential disable: the store is closed; *errors.errorString"; got != want {
			t.Errorf("Line = %q, want %q", got, want)
		}
	})
}
