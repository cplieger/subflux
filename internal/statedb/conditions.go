package statedb

import (
	"context"

	"github.com/cplieger/bolttable"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// StoredConditions are the conditions of a source's alert the store holds
// across a restart, of its current scope: each claimant set of two or more
// and each root whose last observation was preserved.
type StoredConditions struct {
	Conflicts []Conflict
	Preserved []PreservedRoot
}

// Conflict is one claimant set of two or more: Claimants roots of one kind
// claiming one identifying id.
type Conflict struct {
	ID        uint64
	Claimants int
	Kind      media.Kind
	Scheme    media.Scheme
}

// PreservedRoot is a root whose stored state stands until a read answers
// its join; Cause is the class of the failure that preserved it and Scheme
// that of the catalogue that could not answer.
type PreservedRoot struct {
	Root   mediasource.NativeRef
	Cause  mediasource.Cause
	Scheme media.Scheme
}

// SourceConditions answers src's stored conditions, conflicts by kind,
// scheme and id and preserved roots by native ref. It names no title: no
// alert shows the source's text.
func (s *Store) SourceConditions(ctx context.Context, src media.SourceID) (StoredConditions, error) {
	var out StoredConditions
	err := s.db.view(ctx, func(r *bolttable.ReadTx) error {
		scope, err := s.scopeOf(r, src)
		if err != nil {
			return err
		}
		prefix := appendUint64(appendText(nil, string(src)), scope)
		if err := s.t.claimants.Scan(r, bolttable.Range{Prefix: prefix}, func(k claimKey, set *claimantsRow) (bool, error) {
			if len(set.Roots) < 2 {
				return true, nil
			}
			out.Conflicts = append(out.Conflicts, Conflict{ID: k.ID, Claimants: len(set.Roots), Kind: k.Kind, Scheme: k.Scheme})
			return true, nil
		}); err != nil {
			return err
		}
		return s.t.roots.Scan(r, bolttable.Range{Prefix: appendText(nil, string(src))}, func(rr rootRef, row *rootRow) (bool, error) {
			if row.Scope == scope && row.Preserved != 0 {
				out.Preserved = append(out.Preserved, PreservedRoot{Root: rr.Root, Cause: mediasource.Cause(row.Preserved), Scheme: media.Scheme(row.PreservedBy)})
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
