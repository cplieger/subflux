// Package store keeps what subflux knows and what people made, in one SQLite
// file. No other package holds SQL.
package statedb

import (
	"context"
	"database/sql"
	_ "embed"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/errtext"
)

//go:embed tables.sql
var tables string

// file is the database's name in the live folder.
const file = "subflux"

// part is the app's tables. Those of NoBackup are seen on a disk or asked of a
// catalogue again.
func part() sqlitestore.Part {
	return sqlitestore.Part{
		Name: "app", Steps: []sqlitestore.Step{{SQL: tables}},
		NoBackup: []string{"looks", "beside", "orders", "missing", "refusals", "queue", "to_tell"},
		Restored: earlier, WentBack: earlier,
	}
}

// Store is subflux's data.
type Store struct {
	set *sqlitestore.Set
	db  *sqlitestore.DB
	now func() time.Time
	// version is subflux's.
	version string
	// reads are the reads under way; mu guards them and what they have seen.
	reads map[*Read]bool
	// rules are in force once the first Rules has answered.
	rules atomic.Pointer[rules]
	mu    sync.Mutex
	// ready is WorkReady's one wake.
	ready chan struct{}
	// health is guarded by mu.
	health WriteHealth
}

// Config is where the store lies and which version of subflux opens it.
type Config struct{ Dir, Version string }

func (c Config) set() sqlitestore.Config {
	return sqlitestore.Config{Dir: c.Dir, Version: c.Version, Files: []sqlitestore.File{{Name: file, Parts: []sqlitestore.Part{part()}}}}
}

// Create makes the store at an app's first start.
func Create(ctx context.Context, c Config) (*Store, error) {
	return c.opened(sqlitestore.Create(ctx, c.set()))
}

// Open opens a store that is there.
func Open(ctx context.Context, c Config) (*Store, error) {
	return c.opened(sqlitestore.Open(ctx, c.set()))
}

func (c Config) opened(set *sqlitestore.Set, err error) (*Store, error) {
	if err != nil {
		return nil, err
	}
	db, err := set.DB(file)
	if err != nil {
		return nil, err
	}
	s := &Store{set: set, db: db, now: time.Now, version: c.Version, reads: map[*Read]bool{}, ready: make(chan struct{}, 1)}
	s.wake()
	return s, nil
}

// Restore puts the backup at path in the store's place, which must be closed.
// Without the file of today, which nobody can read then, what it alone holds is
// lost: only a person may choose that.
func Restore(ctx context.Context, c Config, path string, withoutToday bool) error {
	return sqlitestore.Restore(ctx, c.set(), sqlitestore.Restoring{File: file, Backup: path, WithoutToday: withoutToday})
}

// Close ends every save and closes the file.
func (s *Store) Close(ctx context.Context) error { return s.set.Close(ctx) }

// save runs do as one save; what names it for the log.
func (s *Store) save(ctx context.Context, what string, do func(context.Context, *sqlitestore.Tx) error) error {
	err := s.db.Save(ctx, do)
	s.noteSave(what, err)
	if err != nil {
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
func exists(ctx context.Context, tx *sqlitestore.Tx, query string, args ...any) (bool, error) {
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
