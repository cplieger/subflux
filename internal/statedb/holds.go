package statedb

import (
	"github.com/cplieger/bolttable"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// hold holds every key of lost whose release left a hold to take and no
// live no-video sighting to hand it on, and answers the others. A held key
// keeps its coverage, locks and history and its file's instance (design
// 4.3); its record names no sighting, so no read, plan or write reaches it.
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
	rest := lost[:0:0]
	for _, k := range lost {
		h, ok := o.holdable[k]
		if _, heir := heirs[k]; !ok || heir {
			rest = append(rest, k)
			continue
		}
		if err := o.putHold(k, &h); err != nil {
			return nil, err
		}
		delete(o.touched, k)
	}
	return rest, nil
}

// putHold stores h for k with k's held record. h keeps its instance only
// while no other key is on it.
func (o *observation) putHold(k media.Key, h *holdRow) error {
	if h.Inst != 0 {
		inst, found, err := o.s.t.instances.Get(o.r, InstanceID(h.Inst))
		if err != nil {
			return err
		}
		if !found || len(inst.Items) > 0 {
			h.Inst = 0
		}
	}
	if err := o.s.t.holds.Put(o.tx, k, h); err != nil {
		return err
	}
	return o.s.t.items.Put(o.tx, k, &itemRow{Source: h.Source, Item: h.Item, Variant: h.Variant, Root: h.Root, Held: true})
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
		o.emptied[InstanceID(h.Inst)] = append(o.emptied[InstanceID(h.Inst)], k)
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
	var keys []media.Key
	var rows []holdRow
	if err := o.s.t.holds.Scan(o.r, bolttable.Range{}, func(k media.Key, h *holdRow) (bool, error) {
		if InstanceID(h.Inst) == id {
			keys, rows = append(keys, k), append(rows, *h)
		}
		return true, nil
	}); err != nil {
		return err
	}
	for i, k := range keys {
		rows[i].Inst = 0
		if err := o.s.t.holds.Put(o.tx, k, &rows[i]); err != nil {
			return err
		}
	}
	return nil
}

// instanceHeld is whether a hold names instance id.
func (s *Store) instanceHeld(r *bolttable.ReadTx, id InstanceID) (bool, error) {
	var held bool
	err := s.t.holds.Scan(r, bolttable.Range{}, func(_ media.Key, h *holdRow) (bool, error) {
		held = InstanceID(h.Inst) == id
		return !held, nil
	})
	return held, err
}
