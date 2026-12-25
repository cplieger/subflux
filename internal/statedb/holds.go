package statedb

import (
	"github.com/cplieger/bolttable"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// hold holds every key of lost whose release left a hold to take and no
// live sighting to hand it on: a no-video one, left to handOn, or another
// source's at the held file's path, which takes it here (handTo); it
// answers the keys for handOn. A held key
// keeps its coverage, locks and history and its file's instance; its
// record names no sighting, so no read, plan or write reaches it.
func (o *observation) hold(lost []media.Key) ([]media.Key, error) {
	var holdable []media.Key
	for _, k := range lost {
		if _, ok := o.holdable[k]; ok {
			holdable = append(holdable, k)
		}
	}
	if len(holdable) == 0 {
		return lost, nil
	}
	heirs, err := o.s.noVideoSightings(o.r, holdable)
	if err != nil {
		return nil, err
	}
	claims, err := o.otherClaims(holdable)
	if err != nil {
		return nil, err
	}
	rest := lost[:0:0]
	for _, k := range lost {
		h, ok := o.holdable[k]
		_, heir := heirs[k]
		c, taken := claims[k]
		switch {
		case !ok || heir:
			rest = append(rest, k)
		case taken && c.sg.VideoPath == h.VideoPath:
			err = o.handTo(k, &h, &c)
		default:
			err = o.putHold(k, &h)
			delete(o.touched, k)
		}
		if err != nil {
			return nil, err
		}
	}
	return rest, nil
}

// putHold stores h for k with k's held record. h keeps its instance, so
// the instance and its managed files stay while any key or hold names it.
func (o *observation) putHold(k media.Key, h *holdRow) error {
	if h.Inst != 0 {
		_, found, err := o.s.t.instances.Get(o.r, InstanceID(h.Inst))
		if err != nil {
			return err
		}
		if !found {
			h.Inst = 0
		}
	}
	if err := o.s.t.holds.Put(o.tx, k, h); err != nil {
		return err
	}
	return o.s.t.items.Put(o.tx, k, &itemRow{Source: h.Source, Item: h.Item, Variant: h.Variant, Root: h.Root, Held: true})
}

// handTo gives k's record to c, another source's live claim of k at the
// held file's path, instead of holding it: the file's instance, with the
// managed files, becomes c's file when no key is left on it; else c's
// next observation attaches the key. Title state stays with k.
func (o *observation) handTo(k media.Key, h *holdRow, c *claim) error {
	id := InstanceID(0)
	if h.Inst != 0 {
		inst, found, err := o.s.t.instances.Get(o.r, InstanceID(h.Inst))
		if err != nil {
			return err
		}
		if found && len(inst.Items) == 0 {
			id = InstanceID(h.Inst)
			inst.Owner, inst.Items, inst.Variant, inst.ReleaseName = c.ref.Source, []rowKey{{k: k}}, c.ref.Variant, c.sg.ReleaseName
			if err := o.s.t.instances.Put(o.tx, id, &inst); err != nil {
				return err
			}
		}
	}
	if _, err := o.s.t.overlaps.Delete(o.tx, c.ref); err != nil {
		return err
	}
	return o.s.t.items.Put(o.tx, k, new(recordOf(c.ref, id)))
}

// endHold drops k's hold once a claim has replaced its held record, the
// held instance going with it unless the claim refilled it. The key's
// locks, coverage and history stay for the claim.
func (o *observation) endHold(k media.Key) error {
	h, found, err := o.s.t.holds.Get(o.r, k)
	if err != nil || !found {
		return err
	}
	rec, _, err := o.s.t.items.Get(o.r, k)
	if err != nil || rec.Held {
		return err
	}
	if _, err := o.s.t.holds.Delete(o.tx, k); err != nil {
		return err
	}
	o.dropHeldInstance(k, &h)
	return nil
}

// releaseHold ends k's hold with the key: its record, coverage and locks.
// Its history stays, as for any lost key.
func (o *observation) releaseHold(k media.Key, h *holdRow) error {
	if _, err := o.s.t.holds.Delete(o.tx, k); err != nil {
		return err
	}
	o.dropHeldInstance(k, h)
	delete(o.touched, k)
	return o.s.loseKey(o.tx, k)
}

// dropHeldInstance leaves h's instance to settle, which deletes it if it
// is still empty.
func (o *observation) dropHeldInstance(k media.Key, h *holdRow) {
	if h.Inst != 0 {
		id := InstanceID(h.Inst)
		o.emptied[id] = append(o.emptied[id], k)
		o.leaving[id] = append(o.leaving[id], itemRef{Source: h.Source, Root: h.Root.ref(), Item: h.Item, Variant: h.Variant})
	}
}

// dropHolds releases every hold under prefix of the holds' item index that
// drop selects.
func (o *observation) dropHolds(prefix []byte, drop func(*holdRow) bool) error {
	var keys []media.Key
	if err := o.s.t.holdsByItem.Scan(o.r, bolttable.Range{Prefix: prefix}, func(_ []byte, k media.Key, _ []byte) (bool, error) {
		keys = append(keys, k)
		return true, nil
	}); err != nil {
		return err
	}
	for _, k := range keys {
		h, found, err := o.s.t.holds.Get(o.r, k)
		if err != nil {
			return err
		}
		if found && drop(&h) {
			if err := o.releaseHold(k, &h); err != nil {
				return err
			}
		}
	}
	return nil
}

// releaseOlderHolds releases, in the pass's scope and outside the kept
// roots, every hold of an older scope than src's: a walk that did not
// reclaim it proves its key gone from the source's current instance.
func (o *observation) releaseOlderHolds(p *passRow, kept map[mediasource.NativeRef]bool, finished []media.Kind) error {
	for _, prefix := range p.prefixes(o.src, finished) {
		if err := o.dropHolds(prefix, func(h *holdRow) bool { return h.Scope != o.scope && !kept[h.Root.ref()] }); err != nil {
			return err
		}
	}
	return nil
}

// takeHeldFile clears the instance of every hold naming id, whose file
// another key now takes.
func (o *observation) takeHeldFile(id InstanceID) error {
	keys, err := o.s.holdsOn(o.r, id)
	if err != nil {
		return err
	}
	for _, k := range keys {
		h, found, err := o.s.t.holds.Get(o.r, k)
		if err != nil {
			return err
		}
		if !found {
			continue
		}
		h.Inst = 0
		if err := o.s.t.holds.Put(o.tx, k, &h); err != nil {
			return err
		}
	}
	return nil
}

// holdsOn is the keys of the holds naming instance id.
func (s *Store) holdsOn(r *bolttable.ReadTx, id InstanceID) ([]media.Key, error) {
	var keys []media.Key
	err := s.t.holdsByInst.Scan(r, bolttable.Range{Prefix: appendUint64(nil, uint64(id))}, func(_ []byte, k media.Key, _ []byte) (bool, error) {
		keys = append(keys, k)
		return true, nil
	})
	return keys, err
}

// instanceHeld is whether a hold names instance id.
func (s *Store) instanceHeld(r *bolttable.ReadTx, id InstanceID) (bool, error) {
	var held bool
	err := s.t.holdsByInst.Scan(r, bolttable.Range{Prefix: appendUint64(nil, uint64(id))}, func([]byte, media.Key, []byte) (bool, error) {
		held = true
		return false, nil
	})
	return held, err
}
