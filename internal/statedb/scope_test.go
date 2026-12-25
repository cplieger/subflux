package statedb

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

func prints(conn, entry byte) mediasource.Fingerprints {
	return mediasource.Fingerprints{Connection: [32]byte{conn}, Entry: [32]byte{entry}}
}

func reconcile(t *testing.T, s *Store, src media.SourceID, fp mediasource.Fingerprints) ScopeChange {
	t.Helper()
	c, err := s.ReconcileScope(t.Context(), src, fp)
	if err != nil {
		t.Fatalf("ReconcileScope(%s): %v", src, err)
	}
	return c
}

func confirm(t *testing.T, s *Store, src media.SourceID, instance string) bool {
	t.Helper()
	bumped, err := s.ConfirmScope(t.Context(), src, instance)
	if err != nil {
		t.Fatalf("ConfirmScope(%s, %q): %v", src, instance, err)
	}
	return bumped
}

func scopeOf(t *testing.T, s *Store, src media.SourceID) uint64 {
	t.Helper()
	row, _ := getRow(t, s, s.t.scopes, src)
	return row.Scope
}

// storeCursor finishes a walk of src storing a cursor read from instance.
func storeCursor(t *testing.T, s *Store, src media.SourceID, instance string) {
	t.Helper()
	p := wholePass(t, s, src)
	if _, err := s.FinishPass(t.Context(), src, p, true, PassEnd{Cursor: ReplaceCursor(cursorAt(t, "at-1"), instance, episodes)}); err != nil {
		t.Fatal(err)
	}
}

