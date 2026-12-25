package statedb

import (
	"bytes"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/timing"
)

// titleState is one key's state the tests tell apart: its record's native
// item, its lock's time, its downloads, and its instance's path, managed
// file names and their hashes' first bytes and baselines.
type titleState struct {
	item      mediasource.NativeID
	path      string
	files     []string
	sums      []byte
	baselines []string
	lockAt    int64
	downloads int
}

func stateOf(t *testing.T, s *Store, k media.Key) (titleState, bool) {
	t.Helper()
	rec, inst, found := holderOf(t, s, k)
	if !found || rec.Held {
		return titleState{}, false
	}
	st := titleState{item: rec.Item, path: inst.VideoPath, downloads: historyOf(t, s, k)}
	if lk, locked := getRow(t, s, s.t.locks, lockKey{Key: k, Tag: enTag, Variant: language.Standard}); locked {
		st.lockAt = lk.At.UnixNano()
	}
	recs, err := s.Files(t.Context(), InstanceID(rec.Inst))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		st.files, st.sums = append(st.files, r.Name), append(st.sums, r.Identity.SHA256[0])
		cues, _, err := s.Baseline(t.Context(), r.Inst, r.Name)
		if err != nil {
			t.Fatal(err)
		}
		st.baselines = append(st.baselines, string(timing.AppendCues(nil, cues)))
	}
	return st, true
}

func sameState(a, b *titleState) bool {
	return a.item == b.item && a.path == b.path && a.lockAt == b.lockAt && a.downloads == b.downloads &&
		slices.Equal(a.files, b.files) && bytes.Equal(a.sums, b.sums) && slices.Equal(a.baselines, b.baselines)
}

// twoManaged stores series x (tvdb 300) with e1 and e2 as items, each
// delivered its own managed file and baseline and locked at its own time.
func twoManaged(t *testing.T, a, b mediasource.Item) (*Store, [3]media.Key) {
	t.Helper()
	s, _ := newLibrary(t, "sonarr")
	passOver(t, s, "sonarr", report{series("x", 300), []mediasource.Item{a, b}})
	ks := [3]media.Key{epKey(t, 300, 1, 1), epKey(t, 300, 1, 2), epKey(t, 300, 1, 3)}
	for i, it := range []mediasource.Item{a, b} {
		rec, _, _ := holderOf(t, s, ks[i])
		inst := InstanceID(rec.Inst)
		d := pendingDeliver(t, inst, stemOf(it.VideoPath)+".en.srt", byte(i+1), ks[i])
		d.Baseline = cuesOf(t, "cue of "+string(it.Native))
		deliver(t, s, d)
		update(t, s, putLock(s, ks[i], lockedAt.Add(time.Duration(i+1))))
	}
	return s, ks
}

func stemOf(p string) string { return strings.TrimSuffix(filepath.Base(p), ".mkv") }

// TestRenumberChainAndSwap: a renumbering that moves keys along a chain
// (1 to 2, 2 to 3) or swaps two, with or without renames by Variant,
// carries each key's locks, downloads, managed files and baselines to the
// item's new key whatever the listing order.
func TestRenumberChainAndSwap(t *testing.T) {
	t.Parallel()
	a := withVariant(episode("e1", 1, 1, "/tv/X/a.mkv"), "fa")
	b := withVariant(episode("e2", 1, 2, "/tv/X/b.mkv"), "fb")
	cases := []struct {
		name   string
		report []mediasource.Item
		// moved[i] is the key index the key i's state lands under, -1 none.
		moved [2]int
	}{
		{"chain with renames", []mediasource.Item{at(numbered(a, 2), "/tv/X/b.mkv"), at(numbered(b, 3), "/tv/X/c.mkv")}, [2]int{1, 2}},
		{"swap with renames", []mediasource.Item{at(numbered(a, 2), "/tv/X/b.mkv"), at(numbered(b, 1), "/tv/X/a.mkv")}, [2]int{1, 0}},
		{"chain at unchanged paths", []mediasource.Item{numbered(a, 2), numbered(b, 3)}, [2]int{1, 2}},
		{"swap at unchanged paths", []mediasource.Item{numbered(a, 2), numbered(b, 1)}, [2]int{1, 0}},
	}
	for _, c := range cases {
		for _, reversed := range []bool{false, true} {
			name := c.name
			if reversed {
				name += " listed in reverse"
			}
			t.Run(name, func(t *testing.T) {
				s, ks := twoManaged(t, a, b)
				var before [2]titleState
				for i := range before {
					before[i], _ = stateOf(t, s, ks[i])
				}
				items := slices.Clone(c.report)
				if reversed {
					slices.Reverse(items)
				}
				passOver(t, s, "sonarr", report{series("x", 300), items})
				landed := map[int]bool{}
				for i, to := range c.moved {
					landed[to] = true
					got, found := stateOf(t, s, ks[to])
					want := before[i]
					want.path = c.report[i].VideoPath
					for j, f := range want.files {
						want.files[j] = stemOf(want.path) + f[len(stemOf(before[i].path)):]
					}
					if !found || !sameState(&got, &want) {
						t.Errorf("%s = %+v (found %v), want key %d's state %+v", ks[to], got, found, i+1, want)
					}
				}
				for i, k := range ks {
					if landed[i] {
						continue
					}
					if _, _, found := holderOf(t, s, k); found || hasLock(t, s, k) || historyOf(t, s, k) != 0 {
						t.Errorf("%s kept a record, lock or download after the move", k)
					}
				}
			})
		}
	}
}

