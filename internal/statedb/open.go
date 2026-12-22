package statedb

import (
	"encoding/hex"
	"errors"
	"log/slog"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cplieger/bolttable"
	"github.com/cplieger/subflux/internal/errtext"
)

// Store is subflux's state store over one bolttable file.
type Store struct {
	db storeDB
	t  *coreTables
	a  *authTables
	// changed is the current generation's Changed channel; sig guards it.
	changed chan struct{}
	// workReady holds at most one pending wake for the work drainer.
	workReady chan struct{}
	// active is the activation in force, nil before the first Activate.
	active atomic.Pointer[activation]
	// now is the clock orphan and expiry times are read from.
	now    func() time.Time
	health bolttable.WriteHealth
	sig    sync.Mutex
	// backupMu runs one Backup at a time, so the stranded temporaries one
	// removes are never another's in progress.
	backupMu sync.Mutex
	// actMu is the activation lock: Activate holds it exclusively from its
	// read of the stored activation to installing the next; every write
	// judged under the activation holds it shared, so none commits under an
	// activation that is being replaced.
	actMu sync.RWMutex
}

// config is what open varies: the schema's tables, the bolttable options
// and the clock.
type config struct {
	tables *tables
	now    func() time.Time
	opts   bolttable.Options
}

// productionConfig is the one Open call: a second process waits 5 s for the
// lock, a format change resets every listed name keeping two .old copies,
// and a file half free and 64 MiB free compacts.
func productionConfig() config {
	return config{tables: production, now: time.Now, opts: bolttable.Options{
		LockWait:  5 * time.Second,
		Compact:   bolttable.CompactPolicy{MinFreeRatio: 0.5, MinFreeBytes: 64 << 20},
		Reset:     bolttable.ResetPolicy{Allow: func(bolttable.NamespaceDigest) bool { return true }, Keep: 2},
		Retention: 20_000,
	}}
}

// ErrLocked is Open's failure while another process holds the store.
var ErrLocked = errtext.New("the state store is held by another process")

// ErrCorrupt is matched by every corrupt-store error statedb returns: a row
// or key that does not decode, or a reference between tables to a row that
// is gone. It is bolttable's own sentinel, so the library's reports match.
var ErrCorrupt = bolttable.ErrCorrupt

// ErrCommit is matched by every write the store failed to commit, such as
// a full disk; it is bolttable's own sentinel. Another write may succeed.
var ErrCommit = bolttable.ErrCommit

// Open opens or creates the store at path, holding path.lock until Close. A
// format change resets the changed namespaces after keeping the whole file
// as path.<8 hex>.<stamp>.old, and a reset that completed stays when a later
// step of the open fails, the .old copy being the way back. Another holder of
// the lock fails it with ErrLocked after 5 s. No error names path, which the
// caller holds.
func Open(path string) (*Store, error) {
	cfg := productionConfig()
	return open(path, &cfg)
}

func open(path string, cfg *config) (*Store, error) {
	s := &Store{t: cfg.tables.core, a: cfg.tables.auth, now: cfg.now, changed: make(chan struct{}), workReady: make(chan struct{}, 1)}
	opts := cfg.opts
	opts.BeforeCommit = s.beforeCommit
	opts.OnCommit = s.onCommit
	db, err := bolttable.Open(path, cfg.tables.schema, opts)
	err = storeError(err)
	if errors.Is(err, bolttable.ErrLocked) {
		return nil, errtext.Errorf("%w: %w", ErrLocked, err)
	}
	if err != nil {
		return nil, errtext.Errorf("could not open the state store: %w", err)
	}
	s.db = storeDB{db: db}
	report := db.OpenReport()
	logOpenReport(&report)
	if err := s.wakeForStoredWork(); err != nil {
		return nil, errors.Join(errtext.Errorf("could not read the stored work of the state store: %w", err), s.db.close())
	}
	return s, nil
}

// Close closes the file and releases its lock; a second Close returns nil.
func (s *Store) Close() error { return s.db.close() }

// logOpenReport logs the open's reset and compaction. The reset WARN names a
// kept .old copy by its base name, since the copy sits beside the store.
func logOpenReport(r *bolttable.OpenReport) {
	if len(r.Reset) > 0 {
		names := make([]string, 0, len(r.Reset))
		for _, n := range r.Reset {
			names = append(names, n.Name+" stored "+shortDigest(n.Stored)+" recreated "+shortDigest(n.Want))
		}
		attrs := []any{"namespaces", names}
		if r.Kept != "" {
			attrs = append(attrs, "kept", filepath.Base(r.Kept))
		}
		slog.Warn("the state store's format changed; its changed parts were reset", attrs...)
	}
	switch {
	case r.CompactErr != nil:
		msg := "the state store could not be compacted"
		if r.Compacted {
			msg = "the state store was compacted, but its folder could not be flushed to disk"
		}
		err := storeError(r.CompactErr)
		slog.Warn(msg, "error", errtext.Line(err), "error_type", errtext.Type(err))
	case r.Compacted:
		slog.Info("the state store was compacted")
	}
}

// shortDigest is d's first 8 hex digits, the form a .old copy's name takes;
// a zero digest, a namespace with nothing stored, is "none".
func shortDigest(d [32]byte) string {
	if d == ([32]byte{}) {
		return "none"
	}
	return hex.EncodeToString(d[:4])
}
