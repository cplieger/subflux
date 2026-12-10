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
// then stores, and answers whether row's claimant set is in conflict.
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
	was := slices.Clone(set.Roots)
	i, member := slices.BinarySearchFunc(set.Roots, root, func(c claimantRow, id mediasource.NativeID) int { return strings.Compare(string(c.Root), string(id)) })
	if member {
		set.Roots[i].Title = title
	} else {
		set.Roots = slices.Insert(set.Roots, i, claimantRow{Root: root, Title: title})
	}
	if err := o.putClaimants(k, was, &set); err != nil {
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
	was := slices.Clone(set.Roots)
	set.Roots = slices.DeleteFunc(set.Roots, func(c claimantRow) bool { return c.Root == root })
	if err := o.putClaimants(k, was, &set); err != nil || len(set.Roots) != 1 || k.Scope != o.scope {
		return err
	}
	return o.unblock(rootRef{Source: k.Source, Root: mediasource.NativeRef{ID: set.Roots[0].Root, Kind: k.Kind}})
}

// putClaimants stores set for k, deleting an empty one, and marks the
// Unidentified page when the members or titles a conflict row shows
// change: those of a set of two or more, before or after.
func (o *observation) putClaimants(k claimKey, was []claimantRow, set *claimantsRow) error {
	if (len(was) > 1 || len(set.Roots) > 1) && !slices.Equal(was, set.Roots) {
		o.tx.Mark(MarkUnidentified)
	}
	if len(set.Roots) == 0 {
		_, err := o.s.t.claimants.Delete(o.tx, k)
		return err
	}
	return o.s.t.claimants.Put(o.tx, k, set)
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
// conflict mark and the key it took; each key it releases is held, as its
// item is reported.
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
		sg.Blocked, sg.Key, sg.Conflict = sg.Key, nil, true
		o.tx.Mark(MarkUnidentified)
		if err := o.s.t.sightings.Put(o.tx, refs[i], sg); err != nil {
			return err
		}
	}
	return nil
}

// unblock stores rr's current-scope sightings again as last observed, with
// no conflict mark, so they are keyed by the claim rules. One first seen in
// the conflict waits for the root's read in the open pass: before it, the
// root's catalogue may still fail, and preserve admits no new sighting.
func (o *observation) unblock(rr rootRef) error {
	row, found, err := o.s.t.roots.Get(o.r, rr)
	if err != nil || !found {
		return err
	}
	refs, rows, err := o.currentUnder(rr)
	if err != nil {
		return err
	}
	if row.Preserved != 0 {
		return o.restore(rr, &row, refs, rows)
	}
	read, err := o.readInPass(rr)
	if err != nil {
		return err
	}
	items := make([]mediasource.Item, 0, len(rows))
	for i := range rows {
		if rows[i].Fresh && !read {
			if err := o.forget(refs[i]); err != nil {
				return err
			}
			o.tx.Mark(MarkUnidentified)
			continue
		}
		rows[i].Conflict = false
		if mediasource.Reason(rows[i].Reason) == mediasource.ReasonDuplicate {
			rows[i].Reason = uint8(mediasource.ReasonNone)
		}
		items = append(items, rows[i].item(refs[i]))
	}
	if len(items) == 0 {
		return nil
	}
	root := row.root(rr.Root)
	return o.storeItems(rr, keyedBy(&root), items, false, false)
}

