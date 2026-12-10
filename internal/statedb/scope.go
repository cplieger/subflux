package statedb

import (
	"context"

	"github.com/cplieger/bolttable"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// ScopeChange is what ReconcileScope did to a source's scope. Every row of
// a source's native things carries the scope it was written under, and the
// reads serve only the current one, so a bump hides the older rows at once
// and the next walk replaces or retires them.
type ScopeChange uint8

const (
	// ScopeKept is an entry equal to the one last reconciled, or the
	// source's first.
	ScopeKept ScopeChange = iota
	// ScopeBumped is an edit that may reach other data. The cursor and any
	// open pass are dropped, so the next pass is a walk under the new scope.
	ScopeBumped
	// ScopePending is a connection-only edit under a cursor read from a
	// named instance; ConfirmScope decides on the first good probe.
	ScopePending
)

// ReconcileScope compares fp, src's entry as configured now, with the
// fingerprints stored at its last reconcile, and stores fp. A changed entry
// fingerprint bumps the scope. A changed connection fingerprint alone bumps
// it when the stored cursor names no instance, none being proof of
// continuity, and is otherwise pending until ConfirmScope. The caller runs
// it before publishing src's adapter, at boot and on every reload, so an
// edit made while stopped or lost to a crash before this write is still
// seen. It refuses a source not in the activation with ErrSourceInactive.
func (s *Store) ReconcileScope(ctx context.Context, src media.SourceID, fp mediasource.Fingerprints) (ScopeChange, error) {
	s.actMu.RLock()
	defer s.actMu.RUnlock()
	var change ScopeChange
	err := s.write(ctx, "reconcile scope", s.db.update, func(tx *bolttable.Tx) (err error) {
		change, err = s.reconcileScope(tx, src, fp)
		return err
	})
	if err != nil {
		return ScopeKept, err
	}
	return change, nil
}

func (s *Store) reconcileScope(tx *bolttable.Tx, src media.SourceID, fp mediasource.Fingerprints) (ScopeChange, error) {
	if !s.isActive(src) {
		return ScopeKept, errtext.Errorf("%w: %s", ErrSourceInactive, errtext.Own(string(src)))
	}
	row, found, err := s.t.scopes.Get(tx.Read(), src)
	if err != nil {
		return ScopeKept, err
	}
	conn, entry := sum32(fp.Connection), sum32(fp.Entry)
	if found && row.Connection == conn && row.Entry == entry {
		if row.Pending {
			return ScopePending, nil
		}
		return ScopeKept, nil
	}
	change := ScopeKept
	if found {
		if change, err = s.editChange(tx.Read(), src, &row, entry); err != nil {
			return ScopeKept, err
		}
	}
	row.Connection, row.Entry = conn, entry
	switch change {
	case ScopeBumped:
		return change, s.bumpScope(tx, src, &row)
	case ScopePending:
		row.Pending = true
	case ScopeKept:
	}
	return change, s.t.scopes.Put(tx, src, &row)
}

// editChange is what an edit from row's fingerprints does to src's scope:
// an entry fingerprint other than entry bumps, and a connection edit alone
// is pending only under a cursor naming an instance.
func (s *Store) editChange(r *bolttable.ReadTx, src media.SourceID, row *scopeRow, entry sum32) (ScopeChange, error) {
	if row.Entry != entry {
		return ScopeBumped, nil
	}
	c, had, err := s.t.cursors.Get(r, src)
	if err != nil || !had || c.Instance == "" {
		return ScopeBumped, err
	}
	return ScopePending, nil
}

// ConfirmScope judges src's scope by instance, the Probe.Instance of its
// latest good probe, and reports whether it bumped. A pending connection
// edit keeps the scope only when instance is the stored cursor's and not
// empty; with no edit pending, an instance other than the cursor's bumps.
// It refuses a source not in the activation with ErrSourceInactive.
func (s *Store) ConfirmScope(ctx context.Context, src media.SourceID, instance string) (bool, error) {
	s.actMu.RLock()
	defer s.actMu.RUnlock()
	var bumped bool
	err := s.write(ctx, "confirm scope", s.db.update, func(tx *bolttable.Tx) error {
		if !s.isActive(src) {
			return errtext.Errorf("%w: %s", ErrSourceInactive, errtext.Own(string(src)))
		}
		r := tx.Read()
		row, _, err := s.t.scopes.Get(r, src)
		if err != nil {
			return err
		}
		c, had, err := s.t.cursors.Get(r, src)
		if err != nil {
			return err
		}
		other := had && c.Instance != instance
		switch {
		case row.Pending:
			bumped = !had || other || instance == ""
		case other:
			bumped = true
		default:
			return nil
		}
		if bumped {
			return s.bumpScope(tx, src, &row)
		}
		row.Pending = false
		return s.t.scopes.Put(tx, src, &row)
	})
	return bumped, err
}

// bumpScope stores row under the next scope with nothing pending, drops
// src's cursor and open pass, and touches every root src's sightings claim,
// since the reads of each now serve none of src's older rows.
func (s *Store) bumpScope(tx *bolttable.Tx, src media.SourceID, row *scopeRow) error {
	row.Scope++
	row.Pending = false
	if err := s.t.scopes.Put(tx, src, row); err != nil {
		return err
	}
	if _, err := s.t.cursors.Delete(tx, src); err != nil {
		return err
	}
	if _, err := s.t.passes.Delete(tx, src); err != nil {
		return err
	}
	return s.t.sightings.Scan(tx.Read(), bolttable.Range{Prefix: appendText(nil, string(src))}, func(_ itemRef, v *sightingRow) (bool, error) {
		if v.Key == nil {
			tx.Mark(MarkUnidentified)
		} else {
			tx.Touch(rootSubject(subjectRoot, v.Key.k.Root()))
		}
		return true, nil
	})
}

// scopeOf is src's current scope: 0 before its first reconcile.
func (s *Store) scopeOf(r *bolttable.ReadTx, src media.SourceID) (uint64, error) {
	row, _, err := s.t.scopes.Get(r, src)
	return row.Scope, err
}
