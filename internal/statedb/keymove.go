package statedb

import (
	"bytes"
	"path/filepath"
	"slices"
	"strconv"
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

// followed is what the plan carried for one reported item: its old key's
// state to the item's key, and its instance to the item's path.
type followed struct{ keyed, renamed bool }

// keyMove carries from's state to to, whose record becomes rec; a reclaim
// is to's own hold, which the claim rules end. left is the instance of a
// hold the item, now with no video, leaves to settle.
type keyMove struct {
	path    string
	ref     itemRef
	rec     itemRow
	from    media.Key
	to      media.Key
	left    InstanceID
	reclaim bool
}

// plan resolves a whole root report before any claim is stored, so no
// outcome depends on listing order: it retires the superseded files of
// reported items, then, all at once, moves each instance a rename keeps by
// Variant to its new path and each key whose item passes the file test
// to its new key. A move to a key two items want, to one still occupied
// after every other move, or from one another source still claims is not
// made: the file keeps its managed files under the new key, and the old
// key's title state stays.
func (o *observation) plan(rr rootRef, keyOf keyFunc, items []mediasource.Item, conflict bool, dup []bool) error {
	if err := o.retireSuperseded(rr, items); err != nil {
		return err
	}
	var moves []keyMove
	retired := o.holdableByItem()
	for i := range items {
		it := &items[i]
		key, identified := keyOf(it)
		if !identified || conflict || dup[i] {
			continue
		}
		ref := itemRef{rootRef: rr, Item: it.Native, Variant: it.Variant}
		m, found, err := o.source(ref, key, it.VideoPath, retired[nativeItem{it.Native, rr}])
		if err != nil {
			return err
		}
		if found {
			moves = append(moves, m)
		}
	}
	// Renames follow the file test alone, so a refused key move still
	// takes its file's instance to the new path.
	if err := o.renameAll(moves); err != nil {
		return err
	}
	moves, err := o.accept(moves)
	if err != nil {
		return err
	}
	return o.moveKeys(moves)
}

// retireSuperseded retires every sighting under rr of a reported native
// item whose file the report no longer lists, of any scope; its key is
// holdable, as its item is still reported.
func (o *observation) retireSuperseded(rr rootRef, items []mediasource.Item) error {
	listed := make(map[itemRef]bool, len(items))
	reported := make(map[mediasource.NativeID]bool, len(items))
	for i := range items {
		listed[itemRef{rootRef: rr, Item: items[i].Native, Variant: items[i].Variant}] = true
		reported[items[i].Native] = true
	}
	var refs []itemRef
	var rows []sightingRow
	if err := o.s.t.sightings.Scan(o.r, bolttable.Range{Prefix: appendRootRef(nil, rr)}, func(ref itemRef, sg *sightingRow) (bool, error) {
		if reported[ref.Item] && !listed[ref] {
			refs, rows = append(refs, ref), append(rows, *sg)
		}
		return true, nil
	}); err != nil {
		return err
	}
	for i, ref := range refs {
		if err := o.retireSighting(ref, &rows[i], true); err != nil {
			return err
		}
		if _, err := o.s.t.sightings.Delete(o.tx, ref); err != nil {
			return err
		}
		if _, err := o.s.t.stamps.Delete(o.tx, ref); err != nil {
			return err
		}
	}
	return nil
}

// nativeItem is one native item of a root.
type nativeItem struct {
	item mediasource.NativeID
	rr   rootRef
}

// holdableByItem is the keys this write made holdable, by native item and
// in key order, so the plan looks up each item's once.
func (o *observation) holdableByItem() map[nativeItem][]media.Key {
	out := map[nativeItem][]media.Key{}
	for k, h := range o.holdable {
		ni := nativeItem{h.Item, rootRef{Source: h.Source, Root: h.Root.ref()}}
		out[ni] = append(out[ni], k)
	}
	for _, keys := range out {
		slices.SortFunc(keys, func(x, y media.Key) int { return bytes.Compare(x.Bytes(), y.Bytes()) })
	}
	return out
}

// source is the state the item ref reports at p, under key, carries: its
// current-scope sighting's claim on the same file, else a current-scope
// hold of its native item on the same file, which key itself reclaims;
// retired are the keys this write made holdable for the native item.
func (o *observation) source(ref itemRef, key media.Key, p string, retired []media.Key) (keyMove, bool, error) {
	m := keyMove{ref: ref, to: key, path: p}
	sg, had, err := o.s.t.sightings.Get(o.r, ref)
	if err != nil {
		return m, false, err
	}
	if had && sg.Scope == o.scope && sg.Key != nil {
		rec, found, err := o.s.t.items.Get(o.r, sg.Key.k)
		if err != nil || !found || rec.Held || !rec.names(ref) || !sameFile(file{ref.Variant, sg.VideoPath}, file{ref.Variant, p}) {
			return m, false, err
		}
		m.from, m.rec = sg.Key.k, recordOf(ref, InstanceID(rec.Inst))
		return m, true, nil
	}
	return o.fromHold(&m, retired)
}

// fromHold is m from a current-scope hold of m's native item on the same
// file: m's key's own, else one this write's retirement of the item's
// other Variants made, else an older stored one, so a source that starts
// or stops giving Variants keeps the state the file held last.
func (o *observation) fromHold(m *keyMove, retired []media.Key) (keyMove, bool, error) {
	ref, key, p := m.ref, m.to, m.path
	keys := slices.Clone(retired)
	if err := o.s.t.holdsByItem.Scan(o.r, bolttable.Range{Prefix: holdItemPrefix(ref.rootRef, ref.Item)}, func(_ []byte, k media.Key, _ []byte) (bool, error) {
		keys = append(keys, k)
		return true, nil
	}); err != nil {
		return *m, false, err
	}
	if i := slices.Index(keys, key); i > 0 {
		keys = slices.Insert(slices.Delete(keys, i, i+1), 0, key)
	}
	for _, from := range keys {
		h, found := o.holdable[from]
		if !found {
			var err error
			if h, found, err = o.s.t.holds.Get(o.r, from); err != nil {
				return *m, false, err
			}
		}
		if found && h.Scope == o.scope && sameFile(file{h.Variant, h.VideoPath}, file{ref.Variant, p}) {
			m.from, m.rec, m.reclaim = from, recordOf(ref, InstanceID(h.Inst)), from == key
			if p == "" {
				m.rec.Inst, m.left = 0, InstanceID(h.Inst)
			}
			return *m, true, nil
		}
	}
	return *m, false, nil
}

// accept drops each move the plan cannot make: to a key two items want,
// from a key two items would take, from one another live sighting still
// claims (another source's at a video, any with none), or to a key with a
// record no accepted move takes away.
func (o *observation) accept(moves []keyMove) ([]keyMove, error) {
	wanted, taken := map[media.Key]int{}, map[media.Key]int{}
	var froms []media.Key
	for i := range moves {
		wanted[moves[i].to]++
		taken[moves[i].from]++
		if moves[i].from != moves[i].to {
			froms = append(froms, moves[i].from)
		}
	}
	claimed, err := o.liveClaims(froms)
	if err != nil {
		return nil, err
	}
	ok := make([]bool, len(moves))
	occupied := map[media.Key]bool{}
	for i := range moves {
		m := &moves[i]
		if m.from == m.to {
			ok[i] = m.reclaim || wanted[m.to] == 1
			continue
		}
		_, live := claimed[m.from]
		ok[i] = wanted[m.to] == 1 && taken[m.from] == 1 && !live
		_, found, err := o.s.t.items.Get(o.r, m.to)
		if err != nil {
			return nil, err
		}
		occupied[m.to] = found
	}
	dropOccupied(moves, ok, occupied)
	out := moves[:0:0]
	for i := range moves {
		if ok[i] {
			out = append(out, moves[i])
		}
	}
	return out, nil
}

// dropOccupied clears ok for each accepted move into an occupied key no
// accepted move leaves. A dropped move keeps its own key occupied, so the
// accepted move into that key is dropped next.
func dropOccupied(moves []keyMove, ok []bool, occupied map[media.Key]bool) {
	leaving := map[media.Key]bool{}
	into := map[media.Key]int{}
	for i := range moves {
		if ok[i] && moves[i].from != moves[i].to {
			leaving[moves[i].from] = true
			into[moves[i].to] = i
		}
	}
	var queue []int
	for i := range moves {
		if ok[i] && moves[i].from != moves[i].to && occupied[moves[i].to] && !leaving[moves[i].to] {
			queue = append(queue, i)
		}
	}
	for len(queue) > 0 {
		i := queue[0]
		queue = queue[1:]
		if !ok[i] {
			continue
		}
		ok[i] = false
		from := moves[i].from
		delete(leaving, from)
		if j, waiting := into[from]; waiting && ok[j] && occupied[from] {
			queue = append(queue, j)
		}
	}
}

// liveClaims is otherClaims of keys with every live no-video claim added.
func (o *observation) liveClaims(keys []media.Key) (map[media.Key]claim, error) {
	if len(keys) == 0 {
		return map[media.Key]claim{}, nil
	}
	claimed, err := o.otherClaims(keys)
	if err != nil {
		return nil, err
	}
	heirs, err := o.s.noVideoSightings(o.r, keys)
	if err != nil {
		return nil, err
	}
	for k, h := range heirs {
		claimed[k] = claim{ref: h.ref()}
	}
	return claimed, nil
}

// claim is a live sighting that keeps a key from moving: another
// source's at a video, or any with no video.
type claim struct {
	ref itemRef
	sg  sightingRow
}

// otherClaims answers, for each of keys, the first live sighting of
// another source that claims it at a video path: one stored with an
// overlap row naming this source as the key's or path's owner.
func (o *observation) otherClaims(keys []media.Key) (map[media.Key]claim, error) {
	out := map[media.Key]claim{}
	for _, k := range keys {
		var refs []itemRef
		if err := o.s.t.overlapsBy.Scan(o.r, bolttable.Range{Prefix: overlapPrefix(o.src, k)}, func(_ []byte, ref itemRef, _ []byte) (bool, error) {
			refs = append(refs, ref)
			return true, nil
		}); err != nil {
			return nil, err
		}
		for _, ref := range refs {
			c, ok, err := o.liveClaim(ref, k)
			if err != nil {
				return nil, err
			}
			if ok {
				out[k] = c
				break
			}
		}
	}
	return out, nil
}

// liveClaim is ref's sighting when it claims k at a video under its
// source's current scope.
func (o *observation) liveClaim(ref itemRef, k media.Key) (claim, bool, error) {
	sg, found, err := o.s.t.sightings.Get(o.r, ref)
	if err != nil || !found || sg.Key == nil || sg.VideoPath == "" || sg.Key.k != k {
		return claim{}, false, err
	}
	scope, err := o.s.scopeOf(o.r, ref.Source)
	return claim{sg: sg, ref: ref}, err == nil && sg.Scope == scope, err
}

// rename is an instance the plan moves to a new path.
type rename struct {
	from string
	to   string
	ref  itemRef
	id   InstanceID
}

// renameAll moves to its item's path every instance of this source a
// move names whose Variant the item keeps at a new path. All
// leave their paths before any takes its new one, so files trading or
// chaining paths in one report keep their state; an instance of this
// source at a new path that no rename frees holds another file and is
// replaced, and one of another source keeps the path.
func (o *observation) renameAll(moves []keyMove) error {
	rs, err := o.renames(moves)
	if err != nil {
		return err
	}
	if rs, err = o.unblocked(rs); err != nil {
		return err
	}
	if err := o.freePaths(rs); err != nil {
		return err
	}
	for i := range rs {
		if err := o.setPath(rs[i].id, "\x00"+strconv.FormatUint(uint64(rs[i].id), 10)); err != nil {
			return err
		}
	}
	moved := make(map[InstanceID]bool, len(rs))
	for _, r := range rs {
		f := o.followed[r.ref]
		f.renamed = true
		o.followed[r.ref] = f
		if moved[r.id] {
			continue // another episode of the same file
		}
		moved[r.id] = true
		if err := o.restem(r.id, subtitlefile.Stem(filepath.Base(r.from)), subtitlefile.Stem(filepath.Base(r.to))); err != nil {
			return err
		}
		if err := o.setPath(r.id, r.to); err != nil {
			return err
		}
	}
	return nil
}

// renames are the instances of this source moves name whose Variant the
// item keeps at a new path.
func (o *observation) renames(moves []keyMove) ([]rename, error) {
	var rs []rename
	for i := range moves {
		m := &moves[i]
		id := InstanceID(m.rec.Inst)
		if id == 0 || m.ref.Variant == "" || m.path == "" {
			continue
		}
		inst, found, err := o.s.t.instances.Get(o.r, id)
		if err != nil {
			return nil, err
		}
		if found && inst.Owner == o.src && inst.Variant == m.ref.Variant && inst.VideoPath != m.path {
			rs = append(rs, rename{ref: m.ref, id: id, from: inst.VideoPath, to: m.path})
		}
	}
	return rs, nil
}

// unblocked are the renames into no other source's file. A blocked one
// stays where it is, and so holds its own old path.
func (o *observation) unblocked(rs []rename) ([]rename, error) {
	out := rs[:0:0]
	for _, r := range rs {
		_, inst, taken, err := o.instanceAt(r.to)
		if err != nil {
			return nil, err
		}
		if !taken || inst.Owner == o.src {
			out = append(out, r)
		}
	}
	return out, nil
}

// freePaths replaces this source's instances holding a new path none of rs
// frees by leaving it.
func (o *observation) freePaths(rs []rename) error {
	moving := make(map[InstanceID]bool, len(rs))
	for _, r := range rs {
		moving[r.id] = true
	}
	for _, r := range rs {
		at, inst, taken, err := o.instanceAt(r.to)
		if err != nil {
			return err
		}
		if taken && !moving[at] {
			if err := o.replaceFile(at, &inst, media.Key{}); err != nil {
				return err
			}
		}
		if err := o.s.checkUnpinned(o.r, r.id); err != nil {
			return err
		}
	}
	return nil
}

func (o *observation) setPath(id InstanceID, p string) error {
	inst, found, err := o.s.t.instances.Get(o.r, id)
	if err != nil || !found {
		return err
	}
	inst.VideoPath = p
	if !strings.HasPrefix(p, "\x00") {
		inst.ReleaseName = o.releaseName[p]
	}
	return o.s.t.instances.Put(o.tx, id, &inst)
}

// restem renames instance id's managed files and baselines named for the
// video stem from to the same names under to, as the app renames the
// subtitles beside a renamed video. A name whose new name another name
// also takes, renamed or kept, keeps its name, so no row overwrites
// another; the next inventory follows or drops it.
func (o *observation) restem(id InstanceID, from, to string) error {
	if from == to {
		return nil
	}
	prefix := appendUint64(nil, uint64(id))
	next := func(name string) string {
		if rest, ok := strings.CutPrefix(name, from+"."); ok {
			return to + "." + rest
		}
		return name
	}
	taken := map[string]int{}
	if err := o.s.t.files.Scan(o.r, bolttable.Range{Prefix: prefix}, func(k fileKey, _ *fileRow) (bool, error) {
		taken[next(k.Name)]++
		return true, nil
	}); err != nil {
		return err
	}
	rename := func(k fileKey) fileKey {
		if n := next(k.Name); taken[n] == 1 {
			k.Name = n
		}
		return k
	}
	if err := rekeyRows(o.tx, o.s.t.files, prefix, rename); err != nil {
		return err
	}
	return rekeyRows(o.tx, o.s.t.baselines, prefix, rename)
}

// endMovedHolds deletes each move's old hold and answers the new key of
// each key that changes, with the old keys' prefixes.
func (o *observation) endMovedHolds(moves []keyMove) (to map[media.Key]media.Key, prefixes [][]byte, err error) {
	to = map[media.Key]media.Key{}
	for i := range moves {
		if _, err := o.s.t.holds.Delete(o.tx, moves[i].from); err != nil {
			return nil, nil, err
		}
		if moves[i].from != moves[i].to {
			to[moves[i].from] = moves[i].to
			prefixes = append(prefixes, moves[i].from.Bytes())
		}
	}
	return to, prefixes, nil
}

// moveKeys makes every move in one step: each old key's record, place on
// its instance, coverage, locks, no-result memory and member in every
// download row, whose indexes follow, go to its new key. A reclaim is left
// to the claim rules, which end its hold only once they store a record
// the instance agrees with. All rows are read and removed before any is
// put back, so keys trading or chaining in one report land as the report
// says. An instance a pending write pins refuses the observation, which
// the next pass repeats.
func (o *observation) moveKeys(moves []keyMove) error {
	moves = slices.DeleteFunc(slices.Clone(moves), func(m keyMove) bool { return m.from == m.to })
	to, prefixes, err := o.endMovedHolds(moves)
	if err != nil {
		return err
	}
	rekey := func(k media.Key) media.Key {
		if n, ok := to[k]; ok {
			return n
		}
		return k
	}
	noResults, err := gather(o.r, o.s.t.noResults, prefixes)
	if err != nil {
		return err
	}
	for from := range to {
		// Deleting a record cascades to its no-result rows.
		if _, err := o.s.t.items.Delete(o.tx, from); err != nil {
			return err
		}
	}
	if err := o.putMoved(moves); err != nil {
		return err
	}
	if err := putAll(o.tx, o.s.t.noResults, noResults, func(k noResultKey) noResultKey { k.Key = rekey(k.Key); return k }); err != nil {
		return err
	}
	if err := o.rekeyTitleRows(prefixes, rekey); err != nil {
		return err
	}
	if err := o.rekeyInstances(moves, rekey); err != nil {
		return err
	}
	for from, n := range to {
		delete(o.touched, from)
		o.touched[n] = struct{}{}
	}
	return nil
}

// putMoved puts each move's record at its new key, leaves the instance a
// move left to settle, and notes the item's key as followed.
func (o *observation) putMoved(moves []keyMove) error {
	for i := range moves {
		if err := o.s.t.items.Put(o.tx, moves[i].to, &moves[i].rec); err != nil {
			return err
		}
		if id := moves[i].left; id != 0 {
			o.emptied[id] = append(o.emptied[id], moves[i].from)
			o.leaving[id] = append(o.leaving[id], moves[i].ref)
		}
		f := o.followed[moves[i].ref]
		f.keyed = true
		o.followed[moves[i].ref] = f
	}
	return nil
}

// rekeyTitleRows moves the coverage, locks and download members under
// prefixes to the keys rekey gives them.
func (o *observation) rekeyTitleRows(prefixes [][]byte, rekey func(media.Key) media.Key) error {
	coverage, err := gather(o.r, o.s.t.coverage, prefixes)
	if err != nil {
		return err
	}
	locks, err := gather(o.r, o.s.t.locks, prefixes)
	if err != nil {
		return err
	}
	if err := replaceAll(o.tx, o.s.t.coverage, coverage, rekey); err != nil {
		return err
	}
	if err := replaceAll(o.tx, o.s.t.locks, locks, func(k lockKey) lockKey { k.Key = rekey(k.Key); return k }); err != nil {
		return err
	}
	return o.rekeyHistory(prefixes, rekey)
}

func (o *observation) rekeyInstances(moves []keyMove, rekey func(media.Key) media.Key) error {
	seen := map[InstanceID]bool{0: true}
	for i := range moves {
		id := InstanceID(moves[i].rec.Inst)
		if seen[id] {
			continue
		}
		seen[id] = true
		if err := o.rekeyInstance(id, rekey); err != nil {
			return err
		}
	}
	return nil
}

func (o *observation) rekeyInstance(id InstanceID, rekey func(media.Key) media.Key) error {
	inst, found, err := o.s.t.instances.Get(o.r, id)
	if err != nil || !found {
		return err
	}
	items := make([]rowKey, len(inst.Items))
	for j, x := range inst.Items {
		items[j] = rowKey{k: rekey(x.k)}
	}
	if slices.Equal(items, inst.Items) {
		return nil
	}
	if err := o.s.checkUnpinned(o.r, id); err != nil {
		return err
	}
	inst.Items = items
	return o.s.t.instances.Put(o.tx, id, &inst)
}

func (o *observation) rekeyHistory(prefixes [][]byte, rekey func(media.Key) media.Key) error {
	seqs, err := o.historyUnder(prefixes)
	if err != nil {
		return err
	}
	for _, seq := range seqs {
		row, found, err := o.s.t.downloads.Get(o.r, seq)
		if err != nil || !found {
			return err
		}
		row.Items = slices.Clone(row.Items)
		for i := range row.Items {
			row.Items[i] = rowKey{k: rekey(row.Items[i].k)}
		}
		if err := o.s.t.downloads.Put(o.tx, seq, &row); err != nil {
			return err
		}
	}
	return nil
}

// historyUnder is the downloads of the keys under prefixes, each once.
func (o *observation) historyUnder(prefixes [][]byte) ([]uint64, error) {
	var seqs []uint64
	seen := map[uint64]bool{}
	for _, p := range prefixes {
		if err := o.s.t.itemHistory.Scan(o.r, bolttable.Range{Prefix: p}, func(_ []byte, seq uint64, _ []byte) (bool, error) {
			if !seen[seq] {
				seen[seq] = true
				seqs = append(seqs, seq)
			}
			return true, nil
		}); err != nil {
			return nil, err
		}
	}
	return seqs, nil
}

type kv[K, V any] struct {
	k K
	v V
}

// gather reads every row of t under each of prefixes.
func gather[K, V any](r *bolttable.ReadTx, t *bolttable.Table[K, V], prefixes [][]byte) ([]kv[K, V], error) {
	var rows []kv[K, V]
	for _, p := range prefixes {
		if err := t.Scan(r, bolttable.Range{Prefix: p}, func(k K, v *V) (bool, error) {
			rows = append(rows, kv[K, V]{k, *v})
			return true, nil
		}); err != nil {
			return nil, err
		}
	}
	return rows, nil
}

// replaceAll deletes rows from t, then puts each back under the key rekey
// gives it, so a new key equal to another row's old one survives.
func replaceAll[K, V any](tx *bolttable.Tx, t *bolttable.Table[K, V], rows []kv[K, V], rekey func(K) K) error {
	for i := range rows {
		if _, err := t.Delete(tx, rows[i].k); err != nil {
			return err
		}
	}
	return putAll(tx, t, rows, rekey)
}

func putAll[K, V any](tx *bolttable.Tx, t *bolttable.Table[K, V], rows []kv[K, V], rekey func(K) K) error {
	for i := range rows {
		if err := t.Put(tx, rekey(rows[i].k), &rows[i].v); err != nil {
			return err
		}
	}
	return nil
}

// rekeyRows moves every row of t under prefix to the key rekey gives it.
func rekeyRows[K, V any](tx *bolttable.Tx, t *bolttable.Table[K, V], prefix []byte, rekey func(K) K) error {
	rows, err := gather(tx.Read(), t, [][]byte{prefix})
	if err != nil {
		return err
	}
	return replaceAll(tx, t, rows, rekey)
}

// follow rewrites old, the sighting at ref, to what the plan carried for
// it, so the caller releases none of it.
func (o *observation) follow(ref itemRef, old *sightingRow, had bool, key media.Key, p string) {
	f := o.followed[ref]
	if !had {
		return
	}
	if f.keyed && old.Key != nil {
		old.Key = &rowKey{k: key}
	}
	if f.renamed && sameKey(old.Key, &rowKey{k: key}) {
		old.VideoPath = p
	}
}

// carries is whether k, attaching at this source's or an emptied
// instance id at its path without being on it, takes its managed files:
// a current item shares the file, ref's stored sighting had its key on it
// at this path, k was on it or its record names it, or k or the same
// native item held it at this scope. Anything else, a recycled file id
// after a scope change included, is another file.
func (o *observation) carries(id InstanceID, inst *instanceRow, ref itemRef, k media.Key) (bool, error) {
	if shared, err := o.anyCurrent(inst); err != nil || shared {
		return shared, err
	}
	if was, err := o.wasHere(id, inst, ref); err != nil || was {
		return was, err
	}
	rec, found, err := o.s.t.items.Get(o.r, k)
	if err != nil || found && !rec.Held && InstanceID(rec.Inst) == id || slices.Contains(o.emptied[id], k) {
		return err == nil, err
	}
	return o.heldHere(id, ref, k)
}

// wasHere is whether ref's stored current-scope sighting claimed a key
// this write took off instance id, at its path or the one the plan
// renamed it from: the same file of the same
// item, whichever claim of this report reached it first.
func (o *observation) wasHere(id InstanceID, inst *instanceRow, ref itemRef) (bool, error) {
	sg, had, err := o.s.t.sightings.Get(o.r, ref)
	if err != nil || !had || sg.Scope != o.scope || sg.Key == nil || sg.VideoPath != inst.VideoPath && !o.followed[ref].renamed {
		return false, err
	}
	return slices.Contains(o.emptied[id], sg.Key.k), nil
}

// heldHere is whether k or ref's native item held instance id at this
// scope, by a hold this write is taking or a stored one.
func (o *observation) heldHere(id InstanceID, ref itemRef, k media.Key) (bool, error) {
	sameItem := func(h *holdRow) bool {
		return h.Scope == o.scope && h.Source == ref.Source && h.Root.ref() == ref.Root && h.Item == ref.Item
	}
	for _, x := range o.emptied[id] {
		if h, ok := o.holdable[x]; ok && sameItem(&h) {
			return true, nil
		}
	}
	keys, err := o.s.holdsOn(o.r, id)
	if err != nil {
		return false, err
	}
	for _, hk := range keys {
		h, found, err := o.s.t.holds.Get(o.r, hk)
		if err != nil {
			return false, err
		}
		if found && h.Scope == o.scope && (hk == k || sameItem(&h)) {
			return true, nil
		}
	}
	return false, nil
}

// anyCurrent is whether a key on inst has a record a read serves.
func (o *observation) anyCurrent(inst *instanceRow) (bool, error) {
	for _, x := range inst.Items {
		rec, found, err := o.s.t.items.Get(o.r, x.k)
		if err != nil {
			return false, err
		}
		if !found {
			continue
		}
		if cur, err := o.s.current(o.r, x.k, &rec); err != nil || cur {
			return cur, err
		}
	}
	return false, nil
}

// replaceFile deletes, with its managed files, the instance id at the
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
	for _, k := range o.emptied[id] {
		o.tx.Touch(rootSubject(subjectWritten, k.Root()))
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