// TestTwoSourcesOneEpisode: when one of two sources claiming an episode
// at the same file corrects or loses its id, the key's title state stays
// with the source still claiming it, and the file's managed files follow
// the file.
func TestTwoSourcesOneEpisode(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (*Store, media.Key, InstanceID) {
		t.Helper()
		s, _ := newLibrary(t, "hd", "uhd")
		passOver(t, s, "hd", report{series("x", 300), []mediasource.Item{e1}})
		passOver(t, s, "uhd", report{series("u", 300), []mediasource.Item{episode("u1", 1, 1, e1.VideoPath)}})
		k := epKey(t, 300, 1, 1)
		rec, _, _ := holderOf(t, s, k)
		inst := InstanceID(rec.Inst)
		deliver(t, s, pendingDeliver(t, inst, e1Subtitle, 1, k))
		update(t, s, putLock(s, k, lockedAt))
		return s, k, inst
	}
	t.Run("id corrected in one source", func(t *testing.T) {
		s, k, inst := setup(t)
		passOver(t, s, "hd", report{series("x", 400), []mediasource.Item{e1}})
		if rec, _, found := holderOf(t, s, k); !found || rec.Held || rec.Source != "uhd" || !hasLock(t, s, k) || historyOf(t, s, k) != 1 {
			t.Errorf("the key the other source claims = %+v found %v, lock %v, downloads %d; want uhd's with its lock and download",
				rec, found, hasLock(t, s, k), historyOf(t, s, k))
		}
		k400 := epKey(t, 400, 1, 1)
		if got := wantState(t, s, k400, false, 0, 1); got != inst {
			t.Errorf("the corrected key is on instance %d, want the file's %d", got, inst)
		}
	})
	t.Run("id lost in the owning source", func(t *testing.T) {
		s, k, inst := setup(t)
		passOver(t, s, "hd", report{series("x", 0), []mediasource.Item{unplaced(e1)}})
		if _, found := holdOf(t, s, k); found {
			t.Error("the key another source claims was held")
		}
		rec, row, found := holderOf(t, s, k)
		if !found || rec.Source != "uhd" || InstanceID(rec.Inst) != inst || row.Owner != "uhd" || !hasLock(t, s, k) {
			t.Errorf("the key = %+v on %+v found %v, want uhd's on instance %d with its lock", rec, row, found, inst)
		}
		if n := filesOf(t, s, inst); n != 1 {
			t.Errorf("the shared file has %d managed files, want 1", n)
		}
		passOver(t, s, "uhd", report{series("u", 300), []mediasource.Item{episode("u1", 1, 1, e1.VideoPath)}})
		if rec, _, _ := holderOf(t, s, k); InstanceID(rec.Inst) != inst {
			t.Errorf("uhd's next pass moved the key to instance %d", rec.Inst)
		}
	})
}

// TestRetiringTheOriginalHolder: when the claimant that held a disputed
// key leaves, the last claimant takes the key with its lock.
func TestRetiringTheOriginalHolder(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "sonarr")
	k := epKey(t, 100, 1, 1)
	ea := []mediasource.Item{episode("a1", 1, 1, "/tv/A/e1.mkv")}
	eb := []mediasource.Item{episode("b1", 1, 1, "/tv/B/e1.mkv")}
	passOver(t, s, "sonarr", report{series("a", 100), ea})
	update(t, s, putLock(s, k, lockedAt))
	passOver(t, s, "sonarr", report{series("a", 100), ea}, report{series("b", 100), eb})
	passOver(t, s, "sonarr", report{series("b", 100), eb})
	if rec, _, found := holderOf(t, s, k); !found || rec.Held || rec.Item != "b1" || !hasLock(t, s, k) {
		t.Errorf("the key = %+v found %v lock %v, want b1's with the lock", rec, found, hasLock(t, s, k))
	}
}