func TestReconcileScope(t *testing.T) {
	t.Parallel()
	t.Run("first and unchanged", func(t *testing.T) {
		s, _ := newLibrary(t, "sonarr")
		if c := reconcile(t, s, "sonarr", prints(1, 1)); c != ScopeKept {
			t.Errorf("the first reconcile: %v, want kept", c)
		}
		storeCursor(t, s, "sonarr", "")
		if c := reconcile(t, s, "sonarr", prints(1, 1)); c != ScopeKept || !hasCursor(t, s, "sonarr") {
			t.Errorf("an unchanged entry: %v, want kept with its cursor", c)
		}
		if n := scopeOf(t, s, "sonarr"); n != 0 {
			t.Errorf("scope %d, want 0", n)
		}
	})
	t.Run("entry edit bumps", func(t *testing.T) {
		s, _ := newLibrary(t, "sonarr")
		reconcile(t, s, "sonarr", prints(1, 1))
		storeCursor(t, s, "sonarr", "inst-a")
		p := wholePass(t, s, "sonarr")
		if c := reconcile(t, s, "sonarr", prints(1, 2)); c != ScopeBumped {
			t.Fatalf("an entry edit: %v, want bumped", c)
		}
		if n := scopeOf(t, s, "sonarr"); n != 1 {
			t.Errorf("scope %d, want 1", n)
		}
		if hasCursor(t, s, "sonarr") {
			t.Error("the bump kept the cursor")
		}
		if _, err := s.FinishPass(t.Context(), "sonarr", p, true, PassEnd{}); !errors.Is(err, ErrPassUnknown) {
			t.Errorf("the pass open across the bump finished: %v, want ErrPassUnknown", err)
		}
		if c := reconcile(t, s, "sonarr", prints(1, 2)); c != ScopeKept {
			t.Errorf("the bumped entry again: %v, want kept", c)
		}
	})
	for _, tc := range []struct {
		name   string
		cursor bool
	}{{"connection edit with no cursor bumps", false}, {"connection edit with an empty instance bumps", true}} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newLibrary(t, "sonarr")
			reconcile(t, s, "sonarr", prints(1, 1))
			if tc.cursor {
				storeCursor(t, s, "sonarr", "")
			}
			if c := reconcile(t, s, "sonarr", prints(2, 1)); c != ScopeBumped || scopeOf(t, s, "sonarr") != 1 {
				t.Errorf("%v at scope %d, want bumped to 1", c, scopeOf(t, s, "sonarr"))
			}
		})
	}
	t.Run("connection edit with an instance waits for the probe", func(t *testing.T) {
		for _, tc := range []struct {
			probe  string
			bumped bool
		}{{"inst-a", false}, {"inst-b", true}, {"", true}} {
			s, _ := newLibrary(t, "sonarr")
			reconcile(t, s, "sonarr", prints(1, 1))
			storeCursor(t, s, "sonarr", "inst-a")
			if c := reconcile(t, s, "sonarr", prints(2, 1)); c != ScopePending {
				t.Fatalf("a connection edit over inst-a: %v, want pending", c)
			}
			if c := reconcile(t, s, "sonarr", prints(2, 1)); c != ScopePending {
				t.Errorf("the pending entry again: %v, want pending", c)
			}
			if scopeOf(t, s, "sonarr") != 0 || !hasCursor(t, s, "sonarr") {
				t.Error("a pending edit moved the scope or dropped the cursor")
			}
			if got := confirm(t, s, "sonarr", tc.probe); got != tc.bumped {
				t.Errorf("probe %q: bumped %v, want %v", tc.probe, got, tc.bumped)
			}
			if want := !tc.bumped; hasCursor(t, s, "sonarr") != want {
				t.Errorf("probe %q: cursor kept %v, want %v", tc.probe, !want, want)
			}
			if c := reconcile(t, s, "sonarr", prints(2, 1)); c != ScopeKept {
				t.Errorf("probe %q: the confirmed entry reconciles %v, want kept", tc.probe, c)
			}
			if confirm(t, s, "sonarr", tc.probe) {
				t.Errorf("probe %q: a second confirmation bumped again", tc.probe)
			}
		}
	})
	t.Run("another instance under the cursor bumps", func(t *testing.T) {
		s, _ := newLibrary(t, "sonarr")
		reconcile(t, s, "sonarr", prints(1, 1))
		storeCursor(t, s, "sonarr", "inst-a")
		if confirm(t, s, "sonarr", "inst-a") {
			t.Error("the cursor's own instance bumped")
		}
		if !confirm(t, s, "sonarr", "inst-b") || hasCursor(t, s, "sonarr") || scopeOf(t, s, "sonarr") != 1 {
			t.Error("a replacement instance kept the scope or the cursor")
		}
		storeCursor(t, s, "sonarr", "")
		if confirm(t, s, "sonarr", "") {
			t.Error("two empty instances with no edit bumped")
		}
	})
	t.Run("inactive source", func(t *testing.T) {
		s, _ := newLibrary(t, "sonarr")
		if _, err := s.ReconcileScope(t.Context(), "radarr", prints(1, 1)); !errors.Is(err, ErrSourceInactive) {
			t.Errorf("ReconcileScope: %v, want ErrSourceInactive", err)
		}
		if _, err := s.ConfirmScope(t.Context(), "radarr", ""); !errors.Is(err, ErrSourceInactive) {
			t.Errorf("ConfirmScope: %v, want ErrSourceInactive", err)
		}
	})
	t.Run("removal forgets the scope", func(t *testing.T) {
		s, _ := newLibrary(t, "sonarr")
		reconcile(t, s, "sonarr", prints(1, 1))
		reconcile(t, s, "sonarr", prints(1, 2))
		activate(t, s, Activation{Sources: nil, Languages: policyOf(t, "en")})
		activate(t, s, Activation{Sources: []media.SourceID{"sonarr"}, Languages: policyOf(t, "en")})
		if _, found := getRow(t, s, s.t.scopes, "sonarr"); found {
			t.Error("the removed source kept its scope row")
		}
		if c := reconcile(t, s, "sonarr", prints(3, 3)); c != ScopeKept {
			t.Errorf("the re-added source's first reconcile: %v, want kept", c)
		}
	})
}

