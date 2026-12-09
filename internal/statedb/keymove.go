package statedb

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/cplieger/bolttable"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/subtitlefile"
)

// file is what the file test compares: the source's id for the file, ""
// when it gives none, and the video path.
type file struct {
	variant mediasource.NativeID
	path    string
}

// sameFile is the file test: equal Variants where both sides have one,
// else equal non-empty paths.
func sameFile(a, b file) bool {
	if a.variant != "" && b.variant != "" {
		return a.variant == b.variant
	}
	return a.path != "" && a.path == b.path
}

// follow carries the observed item's state to key and its file to p where
// the file test proves the same file: a key change of the sighting at ref,
// or of a current-scope hold of its native item, moves the old key's state
// to a free key, and a rename keeping the Variant moves the instance's
// path. It rewrites old to what was carried, so the caller releases none
// of it.
func (o *observation) follow(ref itemRef, old *sightingRow, had bool, key media.Key, p string) error {
	switch {
	case had && old.Key != nil && old.Key.k != key:
		moved, err := o.moveFromSighting(ref, old, key, p)
		if err != nil {
			return err
		}
		if moved {
			old.Key = &rowKey{k: key}
		}
	case !had || old.Key == nil:
		if err := o.moveFromHold(ref, key, p); err != nil {
			return err
		}
	}
	renamed, err := o.renameFile(ref, key, p)
	if renamed && had && sameKey(old.Key, &rowKey{k: key}) {
		old.VideoPath = p
	}
	return err
}

func (o *observation) moveFromSighting(ref itemRef, old *sightingRow, key media.Key, p string) (bool, error) {
	from := old.Key.k
	rec, found, err := o.s.t.items.Get(o.r, from)
	if err != nil || !found || rec.Held || !rec.names(ref) {
		return false, err
	}
	if !sameFile(file{ref.Variant, old.VideoPath}, file{ref.Variant, p}) {
		return false, nil
	}
	if free, err := o.keyFree(key); err != nil || !free {
		return false, err
	}
	return true, o.moveKey(from, key, new(recordOf(ref, InstanceID(rec.Inst))))
}

func (o *observation) moveFromHold(ref itemRef, key media.Key, p string) error {
	var keys []media.Key
	if err := o.s.t.holdsByItem.Scan(o.r, bolttable.Range{Prefix: holdItemPrefix(ref.rootRef, ref.Item)}, func(_ []byte, k media.Key, _ []byte) (bool, error) {
		keys = append(keys, k)
		return true, nil
	}); err != nil {
		return err
	}
	for _, from := range keys {
		h, found, err := o.s.t.holds.Get(o.r, from)
		if err != nil {
			return err
		}
		if !found || h.Scope != o.scope || !sameFile(file{h.Variant, h.VideoPath}, file{ref.Variant, p}) {
			continue
		}
		if from == key {
			return o.reclaimFile(key, new(recordOf(ref, InstanceID(h.Inst))))
		}
		if free, err := o.keyFree(key); err != nil || !free {
			return err
		}
		return o.moveKey(from, key, new(recordOf(ref, InstanceID(h.Inst))))
	}
	return nil
}

// reclaimFile ends key's hold for the same file returning under it, which
// takes back its instance with the managed files, wherever its path is now.
func (o *observation) reclaimFile(key media.Key, rec *itemRow) error {
	if _, err := o.s.t.holds.Delete(o.tx, key); err != nil {
		return err
	}
	return o.s.t.items.Put(o.tx, key, rec)
}

// keyFree is whether k has no record: no live claim and no hold, so state
// can move into it without merging two keys'.
func (o *observation) keyFree(k media.Key) (bool, error) {
	_, found, err := o.s.t.items.Get(o.r, k)
	return !found, err
}

