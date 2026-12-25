package app

import (
	"context"

	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/adminsock"
	"github.com/cplieger/subflux/internal/settings"
)

// passwordLogin is the admin socket's enable-password-login: a Save of the
// settings in force with auth.password_login set true.
type passwordLogin struct{ svc *settings.Service }

// EnablePasswordLogin saves the live document, not the disk's, with
// auth.password_login set true. An Unconfigured snapshot answers AlreadyOn
// and one with no document its own field errors, each writing nothing;
// otherwise it answers Save's field errors and error.
func (p passwordLogin) EnablePasswordLogin(ctx context.Context) (adminsock.PasswordLogin, error) {
	snap := p.svc.Snapshot()
	if snap.Mode() == settings.Unconfigured {
		return adminsock.PasswordLogin{AlreadyOn: true}, nil
	}
	doc := snap.Document()
	if doc == nil {
		fields, _ := snap.Failure()
		return adminsock.PasswordLogin{Fields: fields}, nil
	}
	_, fields, err := p.svc.Save(ctx, accounts.WithPasswordLogin(doc), snap.Revision())
	return adminsock.PasswordLogin{Fields: fields}, err
}
