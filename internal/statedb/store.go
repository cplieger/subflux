// Package statedb keeps what subflux knows and what people made, in one SQLite
// file. No other package holds SQL.
package statedb

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cplieger/go/core/sealed"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/go/storewire"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/status"
)

//go:embed tables.sql
var tables string

// The databases' names in the live folder.
const (
	file         = "subflux"
	accountsFile = "accounts"
)

// part is the app's tables. Those of NoBackup are seen on a disk or asked of a
// catalogue again.
func part() sqlitestore.Part {
	return sqlitestore.Part{
		Name: "app", Steps: []sqlitestore.Step{{SQL: tables}},
		NoBackup: []string{"looks", "beside", "orders", "missing", "refusals", "queue", "resync_files", "refused_keys", "untold", "paused"},
		Secret:   []string{"sources.api_key", "media_servers.api_key"},
		Sealed:   []string{"sources.api_key", "media_servers.api_key"},
		Restored: earlier, WentBack: earlier,
	}
}

// Store is subflux's data.
type Store struct {
	set    *sqlitestore.Set
	config Config
	db     storeDB
	now    func() time.Time
	// there reports whether a file is at a path, or may be.
	there func(ctx context.Context, path string) bool
	// version is subflux's.
	version string
	made    bool // by this start
	// broken is why the library cannot be read, and found its files then.
	broken error
	found  []fs.FileInfo
	// reads are the reads under way; mu guards them and what they have seen.
	reads map[*Read]bool
	// rules are in force once the first Rules has answered.
	rules atomic.Pointer[rules]
	mu    sync.Mutex
	// ready is WorkReady's one wake.
	ready chan struct{}
}

// Config is where the store lies and which version of subflux opens it. Answer
// words a job as the answer of the call that starts it, which the store keeps
// for that call sent again; nil where no call reaches the store. Keys seal the
// keys of the sources and media servers. Settings are the tables of the
// settings, which lie beside them. Accounts are those of the people who sign
// in, in a file of their own; without any there is no such file. Kept says that a
// store was there before, so none is made when it is missing now. Signs are files
// that only a store that was there leaves behind, beside its backups.
type Config struct {
	Answer       func(*status.Job) any
	Keys         *sealed.Sealer
	Dir, Version string
	Settings     []sqlitestore.Part
	Accounts     []sqlitestore.Part
	// Chosen and SignIn are what people set in the library's and in the accounts' file,
	// which a restore on the command line shows at its end.
	Chosen, SignIn *settings.Settings
	// KeepAll reports that nobody can sign in, so that no backup goes, nil for never.
	KeepAll func() bool
	// KeyGone reports that the running subflux alone still has its key, which a start would
	// lose, nil for never.
	KeyGone func() bool
	Signs   []string
	Kept    bool
}

func (c Config) set() sqlitestore.Config {
	files := []sqlitestore.File{{Name: file, Parts: append([]sqlitestore.Part{part(), storewire.Part()}, c.Settings...)}}
	if len(c.Accounts) > 0 {
		files = append(files, sqlitestore.File{Name: accountsFile, Parts: c.Accounts})
	}
	return sqlitestore.Config{Dir: c.Dir, Version: c.Version, Files: files, Signs: c.Signs}
}

// Open opens the store, and makes it where nothing of one is there or was.
func Open(ctx context.Context, c Config) (*Store, error) {
	set, err := sqlitestore.Open(ctx, c.set())
	made := errors.Is(err, sqlitestore.ErrMissing) && !c.Kept
	if made {
		set, err = sqlitestore.CreateAnew(ctx, c.set()) // the first setup offers the backups
	}
	if err != nil {
		return nil, errtext.Errorf("could not open the state store: %w", said(err))
	}
	db, err := set.DB(file)
	if err != nil {
		_, beside := set.DB(accountsFile)
		if beside == nil && slices.ContainsFunc(mended, func(e error) bool { return errors.Is(err, e) }) {
			s := &Store{set: set, config: c, broken: refused(ctx, set, errtext.Errorf("could not open the state store: %w", said(err)))}
			s.found = s.files()
			return s, nil
		}
		err = refused(ctx, set, errtext.Errorf("could not open the state store: %w", said(err)))
		return nil, errors.Join(err, set.Close(ctx))
	}
	s := &Store{set: set, config: c, made: made, db: storeDB{db}, now: time.Now, there: onDisk, version: c.Version, reads: map[*Read]bool{}, ready: make(chan struct{}, 1)}
	s.wake()
	return s, nil
}