// moveKey moves from's state to the free key to in one write: the record,
// as rec, its place on the instance, its coverage, locks and no-result
// memory, and its member in every download row, whose indexes follow.
func (o *observation) moveKey(from, to media.Key, rec *itemRow) error {
	if _, err := o.s.t.holds.Delete(o.tx, from); err != nil {
		return err
	}
	if err := o.s.t.items.Put(o.tx, to, rec); err != nil {
		return err
	}
	// Before the record goes: deleting it cascades to its no-result rows.
	if err := rekeyRows(o.tx, o.s.t.noResults, from.Bytes(), func(k noResultKey) noResultKey { k.Key = to; return k }); err != nil {
		return err
	}
	if _, err := o.s.t.items.Delete(o.tx, from); err != nil {
		return err
	}
	if err := o.rekeyInstance(InstanceID(rec.Inst), from, to); err != nil {
		return err
	}
	if err := rekeyRows(o.tx, o.s.t.coverage, from.Bytes(), func(media.Key) media.Key { return to }); err != nil {
		return err
	}
	if err := rekeyRows(o.tx, o.s.t.locks, from.Bytes(), func(k lockKey) lockKey { k.Key = to; return k }); err != nil {
		return err
	}
	if err := o.rekeyHistory(from, to); err != nil {
		return err
	}
	delete(o.touched, from)
	o.touched[to] = struct{}{}
	return nil
}

func (o *observation) rekeyInstance(id InstanceID, from, to media.Key) error {
	if id == 0 {
		return nil
	}
	inst, found, err := o.s.t.instances.Get(o.r, id)
	if err != nil || !found {
		return err
	}
	i := slices.IndexFunc(inst.Items, func(x rowKey) bool { return x.k == from })
	if i < 0 {
		return nil
	}
	inst.Items = slices.Clone(inst.Items)
	inst.Items[i] = rowKey{k: to}
	return o.s.t.instances.Put(o.tx, id, &inst)
}

func (o *observation) rekeyHistory(from, to media.Key) error {
	var seqs []uint64
	if err := o.s.t.itemHistory.Scan(o.r, bolttable.Range{Prefix: from.Bytes()}, func(_ []byte, seq uint64, _ []byte) (bool, error) {
		seqs = append(seqs, seq)
		return true, nil
	}); err != nil {
		return err
	}
	for _, seq := range seqs {
		row, found, err := o.s.t.downloads.Get(o.r, seq)
		if err != nil || !found {
			return err
		}
		row.Items = slices.Clone(row.Items)
		for i := range row.Items {
			if row.Items[i].k == from {
				row.Items[i] = rowKey{k: to}
			}
		}
		if err := o.s.t.downloads.Put(o.tx, seq, &row); err != nil {
			return err
		}
	}
	return nil
}

// rekeyRows moves every row of t under prefix to the key rekey gives it.
// All go before any is put back, so a new key equal to another row's old
// one is not deleted after its put.
func rekeyRows[K, V any](tx *bolttable.Tx, t *bolttable.Table[K, V], prefix []byte, rekey func(K) K) error {
	type row struct {
		k K
		v V
	}
	var rows []row
	if err := t.Scan(tx.Read(), bolttable.Range{Prefix: prefix}, func(k K, v *V) (bool, error) {
		rows = append(rows, row{k, *v})
		return true, nil
	}); err != nil {
		return err
	}
	for i := range rows {
		if _, err := t.Delete(tx, rows[i].k); err != nil {
			return err
		}
	}
	for i := range rows {
		if err := t.Put(tx, rekey(rows[i].k), &rows[i].v); err != nil {
			return err
		}
	}
	return nil
}

