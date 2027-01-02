package statedb

import (
	"context"
	"io"
	"sync/atomic"
	"time"

	"github.com/cplieger/go/core/filesafe"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/measure/v3"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/sqlitestore/backup"
	"github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/go/sqlitestore/storecmd"
	"github.com/cplieger/go/storewire/backupapi"
	"github.com/cplieger/subflux/internal/errtext"
)

// backups describes the backups of the store of c. dir is the app's own folder for
// them, which also says where a person has sent them.
func (c Config) backups(dir string, open func() *sqlitestore.Set) backup.Config {
	of := backup.Config{
		Store: c.set(), Open: open, App: file, Dir: dir, KeepAll: c.KeepAll, KeyGone: c.KeyGone,
		KeyID: func() string { return c.Keys.KeyIDs().Current },
	}
	if c.Chosen != nil && c.SignIn != nil {
		of.Settings = map[string]*settings.Settings{file: c.Chosen, accountsFile: c.SignIn}
	}
	return of
}

// Backups are the store's backups.
type Backups struct {
	b *backup.Backups
	c backup.Config
	// calls tell the open pages, once there are any.
	calls atomic.Pointer[backupapi.Calls]
}

// Backups answers those of the store of c. dir is the app's own folder for them.
// open answers the store, nil before it is open.
func (c Config) Backups(dir string, open func() *Store) (*Backups, error) {
	of := c.backups(dir, func() *sqlitestore.Set {
		if s := open(); s != nil {
			return s.set
		}
		return nil
	})
	out := &Backups{}
	of.Changed = func() {
		if calls := out.calls.Load(); calls != nil {
			calls.Changed()
		}
	}
	var err error
	if out.b, err = backup.New(of); err != nil {
		return nil, errtext.Errorf("could not set up the backups: %w", said(err))
	}
	out.c = of
	return out, nil
}

// CarryOut brings back what a person has asked for while subflux ran. It comes before
// the store is opened, which then opens whatever came of it: the log and the calls
// say that.
func (b *Backups) CarryOut(ctx context.Context) { _ = b.b.CarryOut(ctx) }

// Calls are the calls over b, with what c says of the caller and of subflux.
func (b *Backups) Calls(c *backupapi.Config) (*backupapi.Calls, error) {
	c.Backups, c.Open, c.Store, c.Dir, c.SettingsFile = b.b, b.c.Open, b.c.Store, b.c.Dir, file
	c.Counts = map[string]backupapi.Table{
		"titles": {File: file, Table: "titles"}, "subtitles": {File: file, Table: "subtitles"}, "locks": {File: file, Table: "locks"},
		"people": {File: accountsFile, Table: "access_users"},
	}
	calls, err := backupapi.New(*c)
	if err != nil {
		return nil, errtext.Errorf("could not build the calls over the backups: %w", err)
	}
	b.calls.Store(calls)
	return calls, nil
}

// Due is when the next nightly backup is to be made, at hour in the zone of now. It
// reads the folder.
func (b *Backups) Due(ctx context.Context, now time.Time, hour int) time.Time {
	return b.b.Next(ctx, now, hour)
}

// Make makes a nightly backup.
func (b *Backups) Make(ctx context.Context) error {
	if _, err := b.b.Run(ctx, backup.Nightly, ""); err != nil {
		return errtext.Errorf("could not copy the state store: %w", said(err))
	}
	return nil
}

// Conditions are what is wrong with the backups now. It reads no disk.
func (b *Backups) Conditions(now time.Time) []health.Condition { return b.b.State(now).Conditions }

// Reach is who else can read the folder of the backups, nil for nobody.
func (b *Backups) Reach() *filesafe.Reach { return b.b.State(time.Now()).Reach }

// Metrics are the figures of the backups.
func (b *Backups) Metrics() *measure.Collector { return b.b.Metrics() }

// Command runs what a person asks of the store of c while subflux is stopped: check
// it, make a backup, or bring one back. dir is the backups' own folder.
func Command(ctx context.Context, c Config, dir string, args []string, out, errs io.Writer) int {
	return storecmd.Run(ctx, c.backups(dir, nil), args, out, errs)
}