// TestScopeAcrossRestart: an entry edited while subflux is stopped, or
// saved by a run that crashed before its bump, leaves the old fingerprints
// stored, so the next boot bumps; a pending edit survives a restart.
func TestScopeAcrossRestart(t *testing.T) {
	t.Parallel()
	t.Run("stopped edit", func(t *testing.T) {
		path := t.TempDir() + "/subflux.bolt"
		s, _ := libraryStore(t, path, "sonarr")
		reconcile(t, s, "sonarr", prints(1, 1))
		storeCursor(t, s, "sonarr", "")
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		s, _ = libraryStore(t, path, "sonarr")
		if c := reconcile(t, s, "sonarr", prints(2, 1)); c != ScopeBumped || hasCursor(t, s, "sonarr") {
			t.Errorf("a credential edited while stopped: %v, want bumped with no cursor", c)
		}
	})
	t.Run("pending edit", func(t *testing.T) {
		path := t.TempDir() + "/subflux.bolt"
		s, _ := libraryStore(t, path, "sonarr")
		reconcile(t, s, "sonarr", prints(1, 1))
		storeCursor(t, s, "sonarr", "inst-a")
		reconcile(t, s, "sonarr", prints(2, 1))
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		s, _ = libraryStore(t, path, "sonarr")
		if c := reconcile(t, s, "sonarr", prints(2, 1)); c != ScopePending {
			t.Errorf("the pending edit after a restart: %v, want pending", c)
		}
		if !confirm(t, s, "sonarr", "inst-b") {
			t.Error("another instance after the restart did not bump")
		}
	})
}

func bump(t *testing.T, s *Store, src media.SourceID) {
	t.Helper()
	reconcile(t, s, src, prints(1, 1))
	n := scopeOf(t, s, src)
	reconcile(t, s, src, prints(1, byte(n)+2))
	if scopeOf(t, s, src) != n+1 {
		t.Fatalf("no bump of %s", src)
	}
}

// TestOlderScopeSighting: a new-scope sighting of a native id retires its
// older-scope row first, its key held, and stores a first sighting; rows
// and holds the walk does not reach keep their older scope until it
// completes.
func TestOlderScopeSighting(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "sonarr")
	reconcile(t, s, "sonarr", prints(1, 1))
	p, q := series("p", 100), series("q", 200)
	passOver(t, s, "sonarr",
		report{p, []mediasource.Item{episode("p1", 1, 1, "/tv/P/e1.mkv"), episode("p2", 1, 2, "/tv/P/e2.mkv")}},
		report{q, []mediasource.Item{episode("q1", 1, 1, "/tv/Q/e1.mkv")}})
	k1, k2 := epKey(t, 100, 1, 1), epKey(t, 100, 1, 2)
	_, before, _ := holderOf(t, s, k1)
	bump(t, s, "sonarr")

	w := wholePass(t, s, "sonarr")
	// p1 is renumbered: the older row's claim on k1 is released.
	observe(t, s, "sonarr", w, p, episode("p1", 1, 3, "/tv/P/e1.mkv"), episode("p2", 1, 2, "/tv/P/e2.mkv"))
	if rr, _ := getRow(t, s, s.t.roots, rootRef{Source: "sonarr", Root: p.Native}); rr.Scope != 1 {
		t.Errorf("the observed root's scope is %d, want 1", rr.Scope)
	}
	for _, id := range []string{"p1", "p2"} {
		if sg, _ := sightingOf(t, s, "sonarr", p, id); sg.Scope != 1 {
			t.Errorf("%s's sighting scope is %d, want 1", id, sg.Scope)
		}
	}
	if rec, _, found := holderOf(t, s, k1); !found || !rec.Held {
		t.Errorf("the renumbered sighting's older key: %+v found %v, want held until the walk ends", rec, found)
	}
	rec, inst, found := holderOf(t, s, k2)
	if !found || rec.Item != "p2" || inst.VideoPath != "/tv/P/e2.mkv" {
		t.Errorf("p2's key record %+v at %q found %v, want p2's claim at its path", rec, inst.VideoPath, found)
	}
	if _, after, _ := holderOf(t, s, epKey(t, 100, 1, 3)); after.VideoPath != before.VideoPath {
		t.Errorf("p1's new key is at %q, want the older claim's path %q", after.VideoPath, before.VideoPath)
	}
	if sg, _ := sightingOf(t, s, "sonarr", q, "q1"); sg.Scope != 0 {
		t.Errorf("the unreached q1 is at scope %d mid-walk, want 0", sg.Scope)
	}
	finish(t, s, "sonarr", w)
	if _, found := sightingOf(t, s, "sonarr", q, "q1"); found {
		t.Error("the walk's completion kept the unobserved older-scope q1")
	}
	if _, _, found := holderOf(t, s, k1); found {
		t.Error("the walk's completion kept the older key no sighting reclaimed")
	}
}