// restore is unblock for a preserved root, stored as row, whose keys no
// join can derive: each sighting goes back to its state before the
// conflict. One first seen in the conflict is not stored until a read
// reaches the root. Of the rest, one a read gave a reason keeps it; any
// other whose key block held, by its hold, claims that key again, and one
// whose key block handed to another source's claim is keyed beside it as a
// read keys it; a duplicate keeps its mark; any other waits for a read too.
func (o *observation) restore(rr rootRef, row *rootRow, refs []itemRef, rows []sightingRow) error {
	if len(refs) > 0 {
		o.tx.Mark(MarkUnidentified)
	}
	claim, _ := claimOf(rr.Source, rr.Root.Kind, row)
	held := map[itemRef]media.Key{}
	var items []mediasource.Item
	for i, ref := range refs {
		k, keyed, kept, err := o.restored(claim, ref, &rows[i])
		if err != nil {
			return err
		}
		if !kept {
			if err := o.forget(ref); err != nil {
				return err
			}
			continue
		}
		rows[i].Conflict = false
		if keyed {
			held[ref] = k
			rows[i].Reason = uint8(mediasource.ReasonNone)
		}
		items = append(items, rows[i].item(ref))
	}
	if len(items) == 0 {
		return nil
	}
	keyOf := func(it *mediasource.Item) (media.Key, bool) {
		k, ok := held[itemRef{rootRef: rr, Item: it.Native, Variant: it.Variant}]
		return k, ok
	}
	return o.storeItems(rr, keyOf, items, false, false)
}

// restored is restore's answer for the sighting sg at ref: whether it is
// stored again, and the key it claims again when keyed.
func (o *observation) restored(claim claimKey, ref itemRef, sg *sightingRow) (k media.Key, keyed, kept bool, err error) {
	if sg.Fresh {
		return media.Key{}, false, false, nil
	}
	reason := mediasource.Reason(sg.Reason)
	if reason != mediasource.ReasonNone && reason != mediasource.ReasonDuplicate {
		return media.Key{}, false, true, nil
	}
	k, keyed, err = o.blockedKey(claim, ref, sg)
	if err != nil || keyed {
		return k, keyed, true, err
	}
	return media.Key{}, false, reason == mediasource.ReasonDuplicate, nil
}

// blockedKey is the key block took from the sighting sg at ref, while a
// current-scope hold of that item on the same file under claim's id keeps
// it, or another source's claim does. A hold an earlier id correction or
// renumbering left is not it.
func (o *observation) blockedKey(claim claimKey, ref itemRef, sg *sightingRow) (media.Key, bool, error) {
	if sg.Blocked == nil {
		return media.Key{}, false, nil
	}
	k := sg.Blocked.k
	if k.Root().Scheme() != claim.Scheme || k.Root().ID() != claim.ID {
		return media.Key{}, false, nil
	}
	h, found, err := o.s.t.holds.Get(o.r, k)
	if err != nil {
		return media.Key{}, false, err
	}
	if !found {
		handed, err := o.claimedByOther(k, ref.Source)
		return k, handed, err
	}
	same := h.Variant == ref.Variant && h.VideoPath == sg.VideoPath || sameFile(file{h.Variant, h.VideoPath}, file{ref.Variant, sg.VideoPath})
	mine := h.Source == ref.Source && h.Root.ref() == ref.Root && h.Item == ref.Item
	return k, h.Scope == o.scope && mine && same, nil
}

// claimedByOther is whether k's record is a claim of another source than
// src.
func (o *observation) claimedByOther(k media.Key, src media.SourceID) (bool, error) {
	rec, found, err := o.s.t.items.Get(o.r, k)
	return found && !rec.Held && rec.Source != src, err
}

// readInPass is whether the open pass read rr's root.
func (o *observation) readInPass(rr rootRef) (bool, error) {
	st, found, err := o.s.t.stamps.Get(o.r, itemRef{rootRef: rr})
	return found && st.Pass == o.pass, err
}

// forget deletes the sighting at ref with its stamp.
func (o *observation) forget(ref itemRef) error {
	if _, err := o.s.t.sightings.Delete(o.tx, ref); err != nil {
		return err
	}
	_, err := o.s.t.stamps.Delete(o.tx, ref)
	return err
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
func duplicates(keyOf keyFunc, items []mediasource.Item) []bool {
	keys := make([]media.Key, len(items))
	keyed := make([]bool, len(items))
	winner := map[media.Key]int{}
	for i := range items {
		keys[i], keyed[i] = keyOf(&items[i])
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
// lowest Variant, then the lowest native id, in byte order.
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
