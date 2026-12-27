package statedb

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/bolttable"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/rank"
)

func withVariant(it mediasource.Item, v string) mediasource.Item {
	it.Variant = mediasource.NativeID(v)
	return it
}

func numbered(it mediasource.Item, ep int) mediasource.Item {
	it.Numbering.Episode = ep
	return it
}

func at(it mediasource.Item, path string) mediasource.Item {
	it.VideoPath, it.ReleaseName = path, filepath.Base(path)
	return it
}

// managedEpisode stores series x (tvdb 300) listing e1 as sonarr reports
// it, then delivers e1 a managed file, which records one download, locks
// its key and stores a search without result.
func managedEpisode(t *testing.T, e1 mediasource.Item) (s *Store, k1 media.Key, inst InstanceID) {
	t.Helper()
	s, _ = newLibrary(t, "sonarr")
	passOver(t, s, "sonarr", report{series("x", 300), []mediasource.Item{e1}})
	k1 = epKey(t, 300, 1, 1)
	rec, _, _ := holderOf(t, s, k1)
	inst = InstanceID(rec.Inst)
	deliver(t, s, pendingDeliver(t, inst, e1Subtitle, 1, k1))
	update(t, s, putLock(s, k1, lockedAt))
	if err := s.PutNoResults(t.Context(), []NoResult{{Key: k1, Tag: enTag, Provider: "opensubtitles", Count: 1, Next: time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)}}); err != nil {
		t.Fatal(err)
	}
	return s, k1, inst
}

var e1 = episode("e1", 1, 1, "/tv/X/e1.mkv")

const e1Subtitle = "e1.en.srt"

// wantState checks k's title state (lock, downloads) and the managed files
// on the instance its record names.
func wantState(t *testing.T, s *Store, k media.Key, lock bool, downloads, files int) InstanceID {
	t.Helper()
	rec, _, found := holderOf(t, s, k)
	if !found {
		t.Errorf("%s has no record", k)
		return 0
	}
	if hasLock(t, s, k) != lock {
		t.Errorf("%s lock %v, want %v", k, hasLock(t, s, k), lock)
	}
	if n := historyOf(t, s, k); n != downloads {
		t.Errorf("%s has %d downloads, want %d", k, n, downloads)
	}
	if n := filesOf(t, s, InstanceID(rec.Inst)); n != files {
		t.Errorf("%s's instance %d has %d managed files, want %d", k, rec.Inst, n, files)
	}
	return InstanceID(rec.Inst)
}

func instanceGone(t *testing.T, s *Store, id InstanceID) {
	t.Helper()
	if _, found := getRow(t, s, s.t.instances, id); found {
		t.Errorf("instance %d of the replaced file is kept", id)
	}
}

// TestFileTestSamePath: at an unchanged path, another Variant is another
// file, whose key keeps its title state and starts its file state clean;
// with no Variant the file is the same one.
func TestFileTestSamePath(t *testing.T) {
	t.Parallel()
	t.Run("another Variant", func(t *testing.T) {
		s, k1, inst := managedEpisode(t, withVariant(e1, "f1"))
		passOver(t, s, "sonarr", report{series("x", 300), []mediasource.Item{withVariant(e1, "f2")}})
		if got := wantState(t, s, k1, true, 1, 0); got == inst {
			t.Error("the replaced file kept its instance")
		}
		instanceGone(t, s, inst)
	})
	t.Run("no Variant", func(t *testing.T) {
		s, k1, inst := managedEpisode(t, e1)
		passOver(t, s, "sonarr", report{series("x", 300), []mediasource.Item{e1}})
		if got := wantState(t, s, k1, true, 1, 1); got != inst {
			t.Errorf("an unchanged file moved to instance %d", got)
		}
	})
	t.Run("same key returning with another Variant", func(t *testing.T) {
		s, k1, inst := managedEpisode(t, withVariant(e1, "f1"))
		passOver(t, s, "sonarr", report{series("x", 0), []mediasource.Item{withVariant(e1, "f1")}})
		passOver(t, s, "sonarr", report{series("x", 300), []mediasource.Item{withVariant(e1, "f2")}})
		if got := wantState(t, s, k1, true, 1, 0); got == inst {
			t.Error("the replaced file kept its instance")
		}
		instanceGone(t, s, inst)
	})
}