// TestOlderScopeNoVideoClaim: a source's no-video sighting of an older
// scope neither keeps another source's renumbered episode from carrying its
// key's state nor takes over the record of a key that episode released.
func TestOlderScopeNoVideoClaim(t *testing.T) {
	t.Parallel()
	k1, k2 := epKey(t, 100, 1, 1), epKey(t, 100, 1, 2)
	lockedAt := time.Unix(1, 0)
	setup := func(t *testing.T) *Store {
		t.Helper()
		s, _ := newLibrary(t, "a", "b")
		reconcile(t, s, "b", prints(1, 1))
		passOver(t, s, "a", report{series("x", 100), []mediasource.Item{episode("a1", 1, 1, "/tv/X/e1.mkv")}})
		passOver(t, s, "b", report{series("y", 100), []mediasource.Item{episode("b1", 1, 1, "")}})
		update(t, s, putLock(s, k1, lockedAt))
		bump(t, s, "b")
		return s
	}
	t.Run("renumbered", func(t *testing.T) {
		s := setup(t)
		passOver(t, s, "a", report{series("x", 100), []mediasource.Item{episode("a1", 1, 2, "/tv/X/e1.mkv")}})
		if !hasLock(t, s, k2) || hasLock(t, s, k1) {
			t.Errorf("locks: S01E02 %v, S01E01 %v; want the lock moved with the renumbered episode", hasLock(t, s, k2), hasLock(t, s, k1))
		}
		if rec, _, found := holderOf(t, s, k1); found && rec.Source == "b" {
			t.Errorf("S01E01's record %+v names b's older-scope sighting", rec)
		}
	})
	t.Run("released", func(t *testing.T) {
		s := setup(t)
		passOver(t, s, "a", report{series("x", 100), nil})
		if rec, _, found := holderOf(t, s, k1); found && rec.Source == "b" {
			t.Errorf("the released key's record %+v names b's older-scope sighting", rec)
		}
		passOver(t, s, "b", report{series("y", 100), []mediasource.Item{episode("b1", 1, 1, "")}})
		if rec, _, found := holderOf(t, s, k1); !found || rec.Source != "b" || rec.Item != "b1" {
			t.Errorf("after b's walk S01E01's record is %+v (found %v), want b1's", rec, found)
		}
	})
}

// TestOlderScopeUnidentifiedReappears: an unidentified sighting unchanged
// across a bump is a first sighting again, so the unidentified mark is set.
func TestOlderScopeUnidentifiedReappears(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "sonarr")
	reconcile(t, s, "sonarr", prints(1, 1))
	p := series("p", 0)
	passOver(t, s, "sonarr", report{p, []mediasource.Item{episode("p1", 1, 1, "/tv/P/e1.mkv")}})
	bump(t, s, "sonarr")
	rev := headRev(t, s)
	w := wholePass(t, s, "sonarr")
	observe(t, s, "sonarr", w, p, episode("p1", 1, 1, "/tv/P/e1.mkv"))
	d, err := s.Since(t.Context(), s.db.epoch(), rev)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(d.Marks, MarkUnidentified) {
		t.Errorf("marks %v, want unidentified", d.Marks)
	}
}

// TestBumpTouchesSourceRoots: a bump changes what every read of the source
// serves, so the feed names each root its sightings claim.
func TestBumpTouchesSourceRoots(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "sonarr", "radarr")
	reconcile(t, s, "sonarr", prints(1, 1))
	passOver(t, s, "sonarr", report{series("p", 100), []mediasource.Item{episode("p1", 1, 1, "/tv/P/e1.mkv")}})
	passOver(t, s, "radarr", report{movie("m", 600), []mediasource.Item{film("m1", "/movies/m.mkv")}})
	rev := headRev(t, s)
	bump(t, s, "sonarr")
	d, err := s.Since(t.Context(), s.db.epoch(), rev)
	if err != nil {
		t.Fatal(err)
	}
	if want := []media.RootKey{epKey(t, 100, 1, 1).Root()}; !slices.Equal(d.Roots, want) {
		t.Errorf("the bump's roots %v, want %v", d.Roots, want)
	}
}

