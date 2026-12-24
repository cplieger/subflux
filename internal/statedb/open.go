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

func productionConfig() config {
	return config{tables: production, now: time.Now, opts: bolttable.Options{
		LockWait:  5 * time.Second,
		Compact:   bolttable.CompactPolicy{MinFreeRatio: 0.5, MinFreeBytes: 64 << 20},
		Reset:     bolttable.ResetPolicy{Keep: 2},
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

// errKeptRows is Open's failure when a format change would erase rows no scan
// brings back; the file is as it was.
var errKeptRows = errtext.New("it holds accounts, locks, download history or managed subtitles this version cannot convert and will not erase; nothing was changed, so run the previous version again, or see docs/database-maintenance.md")

// Open opens or creates the store at path, holding path.lock until Close. A
// format change resets the changed namespaces after keeping the whole file
// as path.<8 hex>.<stamp>.old, and a reset that completed stays when a later
// step of the open fails, the .old copy being the way back. A format change
// in a namespace holding rows no scan brings back (keptNamespaces) fails it
// instead, the file unchanged. Another holder of the lock fails it with
// ErrLocked after 5 s. No error names path, which the caller holds.
func Open(path string) (*Store, error) {
	cfg := productionConfig()
	return open(path, &cfg)
}

func open(path string, cfg *config) (*Store, error) {
	s := &Store{t: cfg.tables.core, a: cfg.tables.auth, now: cfg.now, changed: make(chan struct{}), workReady: make(chan struct{}, 1)}
	opts := cfg.opts
	opts.BeforeCommit = s.beforeCommit
	opts.OnCommit = s.onCommit
	var kept map[string]bool
	opts.Inspect = func(r *bolttable.ReadTx) error {
		kept = cfg.tables.keptNamespaces(r)
		return nil
	}
	opts.Reset.Allow = func(n bolttable.NamespaceDigest) bool { return !kept[n.Name] }
	db, err := bolttable.Open(path, cfg.tables.schema, opts)
	err = storeError(err)
	if errors.Is(err, bolttable.ErrLocked) {
		return nil, errtext.Errorf("%w: %w", ErrLocked, err)
	}
	if errors.Is(err, bolttable.ErrFormat) {
		err = errKeptRows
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

// keptNamespaces is whether each namespace holds a row a person would miss
// and no scan brings back: a lock, a managed file or a download in core, a
// user in auth. It finds those four tables by prefix, so theirs never change.
func (t *tables) keptNamespaces(r *bolttable.ReadTx) map[string]bool {
	return map[string]bool{
		"core": hasRow(r, t.core.locks) || hasRow(r, t.core.files) || hasRow(r, t.core.downloads),
		"auth": hasRow(r, t.auth.users.t),
	}
}

// hasRow is whether t holds a row; one written in another format may not
// decode, and counts.
func hasRow[K, V any](r *bolttable.ReadTx, t *bolttable.Table[K, V]) bool {
	found := false
	err := t.Scan(r, bolttable.Range{}, func(K, *V) (bool, error) {
		found = true
		return false, nil
	})
	return found || err != nil
}

// Close closes the file and releases its lock; a second Close returns nil.
func (s *Store) Close() error { return s.db.close() }

// The reset WARN names a kept .old copy by its base name, since the copy
// sits beside the store, whose path the caller holds.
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

func shortDigest(d [32]byte) string {
	if d == ([32]byte{}) {
		return "none"
	}
	return hex.EncodeToString(d[:4])
}