// TestFileTestRename: a rename keeping the Variant keeps the instance and
// its managed files; with no Variant a new path is a new file.
func TestFileTestRename(t *testing.T) {
	t.Parallel()
	const renamed = "/tv/X/renamed.mkv"
	t.Run("same Variant", func(t *testing.T) {
		s, k1, inst := managedEpisode(t, withVariant(e1, "f1"))
		passOver(t, s, "sonarr", report{series("x", 300), []mediasource.Item{at(withVariant(e1, "f1"), renamed)}})
		if got := wantState(t, s, k1, true, 1, 1); got != inst {
			t.Errorf("the renamed file moved to instance %d, want %d", got, inst)
		}
		if row, _ := getRow(t, s, s.t.instances, inst); row.VideoPath != renamed {
			t.Errorf("the instance is at %q, want %q", row.VideoPath, renamed)
		}
		for _, c := range []struct {
			name string
			want bool
		}{{"renamed.en.srt", true}, {e1Subtitle, false}} {
			_, file := getRow(t, s, s.t.files, fileKey{Inst: inst, Name: c.name})
			_, baseline := getRow(t, s, s.t.baselines, fileKey{Inst: inst, Name: c.name})
			if file != c.want || baseline != c.want {
				t.Errorf("%s: record %v, baseline %v; want %v", c.name, file, baseline, c.want)
			}
		}
	})
	t.Run("two episodes in one file, to a longer name", func(t *testing.T) {
		s, k1, inst := managedEpisode(t, withVariant(e1, "f1"))
		e2 := at(withVariant(episode("e2", 1, 2, ""), "f1"), e1.VideoPath)
		pair := []mediasource.Item{withVariant(e1, "f1"), e2}
		passOver(t, s, "sonarr", report{series("x", 300), pair})
		longer := strings.TrimSuffix(e1.VideoPath, ".mkv") + ".PROPER.1080p.mkv"
		for i := range pair {
			pair[i] = at(pair[i], longer)
		}
		passOver(t, s, "sonarr", report{series("x", 300), pair})
		if got := wantState(t, s, k1, true, 1, 1); got != inst {
			t.Errorf("the renamed file moved to instance %d, want %d", got, inst)
		}
		if rec, _, _ := holderOf(t, s, epKey(t, 300, 1, 2)); InstanceID(rec.Inst) != inst {
			t.Errorf("the second episode is at instance %d, want %d", rec.Inst, inst)
		}
		name := strings.Replace(e1Subtitle, ".en.srt", ".PROPER.1080p.en.srt", 1)
		if _, baseline := getRow(t, s, s.t.baselines, fileKey{Inst: inst, Name: name}); !baseline {
			t.Errorf("no baseline of %s", name)
		}
		if _, file := getRow(t, s, s.t.files, fileKey{Inst: inst, Name: name}); !file {
			var have []string
			_ = s.db.view(t.Context(), func(r *bolttable.ReadTx) error {
				return s.t.files.Scan(r, bolttable.Range{}, func(k fileKey, _ *fileRow) (bool, error) { have = append(have, k.Name); return true, nil })
			})
			t.Errorf("no record of %s; the store has %q", name, have)
		}
	})
	t.Run("into the path of a rename another source's file blocks", func(t *testing.T) {
		s, _ := newLibrary(t, "sonarr", "anime")
		const a, b, c = "/tv/X/a.mkv", "/tv/X/b.mkv", "/tv/X/c.mkv"
		first, second := at(withVariant(e1, "f1"), a), withVariant(episode("e2", 1, 2, c), "f2")
		passOver(t, s, "anime", report{series("y", 900), []mediasource.Item{episode("o1", 1, 1, b)}})
		passOver(t, s, "sonarr", report{series("x", 300), []mediasource.Item{first, second}})
		rec, _, _ := holderOf(t, s, epKey(t, 300, 1, 2))
		passOver(t, s, "sonarr", report{series("x", 300), []mediasource.Item{at(first, b), at(second, a)}})
		if row, _ := getRow(t, s, s.t.instances, InstanceID(rec.Inst)); row.VideoPath != a {
			t.Errorf("the second file is at %q, want %q", row.VideoPath, a)
		}
		if _, row, _ := holderOf(t, s, epKey(t, 900, 1, 1)); row.VideoPath != b || row.Owner != "anime" {
			t.Errorf("the other source's file is %+v, want it kept at %q", row, b)
		}
	})
	t.Run("such a chain that also changes both numbers", func(t *testing.T) {
		s, _ := newLibrary(t, "sonarr", "anime")
		const a, b, c = "/tv/X/a.mkv", "/tv/X/b.mkv", "/tv/X/c.mkv"
		first, second := at(withVariant(e1, "f1"), a), withVariant(episode("e2", 1, 2, c), "f2")
		passOver(t, s, "anime", report{series("y", 900), []mediasource.Item{episode("o1", 1, 1, b)}})
		passOver(t, s, "sonarr", report{series("x", 300), []mediasource.Item{first, second}})
		rec, _, _ := holderOf(t, s, epKey(t, 300, 1, 2))
		old, _, _ := holderOf(t, s, epKey(t, 300, 1, 1))
		passOver(t, s, "sonarr", report{series("x", 300), []mediasource.Item{numbered(at(first, b), 11), numbered(at(second, a), 12)}})
		moved, row, _ := holderOf(t, s, epKey(t, 300, 1, 12))
		if moved.Inst != rec.Inst || row.VideoPath != a || !slices.Equal(keysOf(&row), []media.Key{epKey(t, 300, 1, 12)}) {
			t.Errorf("the second episode is at instance %d, %+v; want %d at %q under its new number alone", moved.Inst, row, rec.Inst, a)
		}
		if first, _, found := holderOf(t, s, epKey(t, 300, 1, 11)); found && first.Inst == old.Inst {
			t.Errorf("the first episode still names its replaced file's instance %d", old.Inst)
		}
	})
	t.Run("same Variant while held", func(t *testing.T) {
		s, k1, inst := managedEpisode(t, withVariant(e1, "f1"))
		passOver(t, s, "sonarr", report{series("x", 0), []mediasource.Item{withVariant(e1, "f1")}})
		passOver(t, s, "sonarr", report{series("x", 300), []mediasource.Item{at(withVariant(e1, "f1"), renamed)}})
		if got := wantState(t, s, k1, true, 1, 1); got != inst {
			t.Errorf("the file renamed while held moved to instance %d, want %d", got, inst)
		}
	})
	t.Run("no Variant", func(t *testing.T) {
		s, k1, inst := managedEpisode(t, e1)
		passOver(t, s, "sonarr", report{series("x", 300), []mediasource.Item{at(e1, renamed)}})
		if got := wantState(t, s, k1, true, 1, 0); got == inst {
			t.Error("a new path with no Variant kept the old instance")
		}
	})
}

