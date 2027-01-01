package settingscalls

import (
	"context"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/go/storewire/backupapi"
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

// backAccess is who may bring a backup back, delete one and keep fewer: that replaces or
// removes what people have made.
func backAccess() httpwire.Access {
	a := wirespec.Admin
	a.RecentAuth = httpwire.RecentFullSignIn
	return a
}

// NewBackups builds the calls over the backups.
func NewBackups(b *Backups) (*backupapi.Calls, error) {
	all := wirespec.Right(access.RightSettings)
	return b.Of.Calls(&backupapi.Config{
		Section: b.Section, Who: b.Who, Restart: b.Restart, RestartNote: b.Cut, Place: b.Place, Zone: b.Zone, Read: all, Make: all, Settings: all, Restore: backAccess(),
		Changes: wirespec.ListBackups,
	})
}
