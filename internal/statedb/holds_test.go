package statedb

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

var lockedAt = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

func holdOf(t *testing.T, s *Store, k media.Key) (holdRow, bool) {
	t.Helper()
	return getRow(t, s, s.t.holds, k)
}

func filesOf(t *testing.T, s *Store, id InstanceID) int {
	t.Helper()
	return countRows(t, s, s.t.files, appendUint64(nil, uint64(id)))
}

func historyOf(t *testing.T, s *Store, k media.Key) int {
	t.Helper()
	ds, _ := history(t, s, ItemHistory(k), "", 50)
	return len(ds)
}

// heldSeries is lockedSeries reported with no series id.
func heldSeries(t *testing.T, path string) (s *Store, k1, k2 media.Key, inst InstanceID) {
	t.Helper()
	s, k1, k2, inst = lockedSeries(t, path)
	passOver(t, s, "sonarr", report{series("x", 0), xEpisodes()})
	return s, k1, k2, inst
}

// lockedSeries is series x (tvdb 300) with two episodes, the first
// delivered a managed file and both locked.
func lockedSeries(t *testing.T, path string) (s *Store, k1, k2 media.Key, inst InstanceID) {
	t.Helper()
	s, _ = libraryStore(t, path, "sonarr")
	x := series("x", 300)
	passOver(t, s, "sonarr", report{x, xEpisodes()})
	k1, k2 = epKey(t, 300, 1, 1), epKey(t, 300, 1, 2)
	rec, _, _ := holderOf(t, s, k1)
	inst = InstanceID(rec.Inst)
	deliver(t, s, pendingDeliver(t, inst, managedName, 1, k1))
	update(t, s, putLock(s, k1, lockedAt))
	update(t, s, putLock(s, k2, lockedAt))
	return s, k1, k2, inst
}

func xEpisodes() []mediasource.Item {
	return []mediasource.Item{episode("e1", 1, 1, "/tv/X/e1.mkv"), episode("e2", 1, 2, "/tv/X/e2.mkv")}
}

// TestHoldKeepsStateAcrossIDLoss: two episodes losing their series id are
// held with their locks, history and managed files, survive a restart and
// a keyless pass, and are reclaimed when the id returns.
func TestHoldKeepsStateAcrossIDLoss(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "subflux.bolt")
	s, k1, k2, inst := heldSeries(t, path)
	for _, c := range []struct {
		k    media.Key
		item string
		path string
	}{{k1, "e1", "/tv/X/e1.mkv"}, {k2, "e2", "/tv/X/e2.mkv"}} {
		h, found := holdOf(t, s, c.k)
		if !found || h.Source != "sonarr" || h.Item != mediasource.NativeID(c.item) || h.VideoPath != c.path || h.Root.ID != "x" {
			t.Errorf("hold of %s = %+v found %v, want sonarr's %s at %s", c.k, h, found, c.item, c.path)
		}
		if rec, _, found := holderOf(t, s, c.k); !found || !rec.Held || rec.Inst != 0 {
			t.Errorf("record of %s = %+v found %v, want held with no instance", c.k, rec, found)
		}
		if !hasLock(t, s, c.k) {
			t.Errorf("held %s lost its lock", c.k)
		}
	}
	if h, _ := holdOf(t, s, k1); InstanceID(h.Inst) != inst || filesOf(t, s, inst) != 1 || historyOf(t, s, k1) != 1 {
		t.Errorf("held k1 names instance %d with %d files and %d downloads, want %d with its file and download", h.Inst, filesOf(t, s, inst), historyOf(t, s, k1), inst)
	}

	s = reopen(t, s, path)
	activate(t, s, Activation{Sources: []media.SourceID{"sonarr"}, Languages: policyOf(t, "en")})
	passOver(t, s, "sonarr", report{series("x", 0), xEpisodes()})
	if _, found := holdOf(t, s, k1); !found {
		t.Fatal("a keyless pass after a restart dropped the hold")
	}

	passOver(t, s, "sonarr", report{series("x", 300), xEpisodes()})
	for _, k := range []media.Key{k1, k2} {
		if _, found := holdOf(t, s, k); found {
			t.Errorf("the returned id left %s's hold", k)
		}
		if rec, _, found := holderOf(t, s, k); !found || rec.Held || rec.Inst == 0 {
			t.Errorf("record of %s = %+v found %v, want reclaimed on an instance", k, rec, found)
		}
		if !hasLock(t, s, k) {
			t.Errorf("reclaimed %s lost its lock", k)
		}
	}
	if rec, _, _ := holderOf(t, s, k1); InstanceID(rec.Inst) != inst || filesOf(t, s, inst) != 1 || historyOf(t, s, k1) != 1 {
		t.Errorf("reclaimed k1 on instance %d with %d files and %d downloads, want %d with its file and download", rec.Inst, filesOf(t, s, inst), historyOf(t, s, k1), inst)
	}
	if _, found, err := s.ItemRow(t.Context(), k1); err != nil || !found {
		t.Errorf("ItemRow of the reclaimed key: found %v (%v)", found, err)
	}
}