// TestFileTestMovesKey: the same native item at the same file moves its
// key's state to the new key, directly or through its hold; another file
// leaves the old key held.
func TestFileTestMovesKey(t *testing.T) {
	t.Parallel()
	k400 := epKey(t, 400, 1, 1)
	moved := func(t *testing.T, s *Store, from, to media.Key, inst InstanceID) {
		t.Helper()
		if got := wantState(t, s, to, true, 1, 1); got != inst {
			t.Errorf("%s is on instance %d, want the file's %d", to, got, inst)
		}
		if n := countRows(t, s, s.t.noResults, to.Bytes()); n != 1 {
			t.Errorf("%s has %d no-result rows, want the moved one", to, n)
		}
		if _, _, found := holderOf(t, s, from); found || hasLock(t, s, from) || historyOf(t, s, from) != 0 || countRows(t, s, s.t.noResults, from.Bytes()) != 0 {
			t.Errorf("%s kept a record, lock, download or no-result row after the move", from)
		}
		if _, found := holdOf(t, s, from); found {
			t.Errorf("%s kept its hold after the move", from)
		}
	}
	t.Run("id change", func(t *testing.T) {
		s, k1, inst := managedEpisode(t, e1)
		passOver(t, s, "sonarr", report{series("x", 400), []mediasource.Item{e1}})
		moved(t, s, k1, k400, inst)
	})
	t.Run("id change as the source starts giving Variants", func(t *testing.T) {
		s, k1, inst := managedEpisode(t, e1)
		passOver(t, s, "sonarr", report{series("x", 400), []mediasource.Item{withVariant(e1, "f1")}})
		moved(t, s, k1, k400, inst)
	})
	t.Run("id change as the source stops giving Variants", func(t *testing.T) {
		s, k1, inst := managedEpisode(t, withVariant(e1, "f1"))
		passOver(t, s, "sonarr", report{series("x", 400), []mediasource.Item{e1}})
		moved(t, s, k1, k400, inst)
	})
	t.Run("renumbering with a rename by Variant", func(t *testing.T) {
		s, k1, inst := managedEpisode(t, withVariant(e1, "f1"))
		passOver(t, s, "sonarr", report{series("x", 300), []mediasource.Item{at(numbered(withVariant(e1, "f1"), 4), "/tv/X/renamed.mkv")}})
		moved(t, s, k1, epKey(t, 300, 1, 4), inst)
	})
	t.Run("through a hold", func(t *testing.T) {
		s, k1, inst := managedEpisode(t, e1)
		passOver(t, s, "sonarr", report{series("x", 0), []mediasource.Item{e1}})
		passOver(t, s, "sonarr", report{series("x", 400), []mediasource.Item{e1}})
		moved(t, s, k1, k400, inst)
	})
	t.Run("another file", func(t *testing.T) {
		s, k1, inst := managedEpisode(t, withVariant(e1, "f1"))
		passOver(t, s, "sonarr", report{series("x", 400), []mediasource.Item{withVariant(e1, "f2")}})
		wantState(t, s, k400, false, 0, 0)
		if _, found := holdOf(t, s, k1); !found || !hasLock(t, s, k1) || historyOf(t, s, k1) != 1 {
			t.Errorf("the old key of another file: hold found %v, lock %v, downloads %d; want held with both", found, hasLock(t, s, k1), historyOf(t, s, k1))
		}
		instanceGone(t, s, inst)
	})
}

