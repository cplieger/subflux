package statedb

import (
	"bytes"
	"context"
	"maps"
	"path/filepath"
	"slices"
	"time"

	"github.com/cplieger/bolttable"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// expireAfter is how long an ownerless instance waits for a source to claim
// its path before it expires.
const expireAfter = 30 * 24 * time.Hour

// ObserveItems records what src's open pass saw of root in one write: the
// root record, its evidence (the stored row archived when nil), each item's
// sighting, claim and stamp, and work for each attached instance of a change
// batch (seenCause); a preserved or Excluded root keeps what is stored under it.
// It refuses, writing nothing, with ErrSourceInactive, ErrPassUnknown or a
// plain error: a root ref of no kind or id, evidence failing Validate or
// reading another series than the root's scheme and id, an empty item id,
// one file listed twice, a video path neither empty nor absolute and clean.
func (s *Store) ObserveItems(ctx context.Context, src media.SourceID, pass PassID, root mediasource.Root, items []mediasource.Item) error { //nolint:gocritic // hugeParam: the source facts are the caller's values
	if err := checkReport(&root, items); err != nil {
		return err
	}
	s.actMu.RLock()
	defer s.actMu.RUnlock()
	return s.write(ctx, "observe items", s.db.update, func(tx *bolttable.Tx) error {
		p, err := s.openPass(tx.Read(), src, pass)
		if err != nil {
			return err
		}
		o, err := s.newObservation(tx, src, &p)
		if err != nil {
			return err
		}
		observe := o.observe
		if root.Outcome.Preserved || root.Outcome.Excluded {
			observe = o.preserve
		}
		if err := observe(&root, items); err != nil {
			return err
		}
		if err := o.settle(); err != nil {
			return err
		}
		if p.Roots == nil {
			return nil
		}
		return s.enqueue(tx, o.attachedIDs(), seenCause(o.now))
	})
}

func checkReport(root *mediasource.Root, items []mediasource.Item) error {
	if err := checkNativeRef(root.Native); err != nil {
		return err
	}
	if err := checkEvidence(root); err != nil {
		return err
	}
	type file struct{ item, variant mediasource.NativeID }
	seen := make(map[file]bool, len(items))
	for i := range items {
		it := &items[i]
		switch {
		case it.Native == "":
			return errtext.New("a root reports an item with no native id")
		case seen[file{it.Native, it.Variant}]:
			return errtext.New("a root reports an item twice")
		case it.VideoPath != "" && (!filepath.IsAbs(it.VideoPath) || filepath.Clean(it.VideoPath) != it.VideoPath):
			return errtext.New("an item has a video path that is not absolute and clean")
		}
		seen[file{it.Native, it.Variant}] = true
	}
	return nil
}

func checkNativeRef(r mediasource.NativeRef) error {
	if r.ID == "" || (r.Kind != media.Episode && r.Kind != media.Movie) {
		return errtext.Errorf("a root reference of kind %d names no series or movie", r.Kind)
	}
	return nil
}

// itemKey keys an item by its root's scheme: an episode with its key
// numbering, a movie with none.
func itemKey(root *mediasource.Root, it *mediasource.Item) (media.Key, bool) {
	if root.Native.Kind == media.Episode {
		return media.Choose(media.Episode, root.External, it.Numbering)
	}
	return media.Choose(media.Movie, root.External, media.Numbering{Scheme: root.Scheme})
}

// keyFunc is the key an item of a report is claimed under; false for none.
type keyFunc func(*mediasource.Item) (media.Key, bool)

// keyedBy is itemKey under root.
func keyedBy(root *mediasource.Root) keyFunc {
	return func(it *mediasource.Item) (media.Key, bool) { return itemKey(root, it) }
}

// observation is one observing or finishing write: the source, its open
// pass, and what the write has released and attached so far.
type observation struct {
	s   *Store
	tx  *bolttable.Tx
	r   *bolttable.ReadTx
	now time.Time
	// added is instanceRow.Added of a file this pass is the first to see.
	added time.Time
	// released holds the keys whose item record lost its claim; settle
	// decides each one's fate on its final state.
	released map[media.Key]struct{}
	// emptied holds the instances a release left with no item, with the
	// keys they held; settle deletes those still empty, so a renumbered
	// episode at an unchanged path keeps its instance and managed files.
	emptied map[InstanceID][]media.Key
	// leaving holds, for each emptied instance, the sightings whose claim
	// left it; one still reporting its file keeps it, ownerless.
	leaving  map[InstanceID][]itemRef
	attached map[InstanceID]struct{}
	// touched holds every key observed or released; settle recomputes the
	// coverage of each one still recorded.
	touched map[media.Key]struct{}
	// holdable holds the hold each released key takes if settle finds it
	// lost: its native item is still reported, so its id may return.
	holdable map[media.Key]holdRow
	// followed is what plan carried for each reported item.
	followed map[itemRef]followed
	// releaseName is the release name of the first item reported at each path.
	releaseName map[string]string
	src         media.SourceID
	pass        uint64
	// scope is src's current scope, which every row this write stores
	// carries.
	scope uint64
}

func (s *Store) newObservation(tx *bolttable.Tx, src media.SourceID, p *passRow) (*observation, error) {
	scope, err := s.scopeOf(tx.Read(), src)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	var added time.Time
	if p.New {
		added = now
	}
	return &observation{
		s: s, tx: tx, r: tx.Read(), now: now, src: src, pass: p.Pass, scope: scope, added: added,
		released: map[media.Key]struct{}{}, emptied: map[InstanceID][]media.Key{}, leaving: map[InstanceID][]itemRef{}, attached: map[InstanceID]struct{}{},
		touched: map[media.Key]struct{}{}, releaseName: map[string]string{}, holdable: map[media.Key]holdRow{},
		followed: map[itemRef]followed{},
	}, nil
}

func (o *observation) observe(root *mediasource.Root, items []mediasource.Item) error {
	rr := rootRef{Source: o.src, Root: root.Native}
	row := rootRowOf(root)
	row.Scope = o.scope
	conflict, err := o.moveClaim(rr, &row)
	if err != nil {
		return err
	}
	if err := o.putRoot(rr, &row); err != nil {
		return err
	}
	if err := o.putEvidence(rr, root.Evidence); err != nil {
		return err
	}
	if err := o.stamp(itemRef{rootRef: rr}); err != nil {
		return err
	}
	return o.storeItems(rr, keyedBy(root), items, conflict, true)
}

// storeItems stores each item's sighting under rr, keyed by keyOf and
// stamped when stamp is set: none is keyed while the root's claim is in
// conflict, nor one duplicates marks.
func (o *observation) storeItems(rr rootRef, keyOf keyFunc, items []mediasource.Item, conflict, stamp bool) error {
	for i := range items {
		if p := items[i].VideoPath; p != "" {
			if _, ok := o.releaseName[p]; !ok {
				o.releaseName[p] = items[i].ReleaseName
			}
		}
	}
	dup := duplicates(keyOf, items)
	if err := o.plan(rr, keyOf, items, conflict, dup); err != nil {
		return err
	}
	for i := range items {
		ref := itemRef{rootRef: rr, Item: items[i].Native, Variant: items[i].Variant}
		if err := o.observeItem(ref, keyOf, &items[i], conflict, dup[i]); err != nil {
			return err
		}
		if !stamp {
			continue
		}
		if err := o.stamp(ref); err != nil {
			return err
		}
	}
	return nil
}

// preserve stamps what the store holds under a preserved or Excluded root
// as seen, unchanged, and marks the root preserved or not by its outcome.
// A first-seen root or item is not written, nor a changed file or number,
// since no key can be derived without a join; only an item's exclusion,
// which needs no catalogue, follows the report.
func (o *observation) preserve(root *mediasource.Root, items []mediasource.Item) error {
	rr := rootRef{Source: o.src, Root: root.Native}
	row, stored, err := o.s.t.roots.Get(o.r, rr)
	if err != nil || !stored || row.Scope != o.scope {
		return err
	}
	under, _, err := o.currentUnder(rr)
	if err != nil {
		return err
	}
	row.Preserved, row.PreservedBy = 0, 0
	if root.Outcome.Preserved {
		row.Preserved, row.PreservedBy = preservedCause(root.Outcome.Cause), uint8(root.Scheme)
	}
	if err := o.putRoot(rr, &row); err != nil {
		return err
	}
	if err := o.stamp(itemRef{rootRef: rr}); err != nil {
		return err
	}
	excluded := make(map[mediasource.NativeID]bool, len(items))
	for i := range items {
		excluded[items[i].Native] = items[i].Excluded
	}
	for _, ref := range under {
		if err := o.keep(ref, excluded); err != nil {
			return err
		}
	}
	return nil
}

// putRoot stores row for rr, marking the Unidentified page when the root
// its unidentified rows show changes.
func (o *observation) putRoot(rr rootRef, row *rootRow) error {
	old, had, err := o.s.t.roots.Get(o.r, rr)
	if err != nil {
		return err
	}
	if had && !sameRow(rootCodec, &old, row) {
		if err := o.s.t.unidentified.Scan(o.r, bolttable.Range{Prefix: appendRootRef(nil, rr)}, func([]byte, itemRef, []byte) (bool, error) {
			o.tx.Mark(MarkUnidentified)
			return false, nil
		}); err != nil {
			return err
		}
	}
	return o.s.t.roots.Put(o.tx, rr, row)
}

// keep stamps a preserved root's stored sighting at ref, its exclusion
// set as excluded lists it.
func (o *observation) keep(ref itemRef, excluded map[mediasource.NativeID]bool) error {
	sg, _, err := o.s.t.sightings.Get(o.r, ref)
	if err != nil {
		return err
	}
	if ex, listed := excluded[ref.Item]; listed && ex != sg.Excluded {
		sg.Excluded = ex
		if sg.Key != nil {
			o.touched[sg.Key.k] = struct{}{}
		}
		if err := o.s.t.sightings.Put(o.tx, ref, &sg); err != nil {
			return err
		}
	}
	return o.stamp(ref)
}

func (o *observation) stamp(ref itemRef) error {
	return o.s.t.stamps.Put(o.tx, ref, &stampRow{Pass: o.pass})
}

// observeItem stores one item's sighting: what plan carried follows the
// item (follow), a claim that still differs from the stored
// one is released, then the first claim rule that matches decides the new
// one. A sighting of an older scope proves nothing about this one, so
// this is a first sighting (currentSighting). A conflict or a duplicate
// stores it keyless.
func (o *observation) observeItem(ref itemRef, keyOf keyFunc, it *mediasource.Item, conflict, dup bool) error {
	old, had, err := o.currentSighting(ref)
	if err != nil {
		return err
	}
	next := o.nextSighting(it, &old, had, conflict)
	key, identified := keyOf(it)
	if identified && dup {
		next.Reason = uint8(mediasource.ReasonDuplicate)
	}
	identified = identified && !conflict && !dup
	if identified {
		next.Key = &rowKey{k: key}
		o.touched[key] = struct{}{}
		o.follow(ref, &old, had, key, it.VideoPath)
	}
	if err := o.releaseChanged(ref, had, &old, &next); err != nil {
		return err
	}
	if identified {
		keyed, err := o.claim(ref, key, it.VideoPath)
		if err != nil {
			return err
		}
		if !keyed {
			next.Key, next.Reason = nil, uint8(mediasource.ReasonDuplicate)
		}
	}
	if unidentifiedChanged(had, &old, &next) {
		o.tx.Mark(MarkUnidentified)
	}
	return o.s.t.sightings.Put(o.tx, ref, &next)
}

// nextSighting is the sighting it stores under this scope, replacing old
// when had. In a conflict it is fresh unless a sighting from before the
// conflict precedes it, and it keeps the key block took.
func (o *observation) nextSighting(it *mediasource.Item, old *sightingRow, had, conflict bool) sightingRow {
	next := sightingRowOf(it)
	next.Scope, next.Conflict = o.scope, conflict
	next.Fresh = conflict && (!had || old.Fresh)
	if conflict && had {
		next.Blocked = old.Blocked
	}
	return next
}

// releaseChanged releases old's claim when next, the sighting at ref
// replacing it, names another key or path. Under another key the old one
// is holdable, since its item is still reported.
func (o *observation) releaseChanged(ref itemRef, had bool, old, next *sightingRow) error {
	if !had || sameKey(old.Key, next.Key) && old.VideoPath == next.VideoPath {
		return nil
	}
	return o.release(ref, old, !sameKey(old.Key, next.Key))
}

// currentSighting is the sighting stored at ref under the current scope;
// one of an older scope is retired first and answers none.
func (o *observation) currentSighting(ref itemRef) (sightingRow, bool, error) {
	old, had, err := o.s.t.sightings.Get(o.r, ref)
	if err != nil || !had || old.Scope == o.scope {
		return old, had, err
	}
	return sightingRow{}, false, o.retireSighting(ref, &old, true)
}

// claim records an identified sighting through noVideo or attachOrOverlap,
// then ends a hold of k its claim replaced; keyed is false when the
// sighting is stored with no key.
func (o *observation) claim(ref itemRef, k media.Key, p string) (keyed bool, err error) {
	if p == "" {
		err = o.noVideo(ref, k)
		keyed = true
	} else {
		keyed, err = o.attachOrOverlap(ref, k, p)
	}
	if err != nil {
		return false, err
	}
	return keyed, o.endHold(k)
}

// unidentifiedChanged reports whether storing next over old makes an
// unidentified sighting appear, change or go.
func unidentifiedChanged(had bool, old, next *sightingRow) bool {
	if !had {
		return next.Key == nil
	}
	return (next.Key == nil || old.Key == nil) && !sameRow(sightingCodec, old, next)
}

func sameKey(a, b *rowKey) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.k == b.k
}