// renameFile moves the instance key's record names to p when the source
// reports its file, by an equal Variant, at a new path no instance holds.
// The managed files and baselines are renamed to the new video stem, as
// the app renames the subtitles beside a video it renames; one the app
// left under the old stem is then a record whose file is gone, which the
// next inventory drops.
func (o *observation) renameFile(ref itemRef, key media.Key, p string) (bool, error) {
	if ref.Variant == "" || p == "" {
		return false, nil
	}
	id, inst, found, err := o.fileOf(ref, key)
	if err != nil || !found || inst.Variant != ref.Variant || inst.VideoPath == p {
		return false, err
	}
	if _, _, taken, err := o.instanceAt(p); err != nil || taken {
		return false, err
	}
	if err := o.s.checkUnpinned(o.r, id); err != nil {
		return false, err
	}
	if err := o.restem(id, subtitlefile.Stem(filepath.Base(inst.VideoPath)), subtitlefile.Stem(filepath.Base(p))); err != nil {
		return false, err
	}
	inst.VideoPath, inst.ReleaseName = p, o.scene[p]
	return true, o.s.t.instances.Put(o.tx, id, &inst)
}

// restem renames instance id's managed files and baselines named for the
// video stem from to the same names under to.
func (o *observation) restem(id InstanceID, from, to string) error {
	if from == to {
		return nil
	}
	prefix := appendUint64(nil, uint64(id))
	rename := func(k fileKey) fileKey {
		if rest, ok := strings.CutPrefix(k.Name, from+"."); ok {
			k.Name = to + "." + rest
		}
		return k
	}
	if err := rekeyRows(o.tx, o.s.t.files, prefix, rename); err != nil {
		return err
	}
	return rekeyRows(o.tx, o.s.t.baselines, prefix, rename)
}

// fileOf is the instance of this source key's record names when that
// record is ref's live claim.
func (o *observation) fileOf(ref itemRef, key media.Key) (InstanceID, instanceRow, bool, error) {
	rec, found, err := o.s.t.items.Get(o.r, key)
	if err != nil || !found || rec.Held || rec.Inst == 0 || !rec.names(ref) {
		return 0, instanceRow{}, false, err
	}
	id := InstanceID(rec.Inst)
	inst, found, err := o.s.t.instances.Get(o.r, id)
	return id, inst, found && inst.Owner == o.src, err
}

// replaceFile deletes, with its managed files, src's instance id at the
// path where the source now reports another file: claiming is k, and every
// other key on it is held if settle finds it lost, since its item may
// report the new file too. Title state stays with each key.
func (o *observation) replaceFile(id InstanceID, inst *instanceRow, claiming media.Key) error {
	if err := o.s.checkUnpinned(o.r, id); err != nil {
		return err
	}
	for _, x := range inst.Items {
		if x.k != claiming {
			if err := o.holdableOn(x.k, inst.VideoPath); err != nil {
				return err
			}
		}
		if err := o.unlinkRecord(x.k, id); err != nil {
			return err
		}
	}
	if err := o.takeHeldFile(id); err != nil {
		return err
	}
	delete(o.attached, id)
	_, _, err := o.s.deleteInstance(o.tx, id)
	return err
}

// holdableOn records the hold k's live record takes, at path p and with no
// instance, if settle finds k lost.
func (o *observation) holdableOn(k media.Key, p string) error {
	rec, found, err := o.s.t.items.Get(o.r, k)
	if err != nil || !found || rec.Held {
		return err
	}
	sg, _, err := o.s.t.sightings.Get(o.r, rec.ref())
	if err != nil {
		return err
	}
	o.holdable[k] = holdRow{Source: rec.Source, Item: rec.Item, Variant: rec.Variant, VideoPath: p, Root: rec.Root, Scope: sg.Scope}
	return nil
}

// itemStamped is whether the open pass stamped ref's native item under
// another file of it.
func (o *observation) itemStamped(ref itemRef) (bool, error) {
	var stamped bool
	err := o.s.t.stamps.Scan(o.r, bolttable.Range{Prefix: holdItemPrefix(ref.rootRef, ref.Item)}, func(other itemRef, st *stampRow) (bool, error) {
		stamped = other != ref && st.Pass == o.pass
		return !stamped, nil
	})
	return stamped, err
}