// mended are what is wrong with a file that a backup mends, or somebody by hand.
var mended = []error{sqlitestore.ErrDamaged, sqlitestore.ErrMissing, sqlitestore.ErrLogAlone, sqlitestore.ErrLogMissing}

// Broken is why the library cannot be read while the accounts can. Nothing but Broken,
// PutRight, Conditions, Accounts, Inspect, Close and the backups may be asked of the store then.
func (s *Store) Broken() error { return s.broken }

// PutRight reports whether the files of a broken library are others than they were, so
// that somebody may have put them right by hand.
func (s *Store) PutRight() bool {
	return !slices.EqualFunc(s.found, s.files(), func(a, b fs.FileInfo) bool {
		if a == nil || b == nil {
			return a == b
		}
		return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
	})
}

// files are the library's file and its log, nil for one that is not there.
func (s *Store) files() []fs.FileInfo {
	out := make([]fs.FileInfo, 2)
	for i, end := range []string{".db", ".db-wal"} {
		if f, err := os.Stat(filepath.Join(s.config.Dir, file+end)); err == nil {
			out[i] = f
		}
	}
	return out
}

// Answers keeps the answers of the calls that start a job, for httpwire.
func (s *Store) Answers() httpwire.IdempotencyStore {
	return storewire.Answers(func(string) (*sqlitestore.DB, error) { return s.db.DB, nil })
}

// Fresh reports whether this start has made the store, and nothing says that there was
// one before.
func (s *Store) Fresh() bool { return s.made && !s.Lost() }

// Lost reports whether the store is in the place of one that is gone, and nobody has
// chosen yet between a backup and StartFresh. No backup is made meanwhile.
func (s *Store) Lost() bool { return s.set.Lost() }

// Left names the key file and the folders with backups that say so.
func (s *Store) Left(ctx context.Context) ([]string, error) {
	left, err := sqlitestore.Left(ctx, s.config.set())
	return left, said(err)
}

// StartFresh is for a person who has chosen to go on without what is gone.
func (s *Store) StartFresh(ctx context.Context) error { return said(s.set.StartFresh(ctx)) }

// DB is the library's database, for the settings beside the library.
func (s *Store) DB() *sqlitestore.DB { return s.db.DB }

// Accounts is the database of the people who sign in.
func (s *Store) Accounts() (*sqlitestore.DB, error) {
	db, err := s.set.DB(accountsFile)
	if err != nil {
		return nil, refused(context.Background(), s.set, errtext.Errorf("could not open the accounts: %w", said(err)))
	}
	return db, nil
}

// CheckKey says how much is sealed in both databases, and whether keys holds another key
// than the one it was sealed with. An error says that nobody knows.
func (s *Store) CheckKey(ctx context.Context, keys *sealed.Sealer) (sqlitestore.Key, error) {
	k, err := s.set.CheckKey(ctx, keys)
	return k, said(err)
}

// NewKey says that somebody has given up the key from before and goes on with that of keys.
func (s *Store) NewKey(ctx context.Context, keys *sealed.Sealer) error {
	return said(s.set.NewKey(ctx, keys))
}

// Close ends every save and closes the files.
func (s *Store) Close(ctx context.Context) error { return said(s.set.Close(ctx)) }

// save runs do as one save; what names it for the log.
func (s *Store) save(ctx context.Context, what string, do func(context.Context, *sqlitestore.Tx) error) error {
	err := s.db.Save(ctx, do)
	switch {
	case notStored(what, err):
		return errtext.Errorf("could not %s: %w: %w", errtext.Own(what), ErrCommit, err)
	case err != nil:
		return errtext.Errorf("could not %s: %w", errtext.Own(what), err)
	}
	return nil
}

// exec runs one statement.
func exec(ctx context.Context, tx *sqlitestore.Tx, query string, args ...any) error {
	_, err := tx.ExecContext(ctx, query, args...)
	return err
}

// exists reports whether query finds a row.
func exists(ctx context.Context, tx sqlitestore.Queryer, query string, args ...any) (bool, error) {
	_, found, err := sqlitestore.One(ctx, tx, func(*sql.Rows) (struct{}, error) { return struct{}{}, nil }, query, args...)
	return found, err
}

func scanInt(rs *sql.Rows) (int64, error) {
	var n int64
	err := rs.Scan(&n)
	return n, err
}

func scanText(rs *sql.Rows) (string, error) {
	var s string
	err := rs.Scan(&s)
	return s, err
}