// TestOlderScopeRetention: after a bump, a walk finishing TV with its film
// pages failed keeps every older-scope film row, and a root it could not
// read keeps its older-scope rows, until a walk reads them.
func TestOlderScopeRetention(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "mixed")
	reconcile(t, s, "mixed", prints(1, 1))
	p, q, m := series("p", 100), series("q", 200), movie("m", 600)
	passOver(t, s, "mixed",
		report{p, []mediasource.Item{episode("p1", 1, 1, "/tv/P/e1.mkv")}},
		report{q, []mediasource.Item{episode("q1", 1, 1, "/tv/Q/e1.mkv")}},
		report{m, []mediasource.Item{film("m1", "/movies/m.mkv")}})
	bump(t, s, "mixed")

	w := wholePass(t, s, "mixed")
	observe(t, s, "mixed", w, p, episode("p1", 1, 1, "/tv/P/e1.mkv"))
	end := PassEnd{Keep: []mediasource.NativeRef{q.Native}, Unfinished: []media.Kind{media.Movie}}
	if _, err := s.FinishPass(t.Context(), "mixed", w, true, end); err != nil {
		t.Fatal(err)
	}
	if sg, found := sightingOf(t, s, "mixed", m, "m1"); !found || sg.Scope != 0 {
		t.Errorf("the older-scope film of the unfinished kind: found %v at scope %d, want kept at 0", found, sg.Scope)
	}
	if _, _, found := holderOf(t, s, movieKey(t, 600)); !found {
		t.Error("the older-scope film lost its key record")
	}
	if sg, found := sightingOf(t, s, "mixed", q, "q1"); !found || sg.Scope != 0 {
		t.Errorf("the unread root's older-scope row: found %v at scope %d, want kept at 0", found, sg.Scope)
	}

	w = wholePass(t, s, "mixed")
	observe(t, s, "mixed", w, p, episode("p1", 1, 1, "/tv/P/e1.mkv"))
	finish(t, s, "mixed", w)
	for _, r := range []struct {
		root mediasource.Root
		item string
	}{{m, "m1"}, {q, "q1"}} {
		if _, found := sightingOf(t, s, "mixed", r.root, r.item); found {
			t.Errorf("a complete walk not seeing %s kept its older-scope row", r.item)
		}
	}
}

// TestOlderScopeReads: after a bump no read serves the source's older-scope
// rows, before the next walk replaces them; another source's are served.
func TestOlderScopeReads(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "sonarr", "radarr")
	reconcile(t, s, "sonarr", prints(1, 1))
	ff, lost, m := firefly(t, "ff", fireflyEvidence()), series("lost", 0), movie("m", 600)
	passOver(t, s, "sonarr", report{ff, fireflyEpisodes()}, report{lost, []mediasource.Item{episode("l1", 1, 1, "/tv/Lost/e1.mkv")}})
	passOver(t, s, "radarr", report{m, []mediasource.Item{film("m1", "/movies/m.mkv")}})
	k := epKey(t, fireflyTVDB, 1, 1)
	rec, _, _ := holderOf(t, s, k)
	inst := InstanceID(rec.Inst)
	bump(t, s, "sonarr")

	served := func(step string, want bool) {
		t.Helper()
		if _, _, found, err := s.Item(t.Context(), k); err != nil || found != want {
			t.Errorf("%s: Item found %v (%v), want %v", step, found, err, want)
		}
		if _, found, err := s.ItemRow(t.Context(), k); err != nil || found != want {
			t.Errorf("%s: ItemRow found %v (%v), want %v", step, found, err, want)
		}
		if _, found, err := s.Root(t.Context(), k.Root()); err != nil || found != want {
			t.Errorf("%s: Root found %v (%v), want %v", step, found, err, want)
		}
		if rows, _, err := s.Items(t.Context(), k.Root(), "", 500); err != nil || (len(rows) > 0) != want {
			t.Errorf("%s: Items %d rows (%v), want served %v", step, len(rows), err, want)
		}
		if ts, err := s.RootTargets(t.Context(), k.Root()); err != nil || (len(ts) > 0) != want {
			t.Errorf("%s: RootTargets %v (%v), want served %v", step, ts, err, want)
		}
		if _, found := storedEvidence(t, s, "sonarr", "ff"); found != want {
			t.Errorf("%s: RootEvidence found %v, want %v", step, found, want)
		}
		if n := len(allRoots(t, s, 500)); n != map[bool]int{false: 1, true: 2}[want] {
			t.Errorf("%s: Roots lists %d, want served %v beside radarr's", step, n, want)
		}
	}
	served("after the bump", false)
	if rows, _, err := s.Unidentified(t.Context(), "", 500); err != nil || len(rows) != 0 {
		t.Errorf("Unidentified after the bump: %d rows (%v), want none", len(rows), err)
	}
	if ts, err := s.RootTargets(t.Context(), movieKey(t, 600).Root()); err != nil || len(ts) != 1 {
		t.Errorf("radarr's RootTargets %v (%v), want its root", ts, err)
	}
	if err := s.BeginDeliver(t.Context(), videoOf(t, s, inst), pendingDeliver(t, inst, managedName, 1, k)); err == nil {
		t.Error("BeginDeliver staged a delivery to an older-scope item")
	}

	w := wholePass(t, s, "sonarr")
	observe(t, s, "sonarr", w, ff, fireflyEpisodes()...)
	served("observed under the new scope", true)
	rec, _, _ = holderOf(t, s, k)
	beginDeliver(t, s, pendingDeliver(t, InstanceID(rec.Inst), managedName, 1, k))
}