func sameRow[V any](c bolttable.Codec[V], a, b *V) bool {
	ab, aerr := c.Append(nil, a)
	bb, berr := c.Append(nil, b)
	return aerr == nil && berr == nil && bytes.Equal(ab, bb)
}

// release drops the claim the stored sighting old holds: its overlap row,
// and the key it attached or recorded with no video, which settle later
// keeps, hands on, holds (when holdable, as the item is still reported) or
// loses.
func (o *observation) release(ref itemRef, old *sightingRow, holdable bool) error {
	if _, err := o.s.t.overlaps.Delete(o.tx, ref); err != nil {
		return err
	}
	if old.Key == nil {
		return nil
	}
	k := old.Key.k
	rec, found, err := o.s.t.items.Get(o.r, k)
	if err != nil || !found || rec.Held || !rec.names(ref) {
		return err
	}
	if holdable {
		o.holdable[k] = holdRow{Source: ref.Source, Item: ref.Item, Variant: ref.Variant, VideoPath: old.VideoPath, Root: rec.Root, Scope: old.Scope, Inst: rec.Inst}
	}
	if rec.Inst != 0 {
		if err := o.detach(InstanceID(rec.Inst), k, ref); err != nil {
			return err
		}
		rec.Inst = 0
		if err := o.s.t.items.Put(o.tx, k, &rec); err != nil {
			return err
		}
	}
	o.released[k] = struct{}{}
	o.touched[k] = struct{}{}
	return nil
}

