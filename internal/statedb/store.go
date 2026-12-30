// Package statedb keeps what subflux knows and what people made, in one SQLite
// file. No other package holds SQL.
package statedb

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cplieger/go/core/sealed"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/sqlitestore"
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
		NoBackup: []string{"looks", "beside", "orders", "missing", "refusals", "queue", "resync_files"},
		Secret:   []string{"sources.api_key", "media_servers.api_key"},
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

// Config is where the store lies and which version of subflux opens it. Answer
// words a job as the answer of the call that starts it, which the store keeps
// for that call sent again; nil where no call reaches the store. Keys seal the
// keys of the sources and media servers. Settings are the tables of the
// settings, which lie beside them. Accounts are those of the people who sign
// in, in a file of their own; without any there is no such file. Kept says that a
// store was there before, so none is made when it is missing now.
type Config struct {
	Answer       func(*status.Job) any
	Keys         *sealed.Sealer
	Dir, Version string
	Settings     []sqlitestore.Part
	Accounts     []sqlitestore.Part
	Kept         bool
}

func (c Config) set() sqlitestore.Config {
	files := []sqlitestore.File{{Name: file, Parts: append([]sqlitestore.Part{part(), storewire.Part()}, c.Settings...)}}
	if len(c.Accounts) > 0 {
		files = append(files, sqlitestore.File{Name: accountsFile, Parts: c.Accounts})
	}
	return sqlitestore.Config{Dir: c.Dir, Version: c.Version, Files: files}
}

// Open opens the store, and makes it where nothing of one is there or was.
func Open(ctx context.Context, c Config) (*Store, error) {
	set, err := sqlitestore.Open(ctx, c.set())
	if errors.Is(err, sqlitestore.ErrMissing) && !c.Kept {
		set, err = sqlitestore.Create(ctx, c.set())
	}
	if err != nil {
		return nil, errtext.Errorf("could not open the state store: %w", said(err))
	}
	db, err := set.DB(file)
	if err != nil {
		return nil, errtext.Errorf("could not open the state store: %w", errors.Join(said(err), set.Close(ctx)))
	}
	s := &Store{set: set, config: c, db: storeDB{db}, now: time.Now, there: onDisk, version: c.Version, reads: map[*Read]bool{}, ready: make(chan struct{}, 1)}
	s.wake()
	return s, nil
}

// Replaced reports whether a person has put another state in the place of c's
// databases, by a reset, a restore or the way back, and what was there is still
// kept. What cannot be read counts as one.
func (c Config) Replaced(ctx context.Context) bool {
	kept, err := sqlitestore.Earlier(ctx, c.set())
	return err != nil || slices.ContainsFunc(kept, func(p sqlitestore.Past) bool { return p.By != "update" })
}

// Used reports whether anything of somebody is in the library's file.
func (s *Store) Used(ctx context.Context) (used bool, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (rerr error) {
		used, rerr = exists(ctx, tx, `select 1 from sources union all select 1 from media_servers union all select 1 from titles
			union all select 1 from history union all select 1 from locks union all select 1 from subtitles`)
		return rerr
	})
	return used, err
}

// Answers keeps the answers of the calls that start a job, for httpwire.
func (s *Store) Answers() httpwire.IdempotencyStore {
	return storewire.Answers(func(string) (*sqlitestore.DB, error) { return s.db.DB, nil })
}

// DB is the library's database, for the settings beside the library.
func (s *Store) DB() *sqlitestore.DB { return s.db.DB }

// Accounts is the database of the people who sign in.
func (s *Store) Accounts() (*sqlitestore.DB, error) {
	db, err := s.set.DB(accountsFile)
	return db, said(err)
}

// Close ends every save and closes the files.
func (s *Store) Close(ctx context.Context) error { return said(s.set.Close(ctx)) }

// save runs do as one save; what names it for the log.
func (s *Store) save(ctx context.Context, what string, do func(context.Context, *sqlitestore.Tx) error) error {
	err := s.db.Save(ctx, do)
	switch {
	case s.noteSave(what, err):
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