// TestMoveIntoOccupiedKey: a key held of its own takes the incoming item
// under its own state, and the incoming item's old key stays held.
func TestMoveIntoOccupiedKey(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "sonarr")
	x := series("x", 300)
	e2 := episode("e2", 1, 2, "/tv/X/e2.mkv")
	passOver(t, s, "sonarr", report{x, []mediasource.Item{e1, e2}})
	k1, k2 := epKey(t, 300, 1, 1), epKey(t, 300, 1, 2)
	update(t, s, putLock(s, k1, lockedAt))
	update(t, s, putLock(s, k2, lockedAt.Add(1)))
	passOver(t, s, "sonarr", report{x, []mediasource.Item{e1, unplaced(e2)}})
	passOver(t, s, "sonarr", report{x, []mediasource.Item{numbered(e1, 2), unplaced(e2)}})
	if rec, _, found := holderOf(t, s, k2); !found || rec.Held || rec.Item != "e1" {
		t.Errorf("k2 = %+v found %v, want e1's claim", rec, found)
	}
	lk, _ := getRow(t, s, s.t.locks, lockKey{Key: k2, Tag: enTag, Variant: language.Standard})
	if !lk.At.Equal(lockedAt.Add(1)) {
		t.Errorf("k2's lock is from %v, want its own", lk.At)
	}
	if _, found := holdOf(t, s, k1); !found || !hasLock(t, s, k1) {
		t.Error("e1's old key is not held with its lock")
	}
}