// TestHeldKeyIsInert: no read, plan, write or recompute reaches a held key.
func TestHeldKeyIsInert(t *testing.T) {
	t.Parallel()
	s, k1, _, inst := lockedSeries(t, filepath.Join(t.TempDir(), "subflux.bolt"))
	wait := NoResult{Key: k1, Tag: enTag, Provider: "opensubtitles", Count: 2, Next: time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)}
	if err := s.PutNoResults(t.Context(), []NoResult{wait}); err != nil {
		t.Fatal(err)
	}
	rev := headRev(t, s)
	passOver(t, s, "sonarr", report{series("x", 0), xEpisodes()})
	if d := since(t, s, rev); !slices.Contains(d.Roots, k1.Root()) {
		t.Errorf("the hold's feed delta %+v names no change of %s", d, k1.Root())
	}
	cov0, _ := getRow(t, s, s.t.coverage, k1)
	if _, _, found, err := s.Item(t.Context(), k1); err != nil || found {
		t.Errorf("Item served a held key: %v (%v)", found, err)
	}
	if _, found, err := s.ItemRow(t.Context(), k1); err != nil || found {
		t.Errorf("ItemRow served a held key: %v (%v)", found, err)
	}
	if rows, _, err := s.Items(t.Context(), k1.Root(), "", 500); err != nil || len(rows) != 0 {
		t.Errorf("Items listed %d held rows (%v)", len(rows), err)
	}
	if n := len(allRoots(t, s, 500)); n != 0 {
		t.Errorf("Roots lists %d roots, want none of the held keys'", n)
	}
	if ts, err := s.RootTargets(t.Context(), k1.Root()); err != nil || len(ts) != 0 {
		t.Errorf("RootTargets = %+v (%v), want none", ts, err)
	}
	if err := s.BeginDeliver(t.Context(), videoOf(t, s, inst), pendingDeliver(t, inst, "S01E01.fr.srt", 2, k1)); !errors.Is(err, ErrKeyHeld) {
		t.Errorf("BeginDeliver to a held key = %v, want ErrKeyHeld", err)
	}
	if err := s.BeginRetime(t.Context(), videoOf(t, s, inst), recordAt(inst, managedName, enTag, 2), nil); !errors.Is(err, ErrKeyHeld) {
		t.Errorf("BeginRetime of a held key's file = %v, want ErrKeyHeld", err)
	}
	if err := s.BeginDelete(t.Context(), videoOf(t, s, inst), inst, managedName, [32]byte{1}); !errors.Is(err, ErrKeyHeld) {
		t.Errorf("BeginDelete of a held key's file = %v, want ErrKeyHeld", err)
	}
	if err := s.MoveRecord(t.Context(), videoOf(t, s, inst), inst, managedName, "S01E01.en.moved.srt", Identity{}); !errors.Is(err, ErrKeyHeld) {
		t.Errorf("MoveRecord of a held key's file = %v, want ErrKeyHeld", err)
	}
	if rows, err := s.NoResults(t.Context(), k1.Root(), 1); err != nil || len(rows) != 0 {
		t.Errorf("NoResults served %d held rows (%v), which would stop the season's searches", len(rows), err)
	}
	for _, count := range []int{1, 0} {
		w := wait
		w.Count = count
		if err := s.PutNoResults(t.Context(), []NoResult{w}); err != nil {
			t.Fatal(err)
		}
		if row, found := getRow(t, s, s.t.noResults, noResultKey{Key: k1, Tag: enTag, Provider: "opensubtitles"}); !found || row.Count != 2 {
			t.Errorf("PutNoResults count %d over a held key's wait: %+v found %v, want it kept at 2", count, row, found)
		}
	}
	if err := s.EnqueueWork(t.Context(), []InstanceID{inst}, Item); err != nil {
		t.Fatal(err)
	}
	if in, found, err := s.Instance(t.Context(), inst); err != nil || !found || len(in.Items) != 0 {
		t.Errorf("queued work's Instance = %+v, %v (%v), want no item to plan a search for", in, found, err)
	}
	for _, locked := range []bool{true, false} {
		if err := s.SetLock(t.Context(), inst, enTag, language.Standard, locked); !errors.Is(err, ErrNotLockable) {
			t.Errorf("SetLock(%v) on the held instance = %v, want ErrNotLockable", locked, err)
		}
	}
	if !hasLock(t, s, k1) {
		t.Error("a lock change on the held instance dropped the key's lock")
	}
	activate(t, s, Activation{Sources: []media.SourceID{"sonarr"}, Languages: pol(t, "default:\n  - tag: en\n  - tag: fr\n")})
	if cov, _ := getRow(t, s, s.t.coverage, k1); len(cov.Pairs) != len(cov0.Pairs) {
		t.Errorf("a policy change recomputed the held key's coverage: %d pairs, want %d", len(cov.Pairs), len(cov0.Pairs))
	}
	if !hasLock(t, s, k1) {
		t.Error("a policy change judged the held key's locks")
	}
}

