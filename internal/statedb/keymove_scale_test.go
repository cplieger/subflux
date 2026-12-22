//go:build statedb_scale && !race

// The scale tests time the store, so they build only with the statedb_scale
// tag and never under the race detector, whose instrumentation costs several
// times what the store does. CI runs them in its tags pass, which reads the
// tag from .go-test-tags and tests without the race detector.

package statedb

import (
	"fmt"
	"testing"
	"time"

	"github.com/cplieger/bolttable"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// bestOf3 is cost's shortest time at n of three runs, so one run slowed by
// other work on the host does not decide the result.
func bestOf3(t *testing.T, n int, cost func(t *testing.T, n int) time.Duration) time.Duration {
	t.Helper()
	var b time.Duration
	for i := range 3 {
		if d := cost(t, n); i == 0 || d < b {
			b = d
		}
	}
	return b
}

// linear fails t unless cost at eight times base takes at most four times
// eight times as long as at base: a quadratic cost shows about 64, and the
// bound of 32 is half that, so a loaded host slowing the large sample up to
// fourfold passes while such a cost still fails. noiseFactor is that four,
// shared with TestHoldCostIgnoresUnrelatedOverlaps.
func linear(t *testing.T, base int, cost func(t *testing.T, n int) time.Duration) {
	t.Helper()
	small, large := bestOf3(t, base, cost), bestOf3(t, 8*base, cost)
	if ratio := float64(large) / float64(small); ratio > 8*noiseFactor {
		t.Errorf("%d took %v, %.0f times the %v of %d; want about 8, never near the 64 of a quadratic cost", 8*base, large, ratio, small, base)
	}
}

// noiseFactor is how many times longer a loaded host may make the large
// sample of a scale test than its cost alone would.
const noiseFactor = 4

// inWrite runs fn ten times on one observing write of sonarr in s,
// answering how long the runs took; ten keep a sample long enough to time.
// The runs share the write, so each run after the first sees what the
// earlier ones wrote.
func inWrite(t *testing.T, s *Store, prepare, fn func(o *observation) error) time.Duration {
	t.Helper()
	var took time.Duration
	update(t, s, func(tx *bolttable.Tx) error {
		o, err := s.newObservation(tx, "sonarr", 0)
		if err != nil {
			return err
		}
		if err := prepare(o); err != nil {
			return err
		}
		start := time.Now()
		for range 10 {
			if err := fn(o); err != nil {
				return err
			}
		}
		took = time.Since(start)
		return nil
	})
	return took
}

// packPlanTime is how long the plan takes for one series' n episodes, each
// reported with a new file id, after the write retired each one's old
// file at the same path. No old file is the new one, so the plan moves
// nothing.
func packPlanTime(t *testing.T, n int) time.Duration {
	t.Helper()
	s, _ := newLibrary(t, "sonarr")
	root := series("x", 300)
	items := make([]mediasource.Item, 0, n)
	for e := 1; e <= n; e++ {
		items = append(items, withVariant(episode(fmt.Sprintf("e%d", e), 1, e, fmt.Sprintf("/tv/x/e%d.mkv", e)), fmt.Sprintf("new%d", e)))
	}
	keyOf := keyedBy(&root)
	dup := duplicates(keyOf, items)
	return inWrite(t, s, func(o *observation) error {
		for i := range items {
			o.holdable[epKey(t, 300, 1, i+1)] = holdRow{
				Source: "sonarr", Item: items[i].Native, Variant: mediasource.NativeID(fmt.Sprintf("old%d", i+1)), VideoPath: items[i].VideoPath,
				Root: nativeRefRow{ID: root.Native.ID, Kind: uint8(root.Native.Kind)}, Scope: o.scope,
			}
		}
		return nil
	}, func(o *observation) error {
		return o.plan(rootRef{Source: "sonarr", Root: root.Native}, keyOf, items, false, dup)
	})
}

// TestSeasonPackPlanCostIsLinear: planning a season pack or a bulk upgrade
// of a large series, where every episode's old file was retired in the
// same write, costs in proportion to the episodes, not their square.
func TestSeasonPackPlanCostIsLinear(t *testing.T) {
	linear(t, 1000, packPlanTime)
}

// sharedTime is how long sonarr's pass takes renumbering every episode of
// roots series of ten, which sonarr2 also lists at the same paths.
func sharedTime(t *testing.T, roots int) time.Duration {
	t.Helper()
	s, _ := newLibrary(t, "sonarr", "sonarr2")
	rs := make([]report, 0, roots)
	for r := range roots {
		items := make([]mediasource.Item, 0, 10)
		for e := 1; e <= 10; e++ {
			items = append(items, episode(fmt.Sprintf("r%de%d", r, e), 1, e, fmt.Sprintf("/tv/S%d/e%d.mkv", r, e)))
		}
		rs = append(rs, report{series(fmt.Sprintf("s%d", r), uint64(1000+r)), items})
	}
	passOver(t, s, "sonarr", rs...)
	passOver(t, s, "sonarr2", rs...)
	for i := range rs {
		for j := range rs[i].items {
			rs[i].items[j].Numbering.Episode += 10
		}
	}
	start := time.Now()
	passOver(t, s, "sonarr", rs...)
	return time.Since(start)
}

// TestSharedLibraryCostIsLinear: renumbering a library a second source
// also lists costs in proportion to the library, not its square.
func TestSharedLibraryCostIsLinear(t *testing.T) {
	linear(t, 50, sharedTime)
}

// chainTime is how long accepting n moves takes in which each key moves
// to the next one's key and the top key's record stays, so each move is
// refused only once the one above it is.
func chainTime(t *testing.T, n int) time.Duration {
	t.Helper()
	s, _ := newLibrary(t, "sonarr")
	keys := make([]media.Key, 0, n+1)
	for e := 1; e <= n+1; e++ {
		keys = append(keys, epKey(t, 300, 1, e))
	}
	update(t, s, func(tx *bolttable.Tx) error {
		for i, k := range keys {
			if err := s.t.items.Put(tx, k, &itemRow{Source: "sonarr", Item: mediasource.NativeID(fmt.Sprintf("e%d", i+1)), Root: nativeRefRow{ID: "x", Kind: uint8(media.Episode)}}); err != nil {
				return err
			}
		}
		return nil
	})
	moves := make([]keyMove, 0, n)
	for i := range n {
		moves = append(moves, keyMove{from: keys[i], to: keys[i+1]})
	}
	return inWrite(t, s, func(*observation) error { return nil }, func(o *observation) error {
		out, err := o.accept(moves)
		if err == nil && len(out) != 0 {
			t.Errorf("accept kept %d moves of a blocked chain of %d; want none", len(out), n)
		}
		return err
	})
}

// TestBlockedChainCostIsLinear: a chain of key moves, each blocked by the
// one above it, is refused in time proportional to its length.
func TestBlockedChainCostIsLinear(t *testing.T) {
	linear(t, 1000, chainTime)
}

// historyTime is how long finding the download history of n moving keys
// takes, each key with one download of its own.
func historyTime(t *testing.T, n int) time.Duration {
	t.Helper()
	s, _ := newLibrary(t, "sonarr")
	prefixes := make([][]byte, 0, n)
	update(t, s, func(tx *bolttable.Tx) error {
		for e := 1; e <= n; e++ {
			k := epKey(t, 300, 1, e)
			prefixes = append(prefixes, k.Bytes())
			if err := putDownload(s, uint64(e), 0, k)(tx); err != nil {
				return err
			}
		}
		return nil
	})
	return inWrite(t, s, func(*observation) error { return nil }, func(o *observation) error {
		seqs, err := o.historyUnder(prefixes)
		if err == nil && len(seqs) != n {
			t.Errorf("found %d downloads of %d keys with one each", len(seqs), n)
		}
		return err
	})
}

// TestHistoryMoveCostIsLinear: finding the history of many moving keys
// costs in proportion to their downloads, not their square.
func TestHistoryMoveCostIsLinear(t *testing.T) {
	linear(t, 2000, historyTime)
}

// holdTime is how long holding fifty lost keys takes in a write whose
// store holds n overlap rows, none naming a held key.
func holdTime(t *testing.T, n int) time.Duration {
	t.Helper()
	s, _ := newLibrary(t, "sonarr", "sonarr2")
	update(t, s, func(tx *bolttable.Tx) error {
		for i := range n {
			owner := media.SourceID("sonarr")
			if i%2 == 1 {
				owner = "sonarr2"
			}
			ref := itemRef{Source: "sonarr2", Root: mediasource.NativeRef{ID: "y", Kind: media.Episode}, Item: mediasource.NativeID(fmt.Sprintf("o%d", i))}
			if err := s.t.overlaps.Put(tx, ref, &overlapRow{Owner: owner, Key: rowKey{k: epKey(t, 900, 1, i+1)}}); err != nil {
				return err
			}
		}
		return nil
	})
	lost := make([]media.Key, 0, 50)
	for e := 1; e <= 50; e++ {
		lost = append(lost, epKey(t, 300, 1, e))
	}
	return inWrite(t, s, func(o *observation) error {
		for i, k := range lost {
			o.holdable[k] = holdRow{
				Source: "sonarr", Item: mediasource.NativeID(fmt.Sprintf("e%d", i+1)), VideoPath: fmt.Sprintf("/tv/x/e%d.mkv", i+1),
				Root: nativeRefRow{ID: "x", Kind: uint8(media.Episode)}, Scope: o.scope,
			}
		}
		return nil
	}, func(o *observation) error {
		rest, err := o.hold(lost)
		if err == nil && len(rest) != 0 {
			t.Errorf("hold left %d of %d holdable keys unheld", len(rest), len(lost))
		}
		return err
	})
}

// TestHoldCostIgnoresUnrelatedOverlaps: holding a write's lost keys
// reads only the overlaps naming them, so its cost does not grow with
// the overlaps a shared library stores for other keys. A cost that read
// every overlap would take about 8 times as long at eight times the rows;
// the bound of noiseFactor is half that, so a loaded host slowing the large
// sample up to fourfold passes while such a read still fails.
func TestHoldCostIgnoresUnrelatedOverlaps(t *testing.T) {
	small, large := bestOf3(t, 2000, holdTime), bestOf3(t, 16000, holdTime)
	if ratio := float64(large) / float64(small); ratio > noiseFactor {
		t.Errorf("16000 overlaps took %v, %.1f times the %v of 2000; want about 1, never near the 8 of a read of every overlap", large, ratio, small)
	}
}
