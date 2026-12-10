package statedb

import (
	"fmt"
	"testing"
	"time"

	"github.com/cplieger/bolttable"
	"github.com/cplieger/subflux/internal/mediasource"
)

// linear fails t unless cost at eight times base takes at most twice
// eight times as long as at base. Each size keeps the best of three runs,
// which bounds host load more tightly than one sample.
func linear(t *testing.T, base int, cost func(t *testing.T, n int) time.Duration) {
	t.Helper()
	best := func(n int) time.Duration {
		var b time.Duration
		for i := range 3 {
			if d := cost(t, n); i == 0 || d < b {
				b = d
			}
		}
		return b
	}
	small, large := best(base), best(8*base)
	if ratio := float64(large) / float64(small); ratio > 16 {
		t.Errorf("%d took %v, %.0f times the %v of %d; want about 8", 8*base, large, ratio, small, base)
	}
}

// inWrite runs fn ten times on one observing write of sonarr in s,
// answering how long the runs took; ten keep a sample long enough to time.
// fn must leave the write as it found it.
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