// TestHeldMemberKeepsSharedFile: a two-episode file whose one member is
// held keeps its managed files when the other member leaves, and the held
// member reclaims them.
func TestHeldMemberKeepsSharedFile(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "sonarr")
	const path = "/tv/X/e1e2.mkv"
	a, b := episode("e1", 1, 1, path), episode("e2", 1, 2, path)
	passOver(t, s, "sonarr", report{series("x", 300), []mediasource.Item{a, b}})
	k1, k2 := epKey(t, 300, 1, 1), epKey(t, 300, 1, 2)
	rec, _, _ := holderOf(t, s, k1)
	inst := InstanceID(rec.Inst)
	deliver(t, s, pendingDeliver(t, inst, "e1e2.en.srt", 1, k1, k2))
	passOver(t, s, "sonarr", report{series("x", 300), []mediasource.Item{unplaced(a), b}})
	if h, found := holdOf(t, s, k1); !found || InstanceID(h.Inst) != inst {
		t.Fatalf("the unplaced member's hold = %+v found %v, want it naming instance %d", h, found, inst)
	}
	passOver(t, s, "sonarr", report{series("x", 300), []mediasource.Item{unplaced(a)}})
	if n := filesOf(t, s, inst); n != 1 {
		t.Errorf("the held member's file has %d managed files after the other left, want 1", n)
	}
	passOver(t, s, "sonarr", report{series("x", 300), []mediasource.Item{a}})
	if got := wantState(t, s, k1, true, 1, 1); got != inst {
		t.Errorf("the reclaimed member is on instance %d, want %d", got, inst)
	}
}

// TestIDLossWithUpgrade: an id lost while the file is upgraded holds the
// key at once, so the old file admits no write before the walk ends.
func TestIDLossWithUpgrade(t *testing.T) {
	t.Parallel()
	s, k1, inst := managedEpisode(t, withVariant(e1, "f1"))
	p := wholePass(t, s, "sonarr")
	observe(t, s, "sonarr", p, series("x", 0), unplaced(at(withVariant(e1, "f2"), "/tv/X/e1.proper.mkv")))
	if _, found := holdOf(t, s, k1); !found {
		t.Error("the key is not held mid-walk")
	}
	if err := s.BeginDeliver(t.Context(), videoOf(t, s, inst), pendingDeliver(t, inst, "e1.fr.srt", 2, k1)); !errors.Is(err, ErrKeyHeld) {
		t.Errorf("BeginDeliver to the old file mid-walk = %v, want ErrKeyHeld", err)
	}
	finish(t, s, "sonarr", p)
}

// TestRecycledFileIDAfterScopeChange: another movie at a held movie's path
// with the same file id, read after a scope change, starts with no
// managed files.
func TestRecycledFileIDAfterScopeChange(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "radarr")
	reconcile(t, s, "radarr", prints(1, 1))
	m := withVariant(film("m1", "/movies/M.mkv"), "7")
	passOver(t, s, "radarr", report{movie("m", 600), []mediasource.Item{m}})
	rec, _, _ := holderOf(t, s, movieKey(t, 600))
	inst := InstanceID(rec.Inst)
	deliver(t, s, pendingDeliver(t, inst, "M.en.srt", 1, movieKey(t, 600)))
	passOver(t, s, "radarr", report{movie("m", 0), []mediasource.Item{m}})
	bump(t, s, "radarr")
	n := withVariant(film("n1", "/movies/M.mkv"), "7")
	passOver(t, s, "radarr", report{movie("n", 700), []mediasource.Item{n}})
	wantState(t, s, movieKey(t, 700), false, 0, 0)
}

// TestPinnedCorrectionWaits: an id correction reaching an instance a
// pending write pins is refused whole, so the write settles under the old
// key, and the next pass moves it.
func TestPinnedCorrectionWaits(t *testing.T) {
	t.Parallel()
	s, k1, inst := managedEpisode(t, e1)
	beginDeliver(t, s, pendingDeliver(t, inst, "e1.fr.srt", 2, k1))
	p := wholePass(t, s, "sonarr")
	if err := s.ObserveItems(t.Context(), "sonarr", p, series("x", 400), []mediasource.Item{e1}); !errors.Is(err, errPinned) {
		t.Fatalf("ObserveItems over a pinned instance = %v, want errPinned", err)
	}
	if _, err := s.FinishPass(t.Context(), "sonarr", p, false, PassEnd{}); err != nil {
		t.Fatal(err)
	}
	endDeliver(t, s, inst, "e1.fr.srt", true)
	if historyOf(t, s, k1) != 2 {
		t.Errorf("the settled write left %d downloads under the old key, want 2", historyOf(t, s, k1))
	}
	passOver(t, s, "sonarr", report{series("x", 400), []mediasource.Item{e1}})
	wantState(t, s, epKey(t, 400, 1, 1), true, 2, 2)
}