// TestHoldEnds: a hold is dropped with its root's retirement and its
// source's removal, taking the key's record, locks and managed files; the
// history stays.
func TestHoldEnds(t *testing.T) {
	t.Parallel()
	t.Run("root retired", func(t *testing.T) {
		s, k1, _, inst := heldSeries(t, filepath.Join(t.TempDir(), "subflux.bolt"))
		passOver(t, s, "sonarr")
		if _, found := holdOf(t, s, k1); found {
			t.Error("the root's retirement kept the hold")
		}
		if _, _, found := holderOf(t, s, k1); found || hasLock(t, s, k1) {
			t.Error("the root's retirement kept the held record or lock")
		}
		if _, found := getRow(t, s, s.t.instances, inst); found {
			t.Error("the root's retirement kept the held instance")
		}
		if historyOf(t, s, k1) != 1 {
			t.Error("the root's retirement deleted history")
		}
	})
	t.Run("source removed", func(t *testing.T) {
		s, k1, k2, inst := heldSeries(t, filepath.Join(t.TempDir(), "subflux.bolt"))
		if filesOf(t, s, inst) != 1 {
			t.Fatalf("the held instance has %d managed files before the removal, want 1", filesOf(t, s, inst))
		}
		activate(t, s, Activation{Languages: policyOf(t, "en")})
		for _, k := range []media.Key{k1, k2} {
			if _, found := holdOf(t, s, k); found {
				t.Errorf("the source's removal kept %s's hold", k)
			}
			if _, _, found := holderOf(t, s, k); found || hasLock(t, s, k) {
				t.Errorf("the source's removal kept %s's held record or lock", k)
			}
		}
		if _, found := getRow(t, s, s.t.instances, inst); found {
			t.Error("the source's removal kept the held-only instance")
		}
		prefix := appendUint64(nil, uint64(inst))
		if n, b := countRows(t, s, s.t.files, prefix), countRows(t, s, s.t.baselines, prefix); n != 0 || b != 0 {
			t.Errorf("the source's removal kept %d managed files and %d baselines of the held instance", n, b)
		}
		if historyOf(t, s, k1) != 1 {
			t.Error("the source's removal deleted history")
		}
	})
}

// TestHeldKeyClaimedByAnotherItem: another item claiming a held key ends
// the hold; the key's locks stay with it.
func TestHeldKeyClaimedByAnotherItem(t *testing.T) {
	t.Parallel()
	s, k1, _, _ := heldSeries(t, filepath.Join(t.TempDir(), "subflux.bolt"))
	passOver(t, s, "sonarr", report{series("x", 0), xEpisodes()}, report{series("y", 300), []mediasource.Item{episode("y1", 1, 1, "/tv/Y/e1.mkv")}})
	if _, found := holdOf(t, s, k1); found {
		t.Error("a live claim left the hold")
	}
	if rec, inst, found := holderOf(t, s, k1); !found || rec.Held || rec.Item != "y1" || inst.VideoPath != "/tv/Y/e1.mkv" {
		t.Errorf("record of k1 = %+v at %q, want y1's claim", rec, inst.VideoPath)
	}
	if !hasLock(t, s, k1) {
		t.Error("the new claim dropped the key's lock")
	}
}

