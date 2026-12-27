// Package accountdb keeps the people who sign in, their sessions and the
// security log in a file of their own, apart from the library's.
package accountdb

import (
	"sync"
	"time"

	"github.com/cplieger/bolttable"
	"github.com/cplieger/subflux/internal/errtext"
)

// Store is the open file.
type Store struct {
	db     storeDB
	a      *authTables
	health bolttable.WriteHealth
	// backupMu runs one Backup at a time, so the stranded temporaries one
	// removes are never another's in progress.
	backupMu sync.Mutex
}

// Open opens or creates the file at path and holds path.lock until Close. It
// refuses one another version of the tables wrote.
func Open(path string) (*Store, error) { return open(path, options()) }

func options() bolttable.Options { return bolttable.Options{LockWait: 5 * time.Second} }

func open(path string, opts bolttable.Options) (*Store, error) {
	db, err := bolttable.Open(path, production.schema, opts)
	if err != nil {
		return nil, errtext.Errorf("could not open the accounts: %w", storeError(err))
	}
	return &Store{db: storeDB{db: db}, a: production.auth}, nil
}

// Close closes the file and releases its lock; a second Close returns nil.
func (s *Store) Close() error { return s.db.close() }

// ErrCorrupt is matched by every error of a row that does not decode.
var ErrCorrupt = bolttable.ErrCorrupt