// A file whose lower-numbered episode is still an older-scope row while the
// open walk has observed its higher-numbered one is a refresh target, and
// only the current item counts toward the root's coverage.
func TestPartlyReobservedFile(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "sonarr")
	reconcile(t, s, "sonarr", prints(1, 1))
	x := series("x", 300)
	const path = "/tv/X/e1e2.mkv"
	passOver(t, s, "sonarr", report{x, []mediasource.Item{episode("e1", 1, 1, path), episode("e2", 1, 2, path)}})
	bump(t, s, "sonarr")
	w := wholePass(t, s, "sonarr")
	observe(t, s, "sonarr", w, x, episode("e2", 1, 2, path))
	root := epKey(t, 300, 1, 2).Root()
	ts, err := s.RootTargets(t.Context(), root)
	if err != nil || len(ts) != 1 || !slices.Equal(ts[0].VideoPaths, []string{path}) {
		t.Errorf("RootTargets = %+v (%v), want the file through its current item", ts, err)
	}
	row, found, err := s.Root(t.Context(), root)
	if err != nil || !found || len(row.Counts) == 0 {
		t.Fatalf("Root = %+v %v (%v), want the root with counts", row, found, err)
	}
	for _, c := range row.Counts {
		if c.Items != 1 {
			t.Errorf("%s counts %d items, want only the current one", c.Target, c.Items)
		}
	}
}

// A connection edit waiting for ConfirmScope makes the source no refresh
// target, since its rows may name another instance's roots; the instance
// confirming it restores them.
func TestPendingSourceIsNoTarget(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "sonarr")
	reconcile(t, s, "sonarr", prints(1, 1))
	storeCursor(t, s, "sonarr", "inst-a")
	x := series("x", 300)
	passOver(t, s, "sonarr", report{x, []mediasource.Item{episode("e1", 1, 1, "/tv/X/e1.mkv")}})
	root := epKey(t, 300, 1, 1).Root()
	if c := reconcile(t, s, "sonarr", prints(2, 1)); c != ScopePending {
		t.Fatalf("a connection edit under inst-a's cursor: %v, want pending", c)
	}
	if ts, err := s.RootTargets(t.Context(), root); err != nil || len(ts) != 0 {
		t.Errorf("RootTargets while pending = %+v (%v), want none", ts, err)
	}
	if confirm(t, s, "sonarr", "inst-a") {
		t.Fatal("the cursor's own instance bumped")
	}
	if ts, err := s.RootTargets(t.Context(), root); err != nil || len(ts) != 1 {
		t.Errorf("RootTargets once confirmed = %+v (%v), want the root", ts, err)
	}
}

func TestDropCursor(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "sonarr")
	storeCursor(t, s, "sonarr", "")
	if err := s.DropCursor(t.Context(), "sonarr"); err != nil || hasCursor(t, s, "sonarr") {
		t.Errorf("DropCursor = %v, cursor kept %v; want it deleted", err, hasCursor(t, s, "sonarr"))
	}
	if err := s.DropCursor(t.Context(), "gone"); !errors.Is(err, ErrSourceInactive) {
		t.Errorf("DropCursor of an inactive source = %v, want ErrSourceInactive", err)
	}
}