// TestRestemKeepsCollidingNames: a rename whose new stem is the name of
// another record keeps both records.
func TestRestemKeepsCollidingNames(t *testing.T) {
	t.Parallel()
	s, k1, inst := managedEpisode(t, withVariant(e1, "f1"))
	deliver(t, s, pendingDeliver(t, inst, "renamed.en.srt", 2, k1))
	passOver(t, s, "sonarr", report{series("x", 300), []mediasource.Item{at(withVariant(e1, "f1"), "/tv/X/renamed.mkv")}})
	recs, err := s.Files(t.Context(), inst)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, r := range recs {
		names = append(names, r.Name)
	}
	if want := []string{e1Subtitle, "renamed.en.srt"}; !slices.Equal(names, want) {
		t.Errorf("records %q, want %q kept", names, want)
	}
}

// TestOlderScopeHoldOfAnotherFile: after a scope change, a walk listing a
// keyed movie's other file with no id holds the old key for the walk and
// releases it at the walk's end.
func TestOlderScopeHoldOfAnotherFile(t *testing.T) {
	t.Parallel()
	s, _ := newLibrary(t, "radarr")
	reconcile(t, s, "radarr", prints(1, 1))
	passOver(t, s, "radarr", report{movie("m", 600), []mediasource.Item{withVariant(film("m1", "/movies/M.mkv"), "a")}})
	k := movieKey(t, 600)
	update(t, s, putLock(s, k, lockedAt))
	bump(t, s, "radarr")
	p := wholePass(t, s, "radarr")
	observe(t, s, "radarr", p, movie("m", 0), withVariant(film("m1", "/movies/M.proper.mkv"), "b"))
	if h, found := holdOf(t, s, k); !found || h.Scope != 0 {
		t.Errorf("mid-walk hold %+v found %v, want the old key held at scope 0", h, found)
	}
	finish(t, s, "radarr", p)
	if _, found := holdOf(t, s, k); found {
		t.Error("the walk's end kept an older-scope hold")
	}
	if _, _, found := holderOf(t, s, k); found || hasLock(t, s, k) {
		t.Error("the released key kept its record or lock")
	}
}

// TestRenumberIntoOccupiedOrSharedKey: a chain whose last link moves into
// a key that stays occupied, and two items wanting one key, move no key,
// so each key keeps its own lock whatever the listing order.
func TestRenumberIntoOccupiedOrSharedKey(t *testing.T) {
	t.Parallel()
	var four []mediasource.Item
	for i, n := range []string{"a", "b", "c", "d"} {
		four = append(four, withVariant(episode("e"+n, 1, i+1, "/tv/X/"+n+".mkv"), "f"+n))
	}
	const shared = "/tv/X/ab.mkv"
	two := []mediasource.Item{episode("e1", 1, 1, shared), episode("e3", 1, 3, shared)}
	cases := []struct {
		name   string
		base   []mediasource.Item
		report []mediasource.Item
		// locked[i] is the lock time key i+1 keeps, 0 for none.
		locked []int
	}{
		{"chain of three into an occupied key", four, []mediasource.Item{numbered(four[0], 2), numbered(four[1], 3), numbered(four[2], 4), unplaced(four[3])}, []int{1, 2, 3, 4}},
		{"two items wanting one key", two, []mediasource.Item{numbered(two[0], 2), numbered(two[1], 2)}, []int{1, 0, 3}},
	}
	for _, c := range cases {
		for _, reversed := range []bool{false, true} {
			name := c.name
			if reversed {
				name += " listed in reverse"
			}
			t.Run(name, func(t *testing.T) {
				s, _ := newLibrary(t, "sonarr")
				passOver(t, s, "sonarr", report{series("x", 300), c.base})
				for i, at := range c.locked {
					if at != 0 {
						update(t, s, putLock(s, epKey(t, 300, 1, i+1), lockedAt.Add(time.Duration(at))))
					}
				}
				items := slices.Clone(c.report)
				if reversed {
					slices.Reverse(items)
				}
				passOver(t, s, "sonarr", report{series("x", 300), items})
				for i, at := range c.locked {
					k := epKey(t, 300, 1, i+1)
					lk, ok := getRow(t, s, s.t.locks, lockKey{Key: k, Tag: enTag, Variant: language.Standard})
					if ok != (at != 0) || ok && lk.At != lockedAt.Add(time.Duration(at)) {
						t.Errorf("%s lock %v at %v, want key %d's own lock (%d)", k, ok, lk.At.Sub(lockedAt), i+1, at)
					}
				}
			})
		}
	}
}