// detach removes k, which ref's claim held, from instance id; settle
// deletes it if it stays empty.
func (o *observation) detach(id InstanceID, k media.Key, ref itemRef) error {
	inst, found, err := o.s.t.instances.Get(o.r, id)
	if err != nil || !found {
		return err
	}
	keep := slices.DeleteFunc(slices.Clone(inst.Items), func(x rowKey) bool { return x.k == k })
	if len(keep) == len(inst.Items) {
		return nil
	}
	if err := o.s.checkUnpinned(o.r, id); err != nil {
		return err
	}
	if len(keep) == 0 {
		delete(o.attached, id)
	}
	o.emptied[id] = append(o.emptied[id], k)
	o.leaving[id] = append(o.leaving[id], ref)
	inst.Items = keep
	return o.s.t.instances.Put(o.tx, id, &inst)
}

// dropEmptied deletes, with its cascade, every instance a release emptied
// and no attach refilled, first touching the written subject of each root
// its keys were under, so the cascaded file records reach Written.
func (o *observation) dropEmptied() error {
	for id, keys := range o.emptied {
		if err := o.dropIfEmpty(id, keys); err != nil {
			return err
		}
	}
	return nil
}

// dropIfEmpty deletes instance id, which held keys, unless it has an item
// or a hold names it. One whose file a sighting that left it still
// reports is orphaned instead, so its managed files wait for a claim at
// its path.
func (o *observation) dropIfEmpty(id InstanceID, keys []media.Key) error {
	inst, found, err := o.s.t.instances.Get(o.r, id)
	if err != nil || !found || len(inst.Items) > 0 {
		return err
	}
	held, err := o.s.instanceHeld(o.r, id)
	if err != nil || held {
		return err
	}
	reported, err := o.stillReported(id, &inst)
	if err != nil {
		return err
	}
	if reported {
		if inst.Owner == "" {
			return nil
		}
		inst.Owner, inst.Orphaned = "", o.now
		return o.s.t.instances.Put(o.tx, id, &inst)
	}
	for _, k := range keys {
		o.tx.Touch(rootSubject(subjectWritten, k.Root()))
	}
	_, _, err = o.s.deleteInstance(o.tx, id)
	return err
}

