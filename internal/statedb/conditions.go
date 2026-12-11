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

// Conflict is one claimant set of two or more: the roots of one kind
// claiming one identifying id, by native id.
type Conflict struct {
	Claimants []Claimant
	ID        uint64
	Kind      media.Kind
	Scheme    media.Scheme
}

// PreservedRoot is a root whose stored state stands until a read answers
// its join; Cause is the class of the failure that preserved it.
type PreservedRoot struct {
	Title string
	Root  mediasource.NativeRef
	Cause mediasource.Cause
}

// SourceConditions answers src's stored conditions, conflicts by kind,
// scheme and id and preserved roots by native ref.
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
			c := Conflict{ID: k.ID, Kind: k.Kind, Scheme: k.Scheme, Claimants: make([]Claimant, len(set.Roots))}
			for i, m := range set.Roots {
				c.Claimants[i] = Claimant{Native: m.Root, Title: m.Title}
			}
			out.Conflicts = append(out.Conflicts, c)
			return true, nil
		}); err != nil {
			return err
		}
		return s.t.roots.Scan(r, bolttable.Range{Prefix: appendText(nil, string(src))}, func(rr rootRef, row *rootRow) (bool, error) {
			if row.Scope == scope && row.Preserved != 0 {
				out.Preserved = append(out.Preserved, PreservedRoot{Root: rr.Root, Title: row.Title, Cause: mediasource.Cause(row.Preserved)})
			}
			return true, nil
		})
	})
	if err != nil {
		return StoredConditions{}, err
	}
	return out, nil
}
