package statedb

import (
	"errors"
	"testing"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/httpwire/httpwiretest"
	"github.com/cplieger/subflux/internal/language"
)

func TestCodesCoverFailureTable(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "sonarr")
	arms := []struct {
		call func() error
		name string
		want string
	}{
		{func() error {
			return s.SetLock(t.Context(), 9999, mustTag(t, "en"), language.Standard, true)
		}, "SetLock with nothing to lock", "not_lockable"},
	}
	for _, arm := range arms {
		t.Run(arm.name, func(t *testing.T) {
			if got := codeOf(arm.call(), Owner); got != arm.want {
				t.Errorf("code %q, want %q", got, arm.want)
			}
		})
	}
}

func TestOwnerSentinels(t *testing.T) {
	t.Parallel()
	httpwiretest.Sentinels(t, Owner)
}

// codeOf is the code of the first entry of owners' Codes that err matches by
// errors.Is, "" when none does: the lookup httpwire's answer mapping makes.
func codeOf(err error, owners ...*httpwire.Owner) string {
	for _, o := range owners {
		for _, c := range o.Codes {
			if errors.Is(err, c.Err) {
				return string(c.Code)
			}
		}
	}
	return ""
}