// TestKeyMovePredecessor: a move takes the state of the key the item's
// file held last: the claim this report retires before an older hold of
// another cut at the same path, and the destination's own hold before
// either. A key two items of one report would each take moves to neither.
func TestKeyMovePredecessor(t *testing.T) {
	t.Parallel()
	p := "/tv/X/e1.mkv"
	f1, f2 := withVariant(episode("e1", 1, 1, p), "f1"), withVariant(episode("e1", 1, 1, p), "f2")
	k50, k100, k200 := epKey(t, 50, 1, 1), epKey(t, 100, 1, 1), epKey(t, 200, 1, 1)
	// olderCut leaves k50 held for f1 at p and k100 claimed by f2 at p,
	// each with its own lock.
	olderCut := func(t *testing.T) *Store {
		t.Helper()
		s, _ := newLibrary(t, "sonarr")
		passOver(t, s, "sonarr", report{series("x", 50), []mediasource.Item{f1}})
		update(t, s, putLock(s, k50, lockedAt))
		passOver(t, s, "sonarr", report{series("x", 100), []mediasource.Item{unplaced(f1)}})
		passOver(t, s, "sonarr", report{series("x", 100), []mediasource.Item{f2}})
		update(t, s, putLock(s, k100, lockedAt.Add(1)))
		if _, held := holdOf(t, s, k50); !held {
			t.Fatal("no hold of the older cut's key")
		}
		return s
	}
	lockAt := func(t *testing.T, s *Store, k media.Key) (time.Time, bool) {
		t.Helper()
		lk, found := getRow(t, s, s.t.locks, lockKey{Key: k, Tag: enTag, Variant: language.Standard})
		return lk.At, found
	}
	t.Run("the retired claim before an older hold", func(t *testing.T) {
		s := olderCut(t)
		passOver(t, s, "sonarr", report{series("x", 200), []mediasource.Item{withVariant(f2, "")}})
		if at, found := lockAt(t, s, k200); !found || !at.Equal(lockedAt.Add(1)) {
			t.Errorf("the new key's lock is from %v (found %v), want the retired claim's", at, found)
		}
		if _, held := holdOf(t, s, k50); !held || !hasLock(t, s, k50) {
			t.Error("the older cut's key is not held with its lock")
		}
		if _, _, found := holderOf(t, s, k100); found || hasLock(t, s, k100) {
			t.Error("the retired claim's key kept a record or lock after the move")
		}
	})
	t.Run("the destination's own hold first", func(t *testing.T) {
		s := olderCut(t)
		passOver(t, s, "sonarr", report{series("x", 50), []mediasource.Item{withVariant(f2, "")}})
		if at, found := lockAt(t, s, k50); !found || !at.Equal(lockedAt) {
			t.Errorf("k50's lock is from %v (found %v), want its own", at, found)
		}
		if rec, _, found := holderOf(t, s, k50); !found || rec.Held {
			t.Errorf("k50 = %+v found %v, want it claimed again", rec, found)
		}
		if _, held := holdOf(t, s, k100); !held || !hasLock(t, s, k100) {
			t.Error("the retired claim's key is not held with its lock")
		}
	})
	t.Run("no fan-out", func(t *testing.T) {
		s, _ := newLibrary(t, "sonarr")
		passOver(t, s, "sonarr", report{series("x", 100), []mediasource.Item{episode("e1", 1, 1, p)}})
		update(t, s, putLock(s, k100, lockedAt))
		passOver(t, s, "sonarr", report{series("x", 100), []mediasource.Item{withVariant(numbered(e1, 2), "fa"), withVariant(at(numbered(e1, 3), p), "fb")}})
		for _, k := range []media.Key{epKey(t, 100, 1, 2), epKey(t, 100, 1, 3)} {
			if hasLock(t, s, k) {
				t.Errorf("%s took the lock of a key two items claimed", k)
			}
		}
		if _, held := holdOf(t, s, k100); !held || !hasLock(t, s, k100) {
			t.Error("the key two items claimed is not held with its lock")
		}
	})
}

