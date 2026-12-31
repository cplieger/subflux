//go:build statedb_scale && !race

// These tests compare times, so they build only with the statedb_scale tag, which
// CI's tags pass reads from .go-test-tags, and never under the race detector.

package statedb

import (
	"fmt"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/mediasource"
)

// title is one series of a pass: its place in the list, its number and where its
// files are.
type title struct {
	n, number, episodes int
	files               string
}

func (l library) pass(src string, titles []title) time.Duration {
	l.t.Helper()
	start := time.Now()
	for _, t := range titles {
		items := make([]mediasource.Item, 0, t.episodes)
		for e := 1; e <= t.episodes; e++ {
			items = append(items, ep(fmt.Sprintf("%d-%d%s", t.n, e, t.files), e, fmt.Sprintf("/tv/%d/%d%s.mkv", t.n, e, t.files)))
		}
		number := uint64(0)
		if t.number > 0 {
			number = uint64(t.number)
		}
		l.report(src, series(fmt.Sprintf("s%d", t.n), number), items...)
	}
	return time.Since(start)
}

// triedAll puts a try on every episode there is.
func (l library) triedAll() {
	l.t.Helper()
	l.exec("insert into history(at, kind, site, target, variant, state, facts) select id, 1, 'all', 'en', 0, 3, '{}' from entries")
	l.exec("insert into history_episodes select t.name, e.season, e.episode, h.id from history h join entries e on e.id = h.at join titles t on t.id = e.title where h.site = 'all' and t.name is not null")
}

// TestCostGrowsWithTheLibrary: a pass over eight times as much takes about eight
// times as long and never near the sixty-four of a cost that grows with the square,
// also when every title of it has changed. A fixed cost can hide a growth, so a pass
// of this test proves none.
func TestCostGrowsWithTheLibrary(t *testing.T) {
	const noise = 4
	many := func(n int) (all []title) {
		for i := range n {
			all = append(all, title{n: i, number: 1000 + i, episodes: 10})
		}
		return all
	}
	long := func(n int) []title { return []title{{number: 1000, episodes: 10 * n}} }
	each := func(change func(*title)) func([]title) []title {
		return func(all []title) []title {
			out := append([]title(nil), all...)
			for i := range out {
				change(&out[i])
			}
			return out
		}
	}
	for _, c := range []struct {
		name    string
		library func(n int) []title
		then    func([]title) []title
		sources []string
	}{
		{"nothing is new", many, each(func(*title) {}), []string{"sonarr"}},
		{"every number is lost", many, each(func(t *title) { t.number = 0 }), []string{"sonarr"}},
		{"every number is another", many, each(func(t *title) { t.number += 100_000 }), []string{"sonarr"}},
		{"every number is another, which a second source has too", many, each(func(t *title) { t.number += 100_000 }), []string{"sonarr", "anime"}},
		{"every file is another", many, each(func(t *title) { t.files = "b" }), []string{"sonarr"}},
		{"every file is another, which a second source has too", many, each(func(t *title) { t.files = "b" }), []string{"sonarr", "anime"}},
		{"one long series gets other files", long, each(func(t *title) { t.files = "b" }), []string{"sonarr"}},
		{"one long series gets another number", long, each(func(t *title) { t.number++ }), []string{"sonarr"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			best := func(n int) time.Duration {
				var b time.Duration
				for i := range 3 {
					l := newLibrary(t, c.sources...)
					l.rulesOf(policyOf(t, "en", "fr"))
					first := c.library(n)
					for _, src := range c.sources {
						l.pass(src, first)
					}
					for _, s := range first {
						l.made(fmt.Sprintf("tvdb-%d", s.number), 1, "")
					}
					l.triedAll()
					if took := l.pass("sonarr", c.then(first)); i == 0 || took < b {
						b = took
					}
				}
				return b
			}
			const base = 25
			small, large := best(base), best(8*base)
			t.Logf("%v, then %v", small, large)
			if ratio := float64(large) / float64(small); ratio > 8*noise {
				t.Errorf("eight times as much takes %.0f times as long: %v, then %v", ratio, small, large)
			}
		})
	}
}

// TestCostOfLostNumbers: fifty episodes that lose their number cost no more in a library
// with eight times as many others that two sources share.
func TestCostOfLostNumbers(t *testing.T) {
	const noise = 4
	cost := func(others int) time.Duration {
		best := time.Hour
		for range 3 {
			l := newLibrary(t, "sonarr", "anime")
			l.rulesOf(policyOf(t, "en"))
			var all []title
			for i := range others {
				all = append(all, title{n: i, number: 1000 + i, episodes: 10})
			}
			lost := title{n: others, number: 999, episodes: 50}
			l.pass("sonarr", append(all, lost))
			l.pass("anime", all)
			l.triedAll()
			lost.number = 0
			best = min(best, l.pass("sonarr", []title{lost}))
		}
		return best
	}
	if few, many := cost(25), cost(200); many > noise*few {
		t.Errorf("among 200 others %v, among 25 %v", many, few)
	}
}

// TestCostOfABlockedChain: a long row of episodes that each take the next one's place,
// where the last place is taken, costs in proportion to its length.
func TestCostOfABlockedChain(t *testing.T) {
	cost := func(n int) time.Duration {
		moves := make([]shift[int], n)
		for i := range moves {
			moves[i] = shift[int]{from: i, to: i + 1}
		}
		best := time.Hour
		for range 5 {
			start := time.Now()
			if kept, err := allowed(moves, func(int) (bool, error) { return true, nil }); err != nil || len(kept) > 0 {
				t.Fatalf("%d moves kept, %v; want none", len(kept), err)
			}
			best = min(best, time.Since(start))
		}
		return best
	}
	if small, large := cost(250), cost(8000); large > 128*small { // 32 for a cost in proportion, 1,024 for its square
		t.Errorf("32 times as many take %v, %v for the few", large, small)
	}
}
