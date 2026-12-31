package statedb

import (
	"context"
	"io"
	"path/filepath"
	"time"

	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/sqlitestore/backup"
	"github.com/cplieger/go/sqlitestore/storecmd"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/status"
)

// backups describes the backups of the store of c. dir is the app's own folder for
// them, which also says where a person has sent them.
func (c Config) backups(dir string, keep int, open func() *sqlitestore.Set) backup.Config {
	each := map[string]backup.Keep{}
	set := c.set()
	for _, f := range set.Files {
		each[f.Name] = backup.Keep{Nightly: keep}
	}
	return backup.Config{
		Store: set, Open: open, App: file, Dir: dir, Keep: each,
		KeyID: func() string { return c.Keys.KeyIDs().Current },
	}
}

// Backups are the store's backups.
type Backups struct {
	b   *backup.Backups
	own string
}

// Backups answers those of s, whose own folder is dir, and which keep the keep newest
// nightly ones.
func (s *Store) Backups(dir string, keep int) (*Backups, error) {
	b, err := backup.New(s.config.backups(dir, keep, func() *sqlitestore.Set { return s.set }))
	if err != nil {
		return nil, errtext.Errorf("could not set up the backups: %w", said(err))
	}
	return &Backups{b: b, own: dir}, nil
}

// Place sends the backups to dir, "" for their own folder. Another one has to be
// there, so that a share that is not mounted is not taken for it.
func (b *Backups) Place(ctx context.Context, dir string) error {
	if dir == "" {
		dir = b.own
	}
	if at, _ := b.b.List(ctx); filepath.Clean(dir) == filepath.Clean(at.Dir) {
		return nil
	}
	if err := b.b.MoveTo(ctx, dir); err != nil {
		return errtext.Errorf("could not send the backups to their folder: %w", said(err))
	}
	return nil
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

var standings = map[string]string{
	backup.CondFolderGone: status.StateFolderGone, backup.CondFailed: status.StateFailed, backup.CondLate: status.StateLate, backup.CondOldStay: status.StateOldStay,
}

// Standing is when the newest good backup was made, zero for never, and which state
// of the condition backup holds, "" for none. It reads no disk.
func (b *Backups) Standing(now time.Time) (last time.Time, wrong string) {
	st := b.b.State(now)
	if len(st.Conditions) > 0 { // the first says most
		wrong = standings[st.Conditions[0]]
	}
	return st.Files[file].LastGood, wrong
}

// Command runs what a person asks of the store of c while subflux is stopped: check
// it, make a backup, or bring one back. dir is the backups' own folder.
func Command(ctx context.Context, c Config, dir string, args []string, out, errs io.Writer) int {
	return storecmd.Run(ctx, c.backups(dir, 0, nil), args, out, errs)
}