// stillReported is whether a sighting whose claim left instance id still
// reports its file under its source's current scope.
func (o *observation) stillReported(id InstanceID, inst *instanceRow) (bool, error) {
	for _, ref := range o.leaving[id] {
		sg, had, err := o.s.t.sightings.Get(o.r, ref)
		if err != nil {
			return false, err
		}
		if !had || sg.VideoPath != inst.VideoPath || !sameFile(file{inst.Variant, inst.VideoPath}, file{ref.Variant, sg.VideoPath}) {
			continue
		}
		scope, err := o.s.scopeOf(o.r, ref.Source)
		if err != nil || sg.Scope == scope {
			return err == nil, err
		}
	}
	return false, nil
}

// noVideo claims k for a sighting reported with no video: the sighting
// provides k's item record unless the record names another source's
// sighting, an instance, or another sighting of this source stamped in the
// open pass.
func (o *observation) noVideo(ref itemRef, k media.Key) error {
	rec, found, err := o.s.t.items.Get(o.r, k)
	if err != nil {
		return err
	}
	if found && rec.Inst != 0 {
		// A no-video sighting never moves a record off an instance, an
		// ownerless one whose record names this sighting's ref included.
		return nil
	}
	if found && !rec.Held && !rec.names(ref) {
		if taken, err := o.heldElsewhere(&rec); err != nil || taken {
			return err
		}
	}
	return o.s.t.items.Put(o.tx, k, new(recordOf(ref, 0)))
}

