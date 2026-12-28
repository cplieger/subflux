package settingscalls

import (
	"context"
	"errors"
	"testing"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/storewire/settingsapi"
	"github.com/cplieger/subflux/internal/accounts"
)

// TestOnlyAnOwner: whoever is no owner changes nothing of how people sign in, whatever
// else is wrong with what they send.
func TestOnlyAnOwner(t *testing.T) {
	c := &Config{Caller: func(context.Context) Caller { return Caller{Name: "ada"} }}
	f := &settingsapi.Findings{}
	for name, err := range map[string]error{
		"single sign-on without its secret": c.singleSignOn(t.Context(), nil, f, nil, accounts.SingleSignOn{Enabled: true}),
		"single sign-on":                    c.singleSignOn(t.Context(), nil, f, nil, accounts.SingleSignOn{}),
		"how subflux is reached":            c.reach(t.Context(), nil, f, nil, accounts.Reach{}),
	} {
		if e, ok := errors.AsType[*httpwire.Error](err); !ok || e.Code != codeOwnerRequired {
			t.Errorf("%s: %v, want %s", name, err, codeOwnerRequired)
		}
	}
}