func putDownloadOf(s *Store, seq uint64, inst InstanceID, keys ...media.Key) func(*bolttable.Tx) error {
	return func(tx *bolttable.Tx) error {
		row := downloadRow{
			Target: rowTag{t: enTag}, Inst: uint64(inst), Variant: uint8(language.Standard), Delivered: true,
			Provenance: provenanceRow{Provider: "opensubtitles", MatchedBy: uint8(rank.Hash), Fit: uint8(rank.Exact)},
		}
		for _, k := range keys {
			row.Items = append(row.Items, rowKey{k: k})
		}
		return s.t.downloads.Put(tx, seq, &row)
	}
}

// TestMovedMemberHistory: in a two-episode download, the member the file
// test moves is rewritten in the row and both indexes; the retired member
// stays.
func TestMovedMemberHistory(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "sonarr")
	x := series("x", 300)
	const path = "/tv/X/e1e2.mkv"
	a, b := episode("e1", 1, 1, path), episode("e2", 1, 2, path)
	passOver(t, s, "sonarr", report{x, []mediasource.Item{a, b}})
	k1, k2, k3 := epKey(t, 300, 1, 1), epKey(t, 300, 1, 2), epKey(t, 300, 1, 3)
	rec, _, _ := holderOf(t, s, k1)
	update(t, s, putDownloadOf(s, 1, InstanceID(rec.Inst), k1, k2))
	passOver(t, s, "sonarr", report{x, []mediasource.Item{numbered(a, 3)}})
	all, _ := history(t, s, HistoryScope{}, "", 50)
	if len(all) != 1 || !slices.Equal(all[0].Items, []media.Key{k3, k2}) {
		t.Fatalf("the log = %+v, want one download naming k3 then k2", all)
	}
	for k, want := range map[media.Key]int{k1: 0, k2: 1, k3: 1} {
		if n := historyOf(t, s, k); n != want {
			t.Errorf("%s's item history has %d downloads, want %d", k, n, want)
		}
	}
	if ds, _ := history(t, s, RootHistory(k3.Root()), "", 50); len(ds) != 1 {
		t.Errorf("the root history has %d downloads, want 1", len(ds))
	}
}

// TestMovedMemberHistoryAcrossRoots: a download keeps its old root's view
// while one of its members is still under that root and leaves it once the
// last member moves.
func TestMovedMemberHistoryAcrossRoots(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "sonarr")
	const path = "/tv/X/e1e2.mkv"
	a, b := episode("e1", 1, 1, path), episode("e2", 1, 2, path)
	passOver(t, s, "sonarr", report{series("x", 300), []mediasource.Item{a, b}})
	k1, k2 := epKey(t, 300, 1, 1), epKey(t, 300, 1, 2)
	n1, n2 := epKey(t, 400, 1, 1), epKey(t, 400, 1, 2)
	rec, _, _ := holderOf(t, s, k1)
	update(t, s, putDownloadOf(s, 1, InstanceID(rec.Inst), k1, k2))
	views := func(t *testing.T, want map[media.RootKey]int) {
		t.Helper()
		for root, n := range want {
			if ds, _ := history(t, s, RootHistory(root), "", 50); len(ds) != n {
				t.Errorf("%s's root history has %d downloads, want %d", root, len(ds), n)
			}
		}
	}
	p := wholePass(t, s, "sonarr")
	observe(t, s, "sonarr", p, series("x", 400), a)
	views(t, map[media.RootKey]int{k1.Root(): 1, n1.Root(): 1})
	if historyOf(t, s, n1) != 1 || historyOf(t, s, k2) != 1 || historyOf(t, s, k1) != 0 {
		t.Errorf("item views after one member moved: n1 %d, k2 %d, k1 %d; want 1, 1, 0", historyOf(t, s, n1), historyOf(t, s, k2), historyOf(t, s, k1))
	}
	observe(t, s, "sonarr", p, series("x", 400), a, b)
	finish(t, s, "sonarr", p)
	views(t, map[media.RootKey]int{k1.Root(): 0, n1.Root(): 1})
	all, _ := history(t, s, HistoryScope{}, "", 50)
	if len(all) != 1 || !slices.Equal(all[0].Items, []media.Key{n1, n2}) {
		t.Errorf("the log = %+v, want one download naming n1 then n2", all)
	}
}
