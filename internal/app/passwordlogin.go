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

// EnablePasswordLogin reads the settings in force, not the disk. It writes
// nothing for an Unconfigured snapshot, the accepted defaults of a start with
// no config.yaml, where password sign-in is on, or for one holding no
// document (a file that is not one mapping, or defaults the store refused),
// answering that snapshot's field errors; otherwise it answers the Save's,
// whose disk check refuses a file edited since.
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
