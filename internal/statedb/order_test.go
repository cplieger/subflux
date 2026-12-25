package statedb

import (
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/bolttable"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// orderSuffixes are the managed names each base file carries, in the two
// grammars a source's rename can leave: a region tag and a numbered copy.
var orderSuffixes = []string{".zh-CN.srt", ".en.2.srt"}

// orderScenario is a sequence of passes of source hd after its base
// pass, each reporting series x and, in a conflict, series y.
type orderScenario struct {
	name  string
	steps func(a, b, c mediasource.Item) []orderStep
}

// orderStep is one pass of hd: series x under id tvdb listing items, its
// catalogue unreadable when preserved, and series y under id rival when
// rival is not 0.
type orderStep struct {
	items     []mediasource.Item
	tvdb      uint64
	rival     uint64
	preserved bool
}

func orderScenarios() []orderScenario {
	under := func(tvdb uint64, lists ...[]mediasource.Item) []orderStep {
		steps := make([]orderStep, len(lists))
		for i, items := range lists {
			steps[i] = orderStep{items: items, tvdb: tvdb}
		}
		return steps
	}
	one := func(tvdb uint64, f func(a, b, c mediasource.Item) []mediasource.Item) func(a, b, c mediasource.Item) []orderStep {
		return func(a, b, c mediasource.Item) []orderStep { return under(tvdb, f(a, b, c)) }
	}
	// e4 is an episode the base pass does not list; n4 one with no file.
	e4 := withVariant(episode("e4", 1, 4, "/tv/X/d.mkv"), "fd")
	n4 := episode("n4", 1, 4, "")
	scs := []orderScenario{
		{"chain", one(300, func(a, b, c mediasource.Item) []mediasource.Item {
			return []mediasource.Item{numbered(a, 2), numbered(b, 3), numbered(c, 4)}
		})},
		{"chain into a held key", one(300, func(a, b, c mediasource.Item) []mediasource.Item {
			return []mediasource.Item{numbered(a, 2), numbered(b, 3), unplaced(c)}
		})},
		{"swap", one(300, func(a, b, c mediasource.Item) []mediasource.Item {
			return []mediasource.Item{numbered(a, 2), numbered(b, 1), c}
		})},
		{"swap with renames", one(300, func(a, b, c mediasource.Item) []mediasource.Item {
			return []mediasource.Item{at(numbered(a, 2), b.VideoPath), at(numbered(b, 1), a.VideoPath), c}
		})},
		{"id loss", one(300, func(a, b, c mediasource.Item) []mediasource.Item {
			return []mediasource.Item{a, unplaced(b), c}
		})},
		{"id loss and return", func(a, b, c mediasource.Item) []orderStep {
			return under(300, []mediasource.Item{a, unplaced(b), c}, []mediasource.Item{a, b, c})
		}},
		{"rename", one(300, func(a, b, c mediasource.Item) []mediasource.Item {
			return []mediasource.Item{a, at(b, "/tv/X/b2.mkv"), c}
		})},
		{"renumber with rename", one(300, func(a, b, c mediasource.Item) []mediasource.Item {
			return []mediasource.Item{a, at(numbered(b, 4), "/tv/X/d.mkv"), c}
		})},
		{"upgrade", one(300, func(a, b, c mediasource.Item) []mediasource.Item {
			return []mediasource.Item{a, at(withVariant(b, "fb2"), "/tv/X/b.proper.mkv"), c}
		})},
		{"series id corrected", one(400, func(a, b, c mediasource.Item) []mediasource.Item {
			return []mediasource.Item{a, b, c}
		})},
		{"series id lost", one(0, func(a, b, c mediasource.Item) []mediasource.Item {
			return []mediasource.Item{a, b, c}
		})},
		{"series id corrected as Variants stop", one(400, func(a, b, c mediasource.Item) []mediasource.Item {
			return []mediasource.Item{withVariant(a, ""), withVariant(b, ""), withVariant(c, "")}
		})},
		{"upgrade while the series id is lost", func(a, b, c mediasource.Item) []orderStep {
			return under(0, []mediasource.Item{a, b, c}, []mediasource.Item{a, at(withVariant(b, "fb2"), "/tv/X/b.proper.mkv"), c})
		}},
		{"an older cut's hold and the claim the correction retires", func(a, b, c mediasource.Item) []orderStep {
			return append(under(400, []mediasource.Item{a, unplaced(b), c}, []mediasource.Item{a, withVariant(b, "fb2"), c}),
				under(500, []mediasource.Item{withVariant(a, ""), withVariant(b, ""), withVariant(c, "")})...)
		}},
	}
	// Each conflict scenario starts an id conflict with series y and ends
	// it while x's catalogue is unreadable.
	conflicts := []struct {
		name   string
		before func(a, b, c mediasource.Item) []orderStep
		during func(a, b, c mediasource.Item) []mediasource.Item
	}{
		{"an episode first seen in an id conflict", nil, func(a, b, c mediasource.Item) []mediasource.Item {
			return []mediasource.Item{a, b, c, e4}
		}},
		{"a renumbered episode with no file in an id conflict", func(a, b, c mediasource.Item) []orderStep {
			return under(300, []mediasource.Item{a, b, c, n4}, []mediasource.Item{a, b, c, numbered(n4, 5)})
		}, func(a, b, c mediasource.Item) []mediasource.Item {
			return []mediasource.Item{a, b, c, numbered(n4, 5)}
		}},
		{"a file id with no path in an id conflict", nil, func(a, b, c mediasource.Item) []mediasource.Item {
			return []mediasource.Item{a, at(b, ""), c}
		}},
	}
	for _, cf := range conflicts {
		scs = append(scs, orderScenario{cf.name, func(a, b, c mediasource.Item) []orderStep {
			steps, start := []orderStep(nil), []mediasource.Item{a, b, c}
			if cf.before != nil {
				steps = cf.before(a, b, c)
				start = steps[len(steps)-1].items
			}
			during := cf.during(a, b, c)
			ended := make([]mediasource.Item, len(during))
			for i, it := range during {
				ended[i] = unplaced(it)
			}
			return append(steps,
				orderStep{items: start, tvdb: 300, rival: 300},
				orderStep{items: during, tvdb: 300, rival: 300},
				orderStep{items: ended, tvdb: 300, rival: 500, preserved: true})
		}})
	}
	return scs
}

// orderSibling is how a second source, uhd, lists the same series.
type orderSibling struct {
	name string
	dir  string
}

var orderSiblings = []orderSibling{{"one source", ""}, {"4K at other files", "/tv4k/X/"}, {"4K at the same files", "/tv/X/"}}

func orderBase() (a, b, c mediasource.Item) {
	return withVariant(episode("e1", 1, 1, "/tv/X/a.mkv"), "fa"),
		withVariant(episode("e2", 1, 2, "/tv/X/b.mkv"), "fb"),
		withVariant(episode("e3", 1, 3, "/tv/X/c.mkv"), "fc")
}

func siblingItems(dir string) []mediasource.Item {
	var us []mediasource.Item
	for i, n := range []string{"a", "b", "c"} {
		us = append(us, withVariant(episode("u"+strconv.Itoa(i+1), 1, i+1, dir+n+".mkv"), "g"+n))
	}
	return us
}

// orderRun builds the base library, applies sc's steps with every list
// permuted by perm and series y read first in two of the six orders, then
// one uhd pass permuted the same way, and answers the store.
func orderRun(t *testing.T, sc *orderScenario, sib orderSibling, perm []int) *Store {
	t.Helper()
	srcs := []media.SourceID{"hd"}
	if sib.dir != "" {
		srcs = append(srcs, "uhd")
	}
	s, _ := newLibrary(t, srcs...)
	a, b, c := orderBase()
	passOver(t, s, "hd", report{series("x", 300), []mediasource.Item{a, b, c}})
	for i, it := range []mediasource.Item{a, b, c} {
		k := epKey(t, 300, 1, i+1)
		rec, _, _ := holderOf(t, s, k)
		for j, suffix := range orderSuffixes {
			d := pendingDeliver(t, InstanceID(rec.Inst), stemOf(it.VideoPath)+suffix, byte(10*i+j+1), k)
			d.Baseline = cuesOf(t, "cue "+string(it.Native)+suffix)
			deliver(t, s, d)
		}
		update(t, s, putLock(s, k, lockedAt.Add(time.Duration(i+1))))
	}
	if sib.dir != "" {
		passOver(t, s, "uhd", report{series("u", 300), siblingItems(sib.dir)})
	}
	y := []mediasource.Item{episode("y1", 1, 1, "/tv/Y/e1.mkv")}
	for _, st := range sc.steps(a, b, c) {
		x := series("x", st.tvdb)
		if st.preserved {
			x = preservedOf(x)
		}
		rs := []report{{x, permuted(st.items, perm)}}
		if st.rival != 0 {
			rs = append(rs, report{series("y", st.rival), y})
			if perm[0] == 1 {
				slices.Reverse(rs)
			}
		}
		passOver(t, s, "hd", rs...)
	}
	if sib.dir != "" {
		passOver(t, s, "uhd", report{series("u", 300), permuted(siblingItems(sib.dir), perm)})
	}
	return s
}

// permuted is items with the first three in perm's order; the items past
// them go in together at a place perm picks, so across the six orders they
// are read first, last and between.
func permuted(items []mediasource.Item, perm []int) []mediasource.Item {
	out := make([]mediasource.Item, len(perm), len(items))
	for i, p := range perm {
		out[i] = items[p]
	}
	at := perm[0]
	if perm[1] > perm[2] {
		at++
	}
	return slices.Insert(out, at, items[len(perm):]...)
}

func permutations(n int) [][]int {
	if n == 1 {
		return [][]int{{0}}
	}
	var out [][]int
	for _, p := range permutations(n - 1) {
		for i := 0; i <= len(p); i++ {
			q := slices.Insert(slices.Clone(p), i, n-1)
			out = append(out, q)
		}
	}
	return out
}

// TestObserveOrderIndependent: for two sources over one library, at the
// same or other files, and every renumbering, id loss and return, rename,
// upgrade and id conflict the scenarios list, every listing order of every report
// leaves the same store, row by row, with no managed record or baseline
// of a file its source still reports lost, and every key, file and record
// on one place.
func TestObserveOrderIndependent(t *testing.T) {
	t.Parallel()
	for _, sc := range orderScenarios() {
		for _, sib := range orderSiblings {
			t.Run(sc.name+" with "+sib.name, func(t *testing.T) {
				var want []string
				for _, perm := range permutations(3) {
					s := orderRun(t, &sc, sib, perm)
					got := storeDump(t, s)
					checkInjective(t, s, perm)
					checkFilesKept(t, s, &sc, perm)
					if want == nil {
						want = got
						continue
					}
					if !slices.Equal(got, want) {
						t.Errorf("order %v left another store than order [0 1 2]:\n%s", perm, dumpDiff(want, got))
					}
				}
			})
		}
	}
}

func dumpDiff(want, got []string) string {
	var b strings.Builder
	for _, l := range want {
		if !slices.Contains(got, l) {
			b.WriteString("- " + l + "\n")
		}
	}
	for _, l := range got {
		if !slices.Contains(want, l) {
			b.WriteString("+ " + l + "\n")
		}
	}
	return b.String()
}

// storeDump is every row of the identity tables, encoded, with each
// instance id replaced by its instance's video path, so instance ids
// allocated in another order compare equal.
func storeDump(t *testing.T, s *Store) []string {
	t.Helper()
	var out []string
	if err := s.db.view(t.Context(), func(r *bolttable.ReadTx) error {
		paths := map[InstanceID]string{}
		if err := s.t.instances.Scan(r, bolttable.Range{}, func(id InstanceID, v *instanceRow) (bool, error) {
			paths[id] = v.VideoPath
			return true, nil
		}); err != nil {
			return err
		}
		at := func(id uint64) string { return paths[InstanceID(id)] }
		hexKey := func(b []byte) string { return hex.EncodeToString(b) }
		dumps := []func() error{
			dumpRows(r, &out, "instances", s.t.instances, instanceCodec, func(id InstanceID, _ *instanceRow) string { return at(uint64(id)) }),
			dumpRows(r, &out, "items", s.t.items, itemCodec, func(k media.Key, v *itemRow) string {
				p := at(v.Inst)
				v.Inst = 0
				return k.String() + "@" + p
			}),
			dumpRows(r, &out, "holds", s.t.holds, holdCodec, func(k media.Key, v *holdRow) string {
				p := at(v.Inst)
				v.Inst = 0
				return k.String() + "@" + p
			}),
			dumpRows(r, &out, "files", s.t.files, fileCodec, func(k fileKey, _ *fileRow) string { return at(uint64(k.Inst)) + "/" + k.Name }),
			dumpRows(r, &out, "baselines", s.t.baselines, baselineCodec, func(k fileKey, _ *baselineRow) string { return at(uint64(k.Inst)) + "/" + k.Name }),
			dumpRows(r, &out, "downloads", s.t.downloads, downloadCodec, func(seq uint64, v *downloadRow) string {
				p := at(v.Inst)
				v.Inst = 0
				return strconv.FormatUint(seq, 10) + "@" + p
			}),
			dumpRows(r, &out, "locks", s.t.locks, lockCodec, func(k lockKey, _ *lockRow) string { return hexKey(lockKeys.AppendKey(nil, k)) }),
			dumpRows(r, &out, "coverage", s.t.coverage, coverageCodec, func(k media.Key, _ *coverageRow) string { return k.String() }),
			dumpRows(r, &out, "no_results", s.t.noResults, noResultCodec, func(k noResultKey, _ *noResultRow) string { return hexKey(noResultKeys.AppendKey(nil, k)) }),
			dumpRows(r, &out, "sightings", s.t.sightings, sightingCodec, func(k itemRef, _ *sightingRow) string { return hexKey(itemRefKeys.AppendKey(nil, k)) }),
			dumpRows(r, &out, "overlaps", s.t.overlaps, overlapCodec, func(k itemRef, _ *overlapRow) string { return hexKey(itemRefKeys.AppendKey(nil, k)) }),
		}
		for _, d := range dumps {
			if err := d(); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

// dumpRows appends to out one line per row of tb, labelled by label, which
// may clear the row's instance ids before it is encoded.
func dumpRows[K, V any](r *bolttable.ReadTx, out *[]string, name string, tb *bolttable.Table[K, V], c bolttable.Codec[V], label func(K, *V) string) func() error {
	return func() error {
		return tb.Scan(r, bolttable.Range{}, func(k K, v *V) (bool, error) {
			row := *v
			l := label(k, &row)
			b, err := c.Append(nil, &row)
			*out = append(*out, fmt.Sprintf("%s %s = %x", name, l, b))
			return true, err
		})
	}
}

// checkInjective fails t unless every record names an instance holding
// its key, every key is on one instance at most and only there, and every
// file record and hold names an instance that exists.
func checkInjective(t *testing.T, s *Store, perm []int) {
	t.Helper()
	if err := s.db.view(t.Context(), func(r *bolttable.ReadTx) error {
		insts := map[InstanceID]instanceRow{}
		on := map[media.Key]InstanceID{}
		if err := s.t.instances.Scan(r, bolttable.Range{}, func(id InstanceID, v *instanceRow) (bool, error) {
			insts[id] = *v
			for _, x := range v.Items {
				if was, dup := on[x.k]; dup {
					t.Errorf("order %v: %s is on instances %d and %d", perm, x.k, was, id)
				}
				on[x.k] = id
			}
			return true, nil
		}); err != nil {
			return err
		}
		if err := s.t.items.Scan(r, bolttable.Range{}, func(k media.Key, v *itemRow) (bool, error) {
			if v.Inst != 0 && on[k] != InstanceID(v.Inst) {
				t.Errorf("order %v: %s's record names instance %d, the key is on %d", perm, k, v.Inst, on[k])
			}
			delete(on, k)
			return true, nil
		}); err != nil {
			return err
		}
		for k, id := range on {
			t.Errorf("order %v: %s is on instance %d with no record naming it", perm, k, id)
		}
		if err := s.t.files.Scan(r, bolttable.Range{}, func(k fileKey, _ *fileRow) (bool, error) {
			if _, ok := insts[k.Inst]; !ok {
				t.Errorf("order %v: file record %s names no instance", perm, k.Name)
			}
			return true, nil
		}); err != nil {
			return err
		}
		return s.t.holds.Scan(r, bolttable.Range{}, func(k media.Key, h *holdRow) (bool, error) {
			if _, ok := insts[InstanceID(h.Inst)]; h.Inst != 0 && !ok {
				t.Errorf("order %v: %s's hold names no instance", perm, k)
			}
			return true, nil
		})
	}); err != nil {
		t.Fatal(err)
	}
}

// checkFilesKept fails t unless each base file hd reports in every step,
// by the file test against the step before, and last at a video path,
// keeps every managed record and baseline at that path.
func checkFilesKept(t *testing.T, s *Store, sc *orderScenario, perm []int) {
	t.Helper()
	a, b, c := orderBase()
	steps := sc.steps(a, b, c)
	for _, base := range []mediasource.Item{a, b, c} {
		f := file{base.Variant, base.VideoPath}
		for _, st := range steps {
			i := slices.IndexFunc(st.items, func(it mediasource.Item) bool { return sameFile(file{it.Variant, it.VideoPath}, f) })
			if i < 0 {
				f = file{}
				break
			}
			f = file{st.items[i].Variant, st.items[i].VideoPath}
		}
		if f.path == "" {
			continue
		}
		p := f.path
		var id InstanceID
		var found bool
		if err := s.db.view(t.Context(), func(r *bolttable.ReadTx) (err error) {
			id, _, found, err = s.t.byPath.Lookup(r, appendText(nil, p))
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if !found {
			t.Errorf("order %v: no instance at %s, which hd still reports", perm, p)
			continue
		}
		recs, err := s.Files(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		for _, suffix := range orderSuffixes {
			n := slices.IndexFunc(recs, func(f FileRecord) bool { return strings.HasSuffix(f.Name, suffix) })
			if n < 0 {
				t.Errorf("order %v: %s lost its managed %s record", perm, p, suffix)
				continue
			}
			if _, ok, err := s.Baseline(t.Context(), id, recs[n].Name); err != nil || !ok {
				t.Errorf("order %v: %s lost the baseline of %s (%v)", perm, p, recs[n].Name, err)
			}
		}
	}
}