// TestOlderScopeHolds: a key held by a new-scope sighting's retirement of
// its older row and observed later in the walk keeps its locks; an older
// hold the walk does not reclaim is released at its end, except under a
// kept root or an unfinished kind.
func TestOlderScopeHolds(t *testing.T) {
	t.Parallel()
	t.Run("reclaimed later in the walk", func(t *testing.T) {
		s, _ := newLibrary(t, "sonarr")
		reconcile(t, s, "sonarr", prints(1, 1))
		passOver(t, s, "sonarr", report{series("p", 100), []mediasource.Item{episode("p1", 1, 1, "/tv/P/e1.mkv")}}, report{series("r", 200), []mediasource.Item{episode("r1", 1, 1, "/tv/R/e1.mkv")}})
		kp, kr := epKey(t, 100, 1, 1), epKey(t, 200, 1, 1)
		update(t, s, putLock(s, kp, lockedAt))
		update(t, s, putLock(s, kr, lockedAt))
		bump(t, s, "sonarr")
		w := wholePass(t, s, "sonarr")
		observe(t, s, "sonarr", w, series("p", 0), episode("p1", 1, 1, "/tv/P/e1.mkv"))
		observe(t, s, "sonarr", w, series("r", 0), episode("r1", 1, 1, "/tv/R/e1.mkv"))
		if h, found := holdOf(t, s, kp); !found || h.Scope != 0 {
			t.Fatalf("the retired older row's key: hold %+v found %v, want held at scope 0", h, found)
		}
		observe(t, s, "sonarr", w, series("p", 100), episode("p1", 1, 1, "/tv/P/e1.mkv"))
		finish(t, s, "sonarr", w)
		if rec, _, found := holderOf(t, s, kp); !found || rec.Held || !hasLock(t, s, kp) {
			t.Errorf("the key observed later in the walk: %+v found %v lock %v, want reclaimed with its lock", rec, found, hasLock(t, s, kp))
		}
		if _, found := holdOf(t, s, kr); found {
			t.Error("the walk's end kept an older-scope hold no sighting reclaimed")
		}
		if _, _, found := holderOf(t, s, kr); found || hasLock(t, s, kr) {
			t.Error("the released older-scope hold kept its record or lock")
		}
	})
	t.Run("kept root and unfinished kind", func(t *testing.T) {
		s, _ := newLibrary(t, "mixed")
		reconcile(t, s, "mixed", prints(1, 1))
		p, q, m := series("p", 100), series("q", 200), movie("m", 600)
		items := map[string][]mediasource.Item{"p": {episode("p1", 1, 1, "/tv/P/e1.mkv")}, "q": {episode("q1", 1, 1, "/tv/Q/e1.mkv")}, "m": {film("m1", "/movies/m.mkv")}}
		passOver(t, s, "mixed", report{p, items["p"]}, report{q, items["q"]}, report{m, items["m"]})
		passOver(t, s, "mixed", report{p, items["p"]}, report{series("q", 0), items["q"]}, report{movie("m", 0), items["m"]})
		kq, km := epKey(t, 200, 1, 1), movieKey(t, 600)
		bump(t, s, "mixed")
		w := wholePass(t, s, "mixed")
		observe(t, s, "mixed", w, p, items["p"]...)
		end := PassEnd{Keep: []mediasource.NativeRef{q.Native}, Unfinished: []media.Kind{media.Movie}}
		if _, err := s.FinishPass(t.Context(), "mixed", w, true, end); err != nil {
			t.Fatal(err)
		}
		for _, k := range []media.Key{kq, km} {
			if h, found := holdOf(t, s, k); !found || h.Scope != 0 {
				t.Errorf("%s's older-scope hold: %+v found %v, want kept", k, h, found)
			}
		}
		passOver(t, s, "mixed", report{p, items["p"]})
		for _, k := range []media.Key{kq, km} {
			if _, found := holdOf(t, s, k); found {
				t.Errorf("a complete walk not seeing %s's root kept its hold", k)
			}
		}
	})
}
