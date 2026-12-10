package accounts

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"syscall"
	"testing"

	"github.com/cplieger/access"
	"github.com/cplieger/access/account"
	"github.com/cplieger/access/webauthn"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/statedb"
)

// TestAccessWordsNameNoValue: every access error accessWords reads renders
// its fixed words, never the value access's own text quotes.
func TestAccessWordsNameNoValue(t *testing.T) {
	const marker = "MARKERa1b2c3d4"
	for _, s := range sentinelWords {
		t.Run(s.words.String(), func(t *testing.T) {
			got := errtext.Line(accessError(fmt.Errorf("%w: %q", s.err, marker)))
			if got != s.words.String() {
				t.Errorf("Line = %q, want %q", got, s.words)
			}
		})
	}
	t.Run("origins", func(t *testing.T) {
		_, err := webauthn.New(webauthn.RPConfig{ID: "nas.example", Origins: []string{"http://" + marker + ".nas.example"}})
		if got := errtext.Line(accessError(err)); got != "passkey origin 0 is refused (insecure_scheme)" {
			t.Errorf("Line = %q", got)
		}
	})
	t.Run("discovery_status", func(t *testing.T) {
		for status, want := range map[int]string{
			0:   "the OIDC provider's discovery failed",
			503: "the OIDC provider's discovery failed: HTTP 503",
		} {
			if got := errtext.Line(accessError(&access.OIDCDiscoveryError{Status: status})); got != want {
				t.Errorf("Line(status %d) = %q, want %q", status, got, want)
			}
		}
	})
	t.Run("own words in the join", func(t *testing.T) {
		err := fmt.Errorf("%w: %w", access.ErrAuthBackend, errtext.New("statedb: the store is closed"))
		if got := errtext.Line(accessError(err)); got != "the account store failed; statedb: the store is closed" {
			t.Errorf("Line = %q", got)
		}
	})
	t.Run("the store's words in the join", func(t *testing.T) {
		st := openStore(t)
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		closed := st.Accounts().Update(t.Context(), func(account.Tx) error { return nil })
		corrupt := errtext.Wrap(fmt.Errorf("%w: %q", statedb.ErrCorrupt, marker), func(error) (errtext.Said, bool) {
			return errtext.Say("a stored row does not decode"), true
		})
		for err, want := range map[error]string{
			closed:  "the account store failed; the store is closed",
			corrupt: "the account store failed; a stored row does not decode",
		} {
			if got := errtext.Line(accessError(fmt.Errorf("%w: %w", access.ErrAuthBackend, err))); got != want {
				t.Errorf("Line = %q, want %q", got, want)
			}
		}
	})
	t.Run("a transport cause under a sentinel access does not export", func(t *testing.T) {
		refused := &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{Port: 1}, Err: syscall.ECONNREFUSED}
		err := fmt.Errorf("%w: %w", access.ErrOIDCDiscovery, fmt.Errorf("%w: %w", errors.New("discovery: fetch failed"), refused))
		if got := errtext.Line(accessError(err)); got != "the OIDC provider's discovery failed: the connection was refused" {
			t.Errorf("Line = %q", got)
		}
	})
	t.Run("a stalled discovery", func(t *testing.T) {
		err := fmt.Errorf("%w: %w", access.ErrOIDCDiscovery, fmt.Errorf("%w: %w", errors.New("discovery: fetch failed"), context.DeadlineExceeded))
		if got := errtext.Line(accessError(err)); got != "the OIDC provider's discovery failed: timed out" {
			t.Errorf("Line = %q", got)
		}
	})
	t.Run("the error itself", func(t *testing.T) {
		err := fmt.Errorf("%w: %q", access.ErrHTTPSRequired, marker)
		wrapped := accessError(err)
		if _, ok := errors.AsType[errtext.Sentence](wrapped); ok || wrapped.Error() != err.Error() || !errors.Is(wrapped, access.ErrHTTPSRequired) {
			t.Errorf("accessError = %q, want a Wrap: %q, no Sentence, matching ErrHTTPSRequired", wrapped, err)
		}
	})
	t.Run("unknown", func(t *testing.T) {
		if got := errtext.Line(accessError(errors.New(marker))); strings.Contains(got, marker) {
			t.Errorf("Line = %q, holds the error's text", got)
		}
	})
}

// failingUsers fails every user read with err.
type failingUsers struct {
	account.UserStore
	err error
}

func (f failingUsers) UserByUsername(context.Context, string) (*access.User, bool, error) {
	return nil, false, f.err
}

func (f failingUsers) UserCount(context.Context) (int, error) { return 0, f.err }

// TestOutOfBandStoreFailureInWords pins the line of a store failure the
// admin socket's own reads answer: the backend sentinel in its words.
func TestOutOfBandStoreFailureInWords(t *testing.T) {
	s := &Service{users: failingUsers{err: errtext.New("the store is closed")}}
	_, lookupErr := s.lookup(t.Context(), "alice")
	_, setupErr := s.SetupToken(t.Context())
	for name, err := range map[string]error{"lookup": lookupErr, "setup token": setupErr} {
		if got, want := errtext.Line(err), "the account store failed: the store is closed"; got != want || !errors.Is(err, access.ErrAuthBackend) {
			t.Errorf("%s: Line = %q, want %q matching ErrAuthBackend", name, got, want)
		}
	}
}