// heldElsewhere reports whether rec, which names another sighting than the
// caller's, keeps its claim: it names another source's sighting, or one of
// this source's stamped in the open pass.
func (o *observation) heldElsewhere(rec *itemRow) (bool, error) {
	if rec.Source != o.src {
		return true, nil
	}
	st, found, err := o.s.t.stamps.Get(o.r, rec.ref())
	return found && st.Pass == o.pass, err
}

// attachOrOverlap attaches a key reported at video path p, or records its
// overlap with another live source. keyed is false when the sighting is
// stored with no key: a second path for a key this source already attached
// in the open pass.
func (o *observation) attachOrOverlap(ref itemRef, k media.Key, p string) (keyed bool, err error) {
	at, inst, atPath, err := o.fileAt(ref, k, p)
	if err != nil {
		return false, err
	}
	rec, found, err := o.s.t.items.Get(o.r, k)
	if err != nil {
		return false, err
	}
	held := found && rec.Inst != 0
	onAt := held && atPath && InstanceID(rec.Inst) == at
	owner, byKey, err := o.overlapOwner(&inst, atPath, &rec, held && !onAt)
	if err != nil {
		return false, err
	}
	if owner != "" {
		return true, o.overlap(ref, owner, k, byKey)
	}
	if held && !rec.names(ref) && rec.Source == o.src {
		taken, terr := o.heldElsewhere(&rec)
		if terr != nil {
			return false, terr
		}
		if taken {
			// Another sighting of this source attached k in the open pass:
			// at p it is the same file reported twice, which keeps its key
			// with no claim; at another path the sighting is stored with no
			// key, so nothing alternates over passes.
			return onAt, o.dropOverlap(ref)
		}
	}
	return true, o.attachKey(ref, k, p, at, &inst, atPath, &rec, held)
}

func (o *observation) dropOverlap(ref itemRef) error {
	_, err := o.s.t.overlaps.Delete(o.tx, ref)
	return err
}

