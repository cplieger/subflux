package settingscalls

import (
	"context"
	"errors"
	"testing"

	"github.com/cplieger/access"
	"github.com/cplieger/access/account"
	"github.com/cplieger/go/core/sealed"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/storewire/settingsapi"
	"github.com/cplieger/subflux/internal/accounts"
)

// noOwner finds an owner no more; its other methods are nil and panic.
type noOwner struct {
	Judge
	err error
}

func (n noOwner) RequireOwner(context.Context, *sqlitestore.Tx, access.Principal) error { return n.err }

// TestOnlyAnOwner: each save of how people sign in asks again who sends it, before it
// looks at anything else.
func TestOnlyAnOwner(t *testing.T) {
	signIn, err := accounts.NewSettings(sealed.NewEphemeral())
	if err != nil {
		t.Fatal(err)
	}
	broken := errors.New("the disk is gone")
	for name, c := range map[string]struct {
		err  error
		want string
	}{
		"no owner any more": {&account.RightError{Right: access.RightOwner}, string(access.CodeRightRequired)},
		"signed out":        {access.ErrRecentAuthRequired, string(access.CodeRecentAuthRequired)},
		"no answer":         {broken, ""},
	} {
		cfg := &Config{SignIn: signIn, Judge: noOwner{err: c.err}}
		tx, f := &sqlitestore.Tx{}, &settingsapi.Findings{}
		for section, err := range map[string]error{
			"how long":      cfg.signIn(t.Context(), tx, f, nil, accounts.SignIn{}),
			"login service": cfg.singleSignOn(t.Context(), tx, f, nil, accounts.SingleSignOn{Enabled: true}),
			"address":       cfg.reach(t.Context(), tx, f, nil, accounts.Reach{}),
		} {
			e, coded := errors.AsType[*httpwire.Error](err)
			if coded && string(e.Code) != c.want || !coded && (c.want != "" || !errors.Is(err, broken)) {
				t.Errorf("%s, %s: %v, want %q", name, section, err, c.want)
			}
		}
	}
}
