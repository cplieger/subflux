package settingscalls

import (
	"context"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/go/storewire/backupapi"
	"github.com/cplieger/go/storewire/settingsapi"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/wirespec"
)

// Backups is what stands behind the calls over the backups.
type Backups struct {
	Of      *statedb.Backups
	Section *settings.Section[backupapi.Settings]
	Who     func(ctx context.Context) string
	// Restart ends subflux in order, for whoever starts it again.
	Restart func()
	// Cut says what a restart cuts off now, "" for nothing.
	Cut func(ctx context.Context) (string, error)
	// Zone is the time zone that the hour of the nightly backup is in.
	Zone func() *time.Location
	// Place is the folder below which a person chooses another one for the backups.
	Place string
}

// backAccess is who may bring a backup back: it replaces everything people have made.
func backAccess() httpwire.Access {
	a := wirespec.Admin
	a.RecentAuth = httpwire.RecentFullSignIn
	return a
}

var errBackupsRow = errtext.New("the settings of the backups are of an unknown form")

// backupsRow is the calls over the settings of the backups. Whoever may bring one back
// changes when they are made and how many stay, as with their folder.
func backupsRow(calls *backupapi.Calls) (settingsapi.Row, error) {
	row, ok := calls.Row().(*settingsapi.Section[backupapi.Settings, settingsapi.NoSecrets])
	if !ok {
		return nil, errBackupsRow
	}
	row.SaveAccess = backAccess()
	row.ReadRight = row.SaveAccess.Scope
	return row, nil
}

// NewBackups builds the calls over the backups.
func NewBackups(b *Backups) (*backupapi.Calls, error) {
	see, back := wirespec.Right(access.RightSettings), backAccess()
	return b.Of.Calls(&backupapi.Config{
		Section: b.Section, Who: b.Who, Restart: b.Restart, RestartNote: b.Cut, Place: b.Place, Zone: b.Zone, Read: see, Make: see, Settings: back, Restore: back,
		Changes: wirespec.ListBackups,
	})
}