// attachKey attaches k at p for the sighting at ref, releasing it from the
// instance that held it elsewhere (supersession), and records the claim.
func (o *observation) attachKey(ref itemRef, k media.Key, p string, at InstanceID, inst *instanceRow, atPath bool, rec *itemRow, held bool) error {
	id, err := o.attach(at, inst, atPath, k, file{ref.Variant, p})
	if err != nil {
		return err
	}
	if held && InstanceID(rec.Inst) != id {
		if err := o.detach(InstanceID(rec.Inst), k, rec.ref()); err != nil {
			return err
		}
	}
	if err := o.dropOverlap(ref); err != nil {
		return err
	}
	o.attached[id] = struct{}{}
	return o.s.t.items.Put(o.tx, k, new(recordOf(ref, id)))
}

// overlapOwner is the live source other than this one that owns the
// instance at the path, else the instance holding the key elsewhere; ""
// when neither.
func (o *observation) overlapOwner(inst *instanceRow, atPath bool, rec *itemRow, elsewhere bool) (owner media.SourceID, byKey bool, err error) {
	if atPath && inst.Owner != "" && inst.Owner != o.src {
		return inst.Owner, false, nil
	}
	if !elsewhere {
		return "", false, nil
	}
	holder, _, err := o.s.t.instances.Get(o.r, InstanceID(rec.Inst))
	if err != nil || holder.Owner == "" || holder.Owner == o.src {
		return "", false, err
	}
	return holder.Owner, true, nil
}

// fileAt is instanceAt for the file ref reports at p: an instance of this
// source at p holding another file by the file test, or one whose managed
// files k does not carry, is replaced first, and answers none.
func (o *observation) fileAt(ref itemRef, k media.Key, p string) (InstanceID, instanceRow, bool, error) {
	at, inst, atPath, err := o.instanceAt(p)
	if err != nil || !atPath || inst.Owner != o.src {
		return at, inst, atPath, err
	}
	if sameFile(file{inst.Variant, p}, file{ref.Variant, p}) {
		carried, err := o.carries(at, &inst, ref, k)
		if err != nil || carried {
			return at, inst, atPath, err
		}
	}
	return 0, instanceRow{}, false, o.replaceFile(at, &inst, k)
}

func (o *observation) instanceAt(p string) (InstanceID, instanceRow, bool, error) {
	id, _, found, err := o.s.t.byPath.Lookup(o.r, appendText(nil, p))
	if err != nil || !found {
		return 0, instanceRow{}, false, err
	}
	inst, found, err := o.s.t.instances.Get(o.r, id)
	return id, inst, found, err
}

// attach joins k to the instance at p, which this source owns, is
// claimed from no owner, or is created. A claimed ownerless instance keeps
// only the keys this write attaches at p; one orphaned past expireAfter
// expires first. A pinned instance is neither claimed nor given a key.
func (o *observation) attach(id InstanceID, inst *instanceRow, atPath bool, k media.Key, f file) (InstanceID, error) {
	p := f.path
	if atPath && (inst.Owner == "" || !slices.ContainsFunc(inst.Items, func(x rowKey) bool { return x.k == k })) {
		if err := o.s.checkUnpinned(o.r, id); err != nil {
			return 0, err
		}
	}
	if atPath && inst.Owner == "" && o.expired(inst) {
		if err := o.expire(id); err != nil {
			return 0, err
		}
		atPath = false
	}
	switch {
	case !atPath:
		next, err := o.s.t.instances.NextID(o.tx)
		if err != nil {
			return 0, err
		}
		id, *inst = InstanceID(next), instanceRow{VideoPath: p, Added: o.added}
	case inst.Owner == "":
		if err := o.releaseAll(id, inst); err != nil {
			return 0, err
		}
		inst.Items, inst.Orphaned = nil, time.Time{}
	}
	return id, o.takeFile(id, inst, k, f)
}

// takeFile puts k on instance id at f for this source.
func (o *observation) takeFile(id InstanceID, inst *instanceRow, k media.Key, f file) error {
	inst.Owner, inst.ReleaseName, inst.Variant = o.src, o.releaseName[f.path], f.variant
	if !slices.ContainsFunc(inst.Items, func(x rowKey) bool { return x.k == k }) {
		inst.Items = append(inst.Items, rowKey{k: k})
	}
	return o.s.t.instances.Put(o.tx, id, inst)
}

