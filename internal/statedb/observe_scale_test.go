package statedb

import (
	"fmt"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/mediasource"
)

// walkTime is how long a second whole pass over roots series of ten
// episodes each takes.
func walkTime(t *testing.T, roots int) time.Duration {
	t.Helper()
	s, _ := newLibrary(t, "sonarr")
	rs := make([]report, 0, roots)
	for r := range roots {
		items := make([]mediasource.Item, 0, 10)
		for e := 1; e <= 10; e++ {
			items = append(items, withVariant(episode(fmt.Sprintf("r%de%d", r, e), 1, e, fmt.Sprintf("/tv/S%d/e%d.mkv", r, e)), fmt.Sprintf("f%d-%d", r, e)))
		}
		rs = append(rs, report{series(fmt.Sprintf("s%d", r), uint64(1000+r)), items})
	}
	passOver(t, s, "sonarr", rs...)
	start := time.Now()
	passOver(t, s, "sonarr", rs...)
	return time.Since(start)
}

// TestWalkCostIsLinear: a walk over eight times the series costs about
// eight times as much, not sixty-four, so a library of ordinary size
// walks in store time proportional to its size.
func TestWalkCostIsLinear(t *testing.T) {
	small, large := walkTime(t, 50), walkTime(t, 400)
	if ratio := float64(large) / float64(small); ratio > 24 {
		t.Errorf("a walk over 400 series took %v, %.0f times the %v of 50 series; want about 8", large, ratio, small)
	}
}
