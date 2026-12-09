package statedb

import (
	"slices"
	"strings"

	"github.com/cplieger/bolttable"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// claimOf is the claimant set src's root of kind, stored as row, belongs
// to; false when its scheme names no valid id.
func claimOf(src media.SourceID, kind media.Kind, row *rootRow) (claimKey, bool) {
	scheme := media.Scheme(row.Scheme)
	id, ok := row.External.ids().Of(scheme)
	return claimKey{Source: src, Scope: row.Scope, Kind: kind, Scheme: scheme, ID: id}, ok
}

// moveClaim moves rr's claim from its stored row to row, which the caller
// then stores, and answers whether row's claimant set is in conflict
// (design 4.3).
func (o *observation) moveClaim(rr rootRef, row *rootRow) (bool, error) {
	old, had, err := o.s.t.roots.Get(o.r, rr)
	if err != nil {
		return false, err
	}
	to, claims := claimOf(o.src, rr.Root.Kind, row)
	if had {
		if from, ok := claimOf(o.src, rr.Root.Kind, &old); ok && (!claims || from != to) {
			if err := o.leaveClaim(from, rr.Root.ID); err != nil {
				return false, err
			}
		}
	}
	if !claims {
		return false, nil
	}
	return o.joinClaim(to, rr.Root.ID, row.Title)
}

// joinClaim puts root in k's set, blocking every other member when root
// makes it a conflict, and answers whether it is one.
func (o *observation) joinClaim(k claimKey, root mediasource.NativeID, title string) (bool, error) {
	set, _, err := o.s.t.claimants.Get(o.r, k)
	if err != nil {
		return false, err
	}
	i, member := slices.BinarySearchFunc(set.Roots, root, func(c claimantRow, id mediasource.NativeID) int { return strings.Compare(string(c.Root), string(id)) })
	if member {
		set.Roots[i].Title = title
	} else {
		set.Roots = slices.Insert(set.Roots, i, claimantRow{Root: root, Title: title})
	}
	if err := o.s.t.claimants.Put(o.tx, k, &set); err != nil {
		return false, err
	}
	if len(set.Roots) < 2 {
		return false, nil
	}
	if !member {
		for _, c := range set.Roots {
			if c.Root == root {
				continue
			}
			if err := o.block(rootRef{Source: k.Source, Root: mediasource.NativeRef{ID: c.Root, Kind: k.Kind}}); err != nil {
				return false, err
			}
		}
	}
	return true, nil
}

// leaveClaim takes root out of k's set; the member a current-scope set is
// left with is unblocked in the same write.
func (o *observation) leaveClaim(k claimKey, root mediasource.NativeID) error {
	set, found, err := o.s.t.claimants.Get(o.r, k)
	if err != nil || !found {
		return err
	}
	set.Roots = slices.DeleteFunc(set.Roots, func(c claimantRow) bool { return c.Root == root })
	switch len(set.Roots) {
	case 0:
		_, err = o.s.t.claimants.Delete(o.tx, k)
		return err
	case 1:
		if err := o.s.t.claimants.Put(o.tx, k, &set); err != nil || k.Scope != o.scope {
			return err
		}
		return o.unblock(rootRef{Source: k.Source, Root: mediasource.NativeRef{ID: set.Roots[0].Root, Kind: k.Kind}})
	}
	return o.s.t.claimants.Put(o.tx, k, &set)
}

// leaveRoot takes rr, whose root record is being deleted, out of its set.
func (o *observation) leaveRoot(rr rootRef) error {
	row, found, err := o.s.t.roots.Get(o.r, rr)
	if err != nil || !found {
		return err
	}
	if k, ok := claimOf(rr.Source, rr.Root.Kind, &row); ok {
		return o.leaveClaim(k, rr.Root.ID)
	}
	return nil
}

// block stores every current-scope sighting under rr keyless with the
// conflict mark; each key it releases is held, as its item is reported.
func (o *observation) block(rr rootRef) error {
	refs, rows, err := o.currentUnder(rr)
	if err != nil {
		return err
	}
	for i := range refs {
		sg := &rows[i]
		if sg.Conflict {
			continue
		}
		if err := o.release(refs[i], sg, true); err != nil {
			return err
		}
		sg.Key, sg.Conflict = nil, true
		o.tx.Mark(MarkUnidentified)
		if err := o.s.t.sightings.Put(o.tx, refs[i], sg); err != nil {
			return err
		}
	}
	return nil
}

// unblock stores rr's current-scope sightings again as last observed, with
// no conflict mark, so they are keyed by the claim rules. A preserved
// root's keys wait for the observation that reads it.
func (o *observation) unblock(rr rootRef) error {
	row, found, err := o.s.t.roots.Get(o.r, rr)
	if err != nil || !found {
		return err
	}
	refs, rows, err := o.currentUnder(rr)
	if err != nil {
		return err
	}
	items := make([]mediasource.Item, 0, len(rows))
	for i := range rows {
		rows[i].Conflict = false
		if row.Preserved != 0 {
			o.tx.Mark(MarkUnidentified)
			if err := o.s.t.sightings.Put(o.tx, refs[i], &rows[i]); err != nil {
				return err
			}
			continue
		}
		if mediasource.Reason(rows[i].Reason) == mediasource.ReasonDuplicate {
			rows[i].Reason = uint8(mediasource.ReasonNone)
		}
		items = append(items, rows[i].item(refs[i]))
	}
	if len(items) == 0 {
		return nil
	}
	root := row.root(rr.Root)
	return o.storeItems(rr, &root, items, false, false)
}

// currentUnder is every sighting under rr of src's current scope.
func (o *observation) currentUnder(rr rootRef) ([]itemRef, []sightingRow, error) {
	var refs []itemRef
	var rows []sightingRow
	err := o.s.t.sightings.Scan(o.r, bolttable.Range{Prefix: appendRootRef(nil, rr)}, func(ref itemRef, sg *sightingRow) (bool, error) {
		if sg.Scope == o.scope {
			refs, rows = append(refs, ref), append(rows, *sg)
		}
		return true, nil
	})
	return refs, rows, err
}

// duplicates marks each item another item of the report keys alike and
// precedes, so one file per key is kept whatever the listing order; the
// same file listed twice is left to the claim rules.
func duplicates(root *mediasource.Root, items []mediasource.Item) []bool {
	keys := make([]media.Key, len(items))
	keyed := make([]bool, len(items))
	winner := map[media.Key]int{}
	for i := range items {
		keys[i], keyed[i] = itemKey(root, &items[i])
		if !keyed[i] {
			continue
		}
		if j, seen := winner[keys[i]]; !seen || precedes(&items[i], &items[j]) {
			winner[keys[i]] = i
		}
	}
	dup := make([]bool, len(items))
	for i := range items {
		if w := winner[keys[i]]; keyed[i] && w != i {
			dup[i] = !sameFile(file{items[i].Variant, items[i].VideoPath}, file{items[w].Variant, items[w].VideoPath})
		}
	}
	return dup
}

// precedes orders the items of one key: a file before none, then the
// lowest Variant, then the lowest native id, in byte order (U11 (b)).
func precedes(a, b *mediasource.Item) bool {
	if (a.VideoPath == "") != (b.VideoPath == "") {
		return a.VideoPath != ""
	}
	if a.Variant != b.Variant {
		return a.Variant < b.Variant
	}
	return a.Native < b.Native
}

// others is every claimant of root's id but root itself.
func (s *Store) others(r *bolttable.ReadTx, ref rootRef, row *rootRow) ([]Claimant, error) {
	k, ok := claimOf(ref.Source, ref.Root.Kind, row)
	if !ok {
		return nil, nil
	}
	set, _, err := s.t.claimants.Get(r, k)
	if err != nil {
		return nil, err
	}
	var out []Claimant
	for _, c := range set.Roots {
		if c.Root != ref.Root.ID {
			out = append(out, Claimant{Native: c.Root, Title: c.Title})
		}
	}
	return out, nil
}