// releaseAll detaches every key of an ownerless instance being claimed;
// settle keeps, hands on or loses those this write does not attach again.
func (o *observation) releaseAll(id InstanceID, inst *instanceRow) error {
	for _, x := range inst.Items {
		if err := o.unlinkRecord(x.k, id); err != nil {
			return err
		}
	}
	return nil
}

// unlinkRecord clears k's item record's instance when it is id.
func (o *observation) unlinkRecord(k media.Key, id InstanceID) error {
	rec, found, err := o.s.t.items.Get(o.r, k)
	if err != nil || !found || InstanceID(rec.Inst) != id {
		return err
	}
	rec.Inst = 0
	o.released[k] = struct{}{}
	o.touched[k] = struct{}{}
	return o.s.t.items.Put(o.tx, k, &rec)
}

func (o *observation) expired(inst *instanceRow) bool {
	return o.now.Sub(inst.Orphaned) > expireAfter
}

// expire deletes an ownerless instance with its cascade; settle applies
// the key-loss rule to every key it held.
func (o *observation) expire(id InstanceID) error {
	row, found, err := o.s.deleteInstance(o.tx, id)
	if err != nil || !found {
		return err
	}
	for _, x := range row.Items {
		if err := o.unlinkRecord(x.k, id); err != nil {
			return err
		}
	}
	return nil
}

// overlap records that the sighting attaches nothing and names the live
// source owning its path or key.
func (o *observation) overlap(ref itemRef, owner media.SourceID, k media.Key, byKey bool) error {
	return o.s.t.overlaps.Put(o.tx, ref, &overlapRow{Owner: owner, Key: rowKey{k: k}, ByKey: byKey})
}

// settle holds every lost key its still-reported item released, deletes
// the instances left empty and named by no hold, then applies the key-loss
// rule (Store.handOn) to every other released key on its final state. Last
// it recomputes every other touched key's coverage, deleting only
// unconfigured pairs' locks.
func (o *observation) settle() error {
	lost, err := o.unheld()
	if err != nil {
		return err
	}
	if lost, err = o.hold(lost); err != nil {
		return err
	}
	if err := o.dropEmptied(); err != nil {
		return err
	}
	a := o.s.active.Load()
	if err := o.s.handOn(o.tx, a, lost); err != nil {
		return err
	}
	for _, k := range lost {
		delete(o.touched, k)
	}
	keys := slices.SortedFunc(maps.Keys(o.touched), func(x, y media.Key) int { return bytes.Compare(x.Bytes(), y.Bytes()) })
	for _, k := range keys {
		if err := o.s.recomputeKey(o.tx, a, k, false); err != nil {
			return err
		}
	}
	return nil
}

// unheld lists, in key order, the released keys whose record names no
// instance and whose named sighting no longer reports them with no video.
func (o *observation) unheld() ([]media.Key, error) {
	var lost []media.Key
	for k := range o.released {
		rec, found, err := o.s.t.items.Get(o.r, k)
		if err != nil {
			return nil, err
		}
		if !found || rec.Inst != 0 {
			continue
		}
		sg, named, err := o.s.t.sightings.Get(o.r, rec.ref())
		if err != nil {
			return nil, err
		}
		if !named || !sg.reportsNoVideo(k) {
			lost = append(lost, k)
		}
	}
	slices.SortFunc(lost, func(x, y media.Key) int { return bytes.Compare(x.Bytes(), y.Bytes()) })
	return lost, nil
}

func (o *observation) attachedIDs() []InstanceID {
	ids := make([]InstanceID, 0, len(o.attached))
	for id := range o.attached {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func (r *sightingRow) reportsNoVideo(k media.Key) bool {
	return r.Key != nil && r.Key.k == k && r.VideoPath == ""
}

func (r *itemRow) ref() itemRef {
	return itemRef{Source: r.Source, Root: r.Root.ref(), Item: r.Item, Variant: r.Variant}
}

func (r *itemRow) names(ref itemRef) bool { return r.ref() == ref }

func recordOf(ref itemRef, id InstanceID) itemRow {
	return itemRow{Source: ref.Source, Item: ref.Item, Variant: ref.Variant, Root: nativeRefRow{ID: ref.Root.ID, Kind: uint8(ref.Root.Kind)}, Inst: uint64(id)}
}
