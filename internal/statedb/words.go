package statedb

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/sqlitestore/backup"
	"github.com/cplieger/subflux/internal/errtext"
)

var (
	// ErrLocked says that another process has the store open.
	ErrLocked = sqlitestore.ErrLocked
	// ErrCommit is matched by every save the store or the disk failed, such as on a
	// full one. Nothing of it is stored, or nobody knows ([Store.Stopped]).
	ErrCommit = errtext.New("the state store did not save")
	// ErrCorrupt is matched by every error of a row that does not decode.
	ErrCorrupt = errtext.New("a stored row does not decode")
)

func corrupt(what string, err error) error {
	return errtext.Errorf("%w: %s: %w", ErrCorrupt, errtext.Own(what), err)
}

// words are what a person reads for the library's errors.
var words = []struct {
	err  error
	said errtext.Said
}{
	{backup.ErrFolderGone, errtext.Say("the folder for the backups is not there")},
	{sqlitestore.ErrLocked, errtext.Say("another program has the database open")},
	{sqlitestore.ErrNotMounted, errtext.Say("the data folder is not mounted")},
	{sqlitestore.ErrNetworkFolder, errtext.Say("the database lies on a network share, where it cannot work: move its folder to a local disk")},
	{sqlitestore.ErrLogAlone, errtext.Say("the database's file is missing, and its newest saves are still beside it")},
	{sqlitestore.ErrMissing, errtext.Say("the database's file is missing")},
	{sqlitestore.ErrLost, errtext.Say("the databases are gone, though subflux ran here before")},
	{sqlitestore.ErrGone, errtext.Say("the data folder is not in its place, so nothing can be saved")},
	{sqlitestore.ErrExists, errtext.Say("there is a database already")},
	{sqlitestore.ErrCopied, errtext.Say("the database was copied or moved while subflux ran")},
	{sqlitestore.ErrLogMissing, errtext.Say("the newest saves are missing beside the database")},
	{sqlitestore.ErrDamaged, errtext.Say("the database is damaged")},
	{sqlitestore.ErrNewer, errtext.Say("a newer version of subflux wrote the database")},
	{sqlitestore.ErrOlder, errtext.Say("an older version of subflux wrote the earlier database")},
	{sqlitestore.ErrEdited, errtext.Say("another build of subflux wrote the database")},
	{sqlitestore.ErrRule, errtext.Say("what the database holds breaks a rule of this version")},
	{sqlitestore.ErrNoRoom, errtext.Say("the disk has no room for a copy of the database")},
	{sqlitestore.ErrNothingBefore, errtext.Say("there is no earlier database")},
	{sqlitestore.ErrToday, errtext.Say("the database of today cannot be read")},
	{sqlitestore.ErrOther, errtext.Say("this is a backup of another file")},
	{sqlitestore.ErrForeign, errtext.Say("somebody has changed this backup, so nothing of it is taken")},
	{sqlitestore.ErrSilent, errtext.Say("the folder for the backups does not answer")},
	{sqlitestore.ErrClosed, errtext.Say("the database is closed")},
	{sqlitestore.ErrBusy, errtext.Say("the database is busy")},
	{sqlitestore.ErrFull, errtext.Say("the disk is full")},
	{sqlitestore.ErrDisk, errtext.Say("the disk refuses to save, as one that is read-only or failing")},
	{sqlitestore.ErrUnknown, errtext.Say("nobody knows whether the database stored this")},
}

func said(err error) error {
	return errtext.Wrap(err, func(err error) (errtext.Said, bool) {
		for _, w := range words {
			if errors.Is(err, w.err) {
				return w.said, true
			}
		}
		return errtext.Said{}, false
	})
}

// storeDB is the library's database with subflux's words for its errors.
type storeDB struct{ *sqlitestore.DB }

func (d storeDB) Read(ctx context.Context, do func(context.Context, *sqlitestore.Tx) error) error {
	return said(d.DB.Read(ctx, do))
}

func (d storeDB) Save(ctx context.Context, do func(context.Context, *sqlitestore.Tx) error) error {
	return said(d.DB.Save(ctx, do))
}

func (d storeDB) Check(ctx context.Context) ([]string, error) {
	found, err := d.DB.Check(ctx)
	return found, said(err)
}

// Conditions are what is wrong with both databases, those that did not open among them.
// unasked are the codes of which nobody can tell now, and err says why.
func (s *Store) Conditions(ctx context.Context) (all []health.Condition, unasked []string, err error) {
	all, unasked, err = s.set.Conditions(ctx)
	return all, unasked, said(err)
}

// unopened is err, the error of databases that do not open, with what is wrong with each.
type unopened struct {
	err   error
	wrong []health.Condition
}

func (e *unopened) Error() string      { return e.Said().String() }
func (e *unopened) Unwrap() error      { return e.err }
func (e *unopened) Said() errtext.Said { return errtext.Say("%w", e.err) }

// refused is err with what is wrong with each file of set that did not open.
func refused(ctx context.Context, set *sqlitestore.Set, err error) error {
	all, _, _ := set.Conditions(ctx)
	return &unopened{err: err, wrong: slices.DeleteFunc(all, func(c health.Condition) bool { return c.Code != sqlitestore.CondUnreadable })}
}

// Wrong are the conditions of the databases that err, of Open or Accounts, says do not open,
// of both where it does not say which.
func Wrong(err error) (wrong []health.Condition) {
	if e, ok := errors.AsType[*unopened](err); ok {
		return e.wrong
	}
	for _, name := range Files() {
		wrong = append(wrong, sqlitestore.Unreadable(name, time.Now(), err))
	}
	return wrong
}

func (d storeDB) State(ctx context.Context) (sqlitestore.State, error) {
	st, err := d.DB.State(ctx)
	return st, said(err)
}
