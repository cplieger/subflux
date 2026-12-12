package statedb

import (
	"context"

	"github.com/cplieger/bolttable"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// StoredConditions are the conditions of a source the store holds across a
// restart, of its current scope: Preserved holds each root whose last
// observation was preserved, and Conflicts counts the claimant sets of two
// or more roots of one kind claiming one identifying id.
type StoredConditions struct {
	Preserved []PreservedRoot
	Conflicts int
}

// PreservedRoot is a root whose stored state stands until a read answers
// its join; Cause is the class of the failure that preserved it, Scheme
// that of the catalogue that could not answer, and Title the root's stored
// title, for the source condition.
type PreservedRoot struct {
	Title  string
	Root   mediasource.NativeRef
	Cause  mediasource.Cause
	Scheme media.Scheme
}

// SourceConditions answers src's stored conditions, preserved roots by
// native ref.
func (s *Store) SourceConditions(ctx context.Context, src media.SourceID) (StoredConditions, error) {
	var out StoredConditions
	err := s.db.view(ctx, func(r *bolttable.ReadTx) error {
		scope, err := s.scopeOf(r, src)
		if err != nil {
			return err
		}
		prefix := appendUint64(appendText(nil, string(src)), scope)
		if err := s.t.claimants.Scan(r, bolttable.Range{Prefix: prefix}, func(_ claimKey, set *claimantsRow) (bool, error) {
			if len(set.Roots) >= 2 {
				out.Conflicts++
			}
			return true, nil
		}); err != nil {
			return err
		}
		return s.t.roots.Scan(r, bolttable.Range{Prefix: appendText(nil, string(src))}, func(rr rootRef, row *rootRow) (bool, error) {
			if row.Scope == scope && row.Preserved != 0 {
				out.Preserved = append(out.Preserved, PreservedRoot{Root: rr.Root, Title: row.Title, Cause: mediasource.Cause(row.Preserved), Scheme: media.Scheme(row.PreservedBy)})
			}
			return true, nil
		})
	})
	if err != nil {
		return StoredConditions{}, err
	}
	return out, nil
}

// RereadRoots answers src's roots of its current scope, in key order, that a
// change to scheme's catalogue reads otherwise: each it could not answer,
// and each of scheme in an order other than the key one that names one of
// the catalogue's orders.
func (s *Store) RereadRoots(ctx context.Context, src media.SourceID, scheme media.Scheme) ([]mediasource.NativeRef, error) {
	var out []mediasource.NativeRef
	err := s.db.view(ctx, func(r *bolttable.ReadTx) error {
		scope, err := s.scopeOf(r, src)
		if err != nil {
			return err
		}
		return s.t.roots.Scan(r, bolttable.Range{Prefix: appendText(nil, string(src))}, func(rr rootRef, row *rootRow) (bool, error) {
			preserved := row.Preserved != 0 && media.Scheme(row.PreservedBy) == scheme
			ordered := media.Scheme(row.Scheme) == scheme && !row.Order.KeyOrder && row.Order.Catalogue != ""
			if row.Scope == scope && (preserved || ordered) {
				out = append(out, rr.Root)
			}
			return true, nil
		})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
