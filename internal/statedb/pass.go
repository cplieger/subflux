package statedb

import (
	"context"
	"slices"

	"github.com/cplieger/bolttable"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// PassID names one pass of one source. Zero is none.
type PassID uint64

// PassScope is what a pass covers: Roots nil is a whole pass over Kinds,
// every kind when Kinds is nil; any other Roots, empty included, is a change
// batch over those roots, whose Kinds must be nil. New marks a pass whose
// first sight of a file means a new video, not one the source had all along.
type PassScope struct {
	Roots []mediasource.NativeRef
	Kinds []media.Kind
	New   bool
}

// allKinds are the kinds a whole pass with no Kinds covers.
var allKinds = []media.Kind{media.Episode, media.Movie}

// CursorUpdate is what FinishPass does to the source's stored cursor; the
// zero value keeps it.
type CursorUpdate struct {
	replace    *StoredCursor
	invalidate bool
}

// KeepCursor leaves the stored cursor, or its absence, as it is.
func KeepCursor() CursorUpdate { return CursorUpdate{} }

// ReplaceCursor stores c, read from the Probe.Instance instance, as the
// checkpoint of kinds. Only a complete pass with every kind finished may
// replace, and a whole pass only when its Kinds cover kinds.
func ReplaceCursor(c mediasource.Cursor, instance string, kinds []media.Kind) CursorUpdate {
	return CursorUpdate{replace: &StoredCursor{Instance: instance, Kinds: slices.Clone(kinds), Cursor: c}}
}

// InvalidateCursor deletes the stored cursor, so the next pass is a walk.
func InvalidateCursor() CursorUpdate { return CursorUpdate{invalidate: true} }

// StoredCursor is the cursor a pass stored, with the instance it was read
// from and the kinds it is a checkpoint of.
type StoredCursor struct {
	Instance string
	Kinds    []media.Kind
	Cursor   mediasource.Cursor
}

// PassEnd is how a pass ended, for FinishPass.
type PassEnd struct {
	Cursor CursorUpdate
	// Keep lists the roots a complete whole pass could not read: none of
	// their rows retire, and their instances queue no Scan work. At most 32.
	Keep []mediasource.NativeRef
	// Unfinished lists the kinds of a complete whole pass's scope it could
	// not finish enumerating: none of their rows retire, none of their
	// instances queue Scan work, and the cursor cannot be replaced.
	Unfinished []media.Kind
}

// The refusals of a pass call.
var (
	ErrSourceInactive = errtext.New("the media source is not in the activation")
	ErrPassUnknown    = errtext.New("the pass is not the media source's open pass")
)

// maxKeep bounds FinishPass's keep: the roots one whole pass could not read.
const maxKeep = 32

// BeginPass opens a pass of src over scope, abandoning any open one.
func (s *Store) BeginPass(ctx context.Context, src media.SourceID, scope PassScope) (PassID, error) {
	if scope.Kinds != nil && scope.Roots != nil {
		return 0, errtext.New("a change batch names no kinds")
	}
	if err := checkKinds(scope.Kinds); err != nil {
		return 0, err
	}
	var roots []nativeRefRow
	if scope.Roots != nil {
		roots = make([]nativeRefRow, 0, len(scope.Roots))
		for _, r := range scope.Roots {
			if err := checkNativeRef(r); err != nil {
				return 0, err
			}
			roots = append(roots, nativeRefRow{ID: r.ID, Kind: uint8(r.Kind)})
		}
	}
	s.actMu.RLock()
	defer s.actMu.RUnlock()
	var id uint64
	err := s.write(ctx, "begin pass", s.db.update, func(tx *bolttable.Tx) (err error) {
		if !s.isActive(src) {
			return errtext.Errorf("%w: %s", ErrSourceInactive, errtext.Own(string(src)))
		}
		if id, err = s.t.passes.NextID(tx); err != nil {
			return err
		}
		return s.t.passes.Put(tx, src, &passRow{Pass: id, Roots: roots, Kinds: slices.Clone(scope.Kinds), New: scope.New})
	})
	return PassID(id), err
}

func (s *Store) isActive(src media.SourceID) bool {
	a := s.active.Load()
	if a == nil {
		return false
	}
	_, found := slices.BinarySearch(a.sources, src)
	return found
}

// openPass answers src's pass record when pass is its open pass and src is
// in the activation in force.
func (s *Store) openPass(r *bolttable.ReadTx, src media.SourceID, pass PassID) (passRow, error) {
	if !s.isActive(src) {
		return passRow{}, errtext.Errorf("%w: %s", ErrSourceInactive, errtext.Own(string(src)))
	}
	p, found, err := s.t.passes.Get(r, src)
	if err != nil {
		return passRow{}, err
	}
	if !found || PassID(p.Pass) != pass {
		return passRow{}, errtext.Errorf("%w: %s pass %d", ErrPassUnknown, errtext.Own(string(src)), pass)
	}
	return p, nil
}

// FinishPass closes src's open pass and returns the owners src's overlap
// rows name. Incomplete, it retires nothing. Complete, in one write, it
// retires what in scope the pass did not stamp, bar roots in end.Keep and
// kinds in end.Unfinished, a whole pass queues src's other instances of the
// finished kinds (seenCause), and instances ownerless over 30 days expire.
// Either way it applies end.Cursor. It refuses, writing nothing, a keep or
// unfinished kind for a batch or incomplete pass, an unfinished kind outside
// the scope, over 32 keeps, and a replaced cursor it cannot vouch for.
func (s *Store) FinishPass(ctx context.Context, src media.SourceID, pass PassID, complete bool, end PassEnd) ([]media.SourceID, error) {
	if len(end.Keep) > maxKeep {
		return nil, errtext.Errorf("a pass keeps at most %d roots, not %d", maxKeep, len(end.Keep))
	}
	if end.Keep != nil && !complete {
		return nil, errtext.New("an incomplete pass keeps no roots")
	}
	if end.Unfinished != nil && !complete {
		return nil, errtext.New("an incomplete pass names no unfinished kind")
	}
	if err := checkKinds(end.Unfinished); err != nil {
		return nil, err
	}
	row, err := end.cursorRow(complete)
	if err != nil {
		return nil, err
	}
	s.actMu.RLock()
	defer s.actMu.RUnlock()
	var owners []media.SourceID
	err = s.write(ctx, "finish pass", s.db.update, func(tx *bolttable.Tx) (ferr error) {
		owners, ferr = s.finishPass(tx, src, pass, complete, &end, row)
		return ferr
	})
	if err != nil {
		return nil, err
	}
	return owners, nil
}

// cursorRow is the row a replacing end stores, nil for any other end.
func (end *PassEnd) cursorRow(complete bool) (*cursorRow, error) {
	c := end.Cursor.replace
	switch {
	case c == nil:
		return nil, nil
	case !complete:
		return nil, errtext.New("an incomplete pass replaces no cursor")
	case end.Unfinished != nil:
		return nil, errtext.New("a pass with an unfinished kind replaces no cursor")
	case len(c.Kinds) == 0:
		return nil, errtext.New("a cursor is a checkpoint of at least one kind")
	}
	if err := checkKinds(c.Kinds); err != nil {
		return nil, err
	}
	b, err := c.Cursor.MarshalBinary()
	if err != nil {
		return nil, err
	}
	return &cursorRow{Cursor: b, Instance: c.Instance, Kinds: c.Kinds}, nil
}

func (s *Store) finishPass(tx *bolttable.Tx, src media.SourceID, pass PassID, complete bool, end *PassEnd, cursor *cursorRow) ([]media.SourceID, error) {
	p, err := s.openPass(tx.Read(), src, pass)
	if err != nil {
		return nil, err
	}
	if cerr := p.checkEnd(end, cursor); cerr != nil {
		return nil, cerr
	}
	if _, err = s.t.passes.Delete(tx, src); err != nil {
		return nil, err
	}
	if complete {
		finished := slices.DeleteFunc(slices.Clone(p.kinds()), func(k media.Kind) bool { return slices.Contains(end.Unfinished, k) })
		if cerr := s.completePass(tx, src, &p, end.Keep, finished); cerr != nil {
			return nil, cerr
		}
	}
	switch {
	case cursor != nil:
		err = s.t.cursors.Put(tx, src, cursor)
	case end.Cursor.invalidate:
		_, err = s.t.cursors.Delete(tx, src)
	}
	if err != nil {
		return nil, err
	}
	return s.overlapOwners(tx.Read(), src)
}

// checkEnd refuses an end the pass cannot vouch for: a batch's keep or
// unfinished kind, an unfinished kind outside the pass's kinds, and a
// walk's cursor covering a kind the walk left out.
func (p *passRow) checkEnd(end *PassEnd, cursor *cursorRow) error {
	if p.Roots != nil {
		if end.Keep != nil || end.Unfinished != nil {
			return errtext.New("a change batch keeps no roots and finishes every kind")
		}
		return nil
	}
	scope := p.kinds()
	for _, k := range end.Unfinished {
		if !slices.Contains(scope, k) {
			return errtext.Errorf("unfinished kind %d is outside the pass's kinds", k)
		}
	}
	if cursor != nil {
		for _, k := range cursor.Kinds {
			if !slices.Contains(scope, k) {
				return errtext.Errorf("a walk leaving out kind %d keeps the cursor covering it", k)
			}
		}
	}
	return nil
}

// kinds are the kinds the pass covers: a batch's roots may be of any.
func (p *passRow) kinds() []media.Kind {
	if p.Kinds == nil {
		return allKinds
	}
	return p.Kinds
}

func checkKinds(kinds []media.Kind) error {
	for _, k := range kinds {
		if k != media.Episode && k != media.Movie {
			return errtext.Errorf("kind %d is neither episode nor movie", k)
		}
	}
	return nil
}

func (s *Store) completePass(tx *bolttable.Tx, src media.SourceID, p *passRow, keep []mediasource.NativeRef, finished []media.Kind) error {
	o, oerr := s.newObservation(tx, src, p)
	if oerr != nil {
		return oerr
	}
	kept := make(map[mediasource.NativeRef]bool, len(keep))
	for _, r := range keep {
		kept[r] = true
	}
	if err := o.retire(p, kept, finished); err != nil {
		return err
	}
	if err := o.expireOrphans(); err != nil {
		return err
	}
	if err := o.settle(); err != nil {
		return err
	}
	// After settle, which may hold an older-scope key this walk retired.
	if err := o.releaseOlderHolds(p, kept, finished); err != nil {
		return err
	}
	if err := o.dropEmptied(); err != nil {
		return err
	}
	if p.Roots != nil || len(finished) == 0 {
		return nil
	}
	ids, err := o.ownedOutside(kept, finished)
	if err != nil {
		return err
	}
	return s.enqueue(tx, ids, seenCause(o.now))
}

// retire deletes every sighting and root record in the pass scope, of a
// whole pass's finished kinds, whose stamp is not this pass, outside the
// kept roots, releasing each claim.
func (o *observation) retire(p *passRow, kept map[mediasource.NativeRef]bool, finished []media.Kind) error {
	var stale []itemRef
	for _, prefix := range p.prefixes(o.src, finished) {
		if err := o.s.t.stamps.Scan(o.r, bolttable.Range{Prefix: prefix}, func(ref itemRef, st *stampRow) (bool, error) {
			if st.Pass != o.pass && !kept[ref.Root] {
				stale = append(stale, ref)
			}
			return true, nil
		}); err != nil {
			return err
		}
	}
	for _, ref := range stale {
		if err := o.retireOne(ref); err != nil {
			return err
		}
	}
	return nil
}

// prefixes are the stamp key prefixes the pass retires under: a whole
// pass's finished kinds, or a batch's roots.
func (p *passRow) prefixes(src media.SourceID, finished []media.Kind) [][]byte {
	var out [][]byte
	if p.Roots == nil {
		for _, k := range finished {
			out = append(out, kindPrefix(src, k))
		}
		return out
	}
	for _, r := range p.Roots {
		out = append(out, appendRootRef(nil, rootRef{Source: src, Root: r.ref()}))
	}
	return out
}

// kindPrefix is the stamp key prefix of src's rows of kind k.
func kindPrefix(src media.SourceID, k media.Kind) []byte {
	return append(appendText(nil, string(src)), byte(k))
}

func (o *observation) retireOne(ref itemRef) error {
	if _, err := o.s.t.stamps.Delete(o.tx, ref); err != nil {
		return err
	}
	if ref.Item == "" {
		// Leaving first lets the member left unblocked reclaim a held key.
		if err := o.leaveRoot(ref.rootRef); err != nil {
			return err
		}
		if err := o.dropHolds(appendRootRef(nil, ref.rootRef), func(*holdRow) bool { return true }); err != nil {
			return err
		}
		_, err := o.s.t.roots.Delete(o.tx, ref.rootRef)
		return err
	}
	old, found, gerr := o.s.t.sightings.Get(o.r, ref)
	if gerr != nil || !found {
		return gerr
	}
	still, serr := o.itemStamped(ref)
	if serr != nil {
		return serr
	}
	if err := o.retireSighting(ref, &old, still); err != nil {
		return err
	}
	_, err := o.s.t.sightings.Delete(o.tx, ref)
	return err
}

// retireSighting releases the claim of old, stored at ref, which the
// caller deletes or overwrites; holdable as release takes it.
func (o *observation) retireSighting(ref itemRef, old *sightingRow, holdable bool) error {
	if err := o.release(ref, old, holdable); err != nil {
		return err
	}
	if old.Key == nil {
		o.tx.Mark(MarkUnidentified)
	}
	return nil
}

// expireOrphans expires every ownerless instance orphaned more than
// expireAfter ago, skipping a pinned one, so recovery always finds it.
func (o *observation) expireOrphans() error {
	var ids []InstanceID
	if err := o.s.t.orphaned.Scan(o.r, bolttable.Range{To: appendTime(nil, o.now.Add(-expireAfter))}, func(_ []byte, id InstanceID, _ []byte) (bool, error) {
		pinned, err := o.s.pinned(o.r, id)
		if !pinned {
			ids = append(ids, id)
		}
		return err == nil, err
	}); err != nil {
		return err
	}
	for _, id := range ids {
		if err := o.expire(id); err != nil {
			return err
		}
	}
	return nil
}

// ownedOutside lists src's instances with an item recorded under a root of
// a finished kind and none under a kept or preserved root.
func (o *observation) ownedOutside(kept map[mediasource.NativeRef]bool, finished []media.Kind) ([]InstanceID, error) {
	kept, err := o.withPreserved(kept)
	if err != nil {
		return nil, err
	}
	var ids []InstanceID
	err = o.s.t.instances.Scan(o.r, bolttable.Range{}, func(id InstanceID, v *instanceRow) (bool, error) {
		if v.Owner != o.src || len(v.Items) == 0 {
			return true, nil
		}
		in, ierr := o.inFinished(v, kept, finished)
		if in {
			ids = append(ids, id)
		}
		return ierr == nil, ierr
	})
	return ids, err
}

// withPreserved is a copy of kept with every root of src marked preserved.
func (o *observation) withPreserved(kept map[mediasource.NativeRef]bool) (map[mediasource.NativeRef]bool, error) {
	out := make(map[mediasource.NativeRef]bool, len(kept))
	for r := range kept {
		out[r] = true
	}
	err := o.s.t.preserved.Scan(o.r, bolttable.Range{Prefix: appendText(nil, string(o.src))}, func(_ []byte, rr rootRef, _ []byte) (bool, error) {
		out[rr.Root] = true
		return true, nil
	})
	return out, err
}

// inFinished reports whether v has an item under a root of a finished kind
// and none under a kept root.
func (o *observation) inFinished(v *instanceRow, kept map[mediasource.NativeRef]bool, finished []media.Kind) (bool, error) {
	in := len(finished) == len(allKinds)
	for _, x := range v.Items {
		if len(kept) == 0 && in {
			break
		}
		rec, _, err := o.s.t.items.Get(o.r, x.k)
		if err != nil {
			return false, err
		}
		if kept[rec.Root.ref()] {
			return false, nil
		}
		in = in || slices.Contains(finished, media.Kind(rec.Root.Kind))
	}
	return in, nil
}

func (s *Store) overlapOwners(r *bolttable.ReadTx, src media.SourceID) ([]media.SourceID, error) {
	var owners []media.SourceID
	err := s.t.overlaps.Scan(r, bolttable.Range{Prefix: appendText(nil, string(src))}, func(_ itemRef, v *overlapRow) (bool, error) {
		if !slices.Contains(owners, v.Owner) {
			owners = append(owners, v.Owner)
		}
		return true, nil
	})
	slices.Sort(owners)
	return owners, err
}

// Unseen lists src's roots of kinds that pass, src's open pass, has not
// stamped: the roots a complete pass would retire unless observed first.
func (s *Store) Unseen(ctx context.Context, src media.SourceID, pass PassID, kinds []media.Kind) ([]mediasource.NativeRef, error) {
	if err := checkKinds(kinds); err != nil {
		return nil, err
	}
	var out []mediasource.NativeRef
	err := s.db.view(ctx, func(r *bolttable.ReadTx) error {
		if _, err := s.openPass(r, src, pass); err != nil {
			return err
		}
		for _, k := range kinds {
			if err := s.t.stamps.Scan(r, bolttable.Range{Prefix: kindPrefix(src, k)}, func(ref itemRef, st *stampRow) (bool, error) {
				if ref.Item == "" && PassID(st.Pass) != pass {
					out = append(out, ref.Root)
				}
				return true, nil
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DropCursor deletes src's stored cursor, which the source no longer
// serves, so a restart before the next walk does not poll from it. It
// refuses a source not in the activation with ErrSourceInactive.
func (s *Store) DropCursor(ctx context.Context, src media.SourceID) error {
	s.actMu.RLock()
	defer s.actMu.RUnlock()
	return s.write(ctx, "drop cursor", s.db.update, func(tx *bolttable.Tx) error {
		if !s.isActive(src) {
			return errtext.Errorf("%w: %s", ErrSourceInactive, errtext.Own(string(src)))
		}
		_, err := s.t.cursors.Delete(tx, src)
		return err
	})
}

// SourceCursor returns the cursor src's last replacing pass stored; false
// when none, or when a pass invalidated it since.
func (s *Store) SourceCursor(ctx context.Context, src media.SourceID) (StoredCursor, bool, error) {
	var c StoredCursor
	var found bool
	err := s.db.view(ctx, func(r *bolttable.ReadTx) error {
		row, ok, err := s.t.cursors.Get(r, src)
		if err != nil || !ok {
			return err
		}
		found = true
		c.Instance, c.Kinds = row.Instance, row.Kinds
		return c.Cursor.UnmarshalBinary(row.Cursor)
	})
	if err != nil {
		return StoredCursor{}, false, err
	}
	return c, found, nil
}

func (n nativeRefRow) ref() mediasource.NativeRef {
	return mediasource.NativeRef{ID: n.ID, Kind: media.Kind(n.Kind)}
}
