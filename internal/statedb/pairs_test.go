package statedb

import (
	"math/rand/v2"
	"slices"
	"testing"
)

func at(name string, season, episode int) place {
	return place{name: name, season: season, episode: episode}
}

// one is an entry of its own file, at episode e of season 1 of tvdb-1.
func one(native, file string, e int) listed {
	return listed{native: native, file: file, path: "/tv/" + native + ".mkv", at: at("tvdb-1", 1, e)}
}

func (l listed) on(path string) listed { l.path = path; return l }

func (l listed) id(n uint64) listed { l.ownID = n; return l }

func (l listed) of(name string) listed { l.at.name = name; return l }

func TestPairedMoves(t *testing.T) {
	double := func(native string, e int) listed { return one(native, "f1", e).on("/tv/double.mkv") }
	for _, c := range []struct {
		name     string
		old, now []listed
		renamed  bool // the title has another public name
		want     []move
	}{
		{"nothing changed", []listed{one("a", "f1", 1)}, []listed{one("a", "f1", 1)}, false, nil},
		{"an episode renumbered", []listed{one("a", "f1", 1)}, []listed{one("a", "f1", 5)}, false, []move{{at("tvdb-1", 1, 1), at("tvdb-1", 1, 5)}}},
		{
			"two episodes trade numbers",
			[]listed{one("a", "f1", 1), one("b", "f2", 2)},
			[]listed{one("a", "f1", 2), one("b", "f2", 1)},
			false,
			[]move{{at("tvdb-1", 1, 1), at("tvdb-1", 1, 2)}, {at("tvdb-1", 1, 2), at("tvdb-1", 1, 1)}},
		},
		{
			"the files trade episodes, by their numbers",
			[]listed{one("a", "f1", 1), one("b", "f2", 2)},
			[]listed{one("a", "f2", 1).on("/tv/b.mkv"), one("b", "f1", 2).on("/tv/a.mkv")},
			false,
			[]move{{at("tvdb-1", 1, 2), at("tvdb-1", 1, 1)}, {at("tvdb-1", 1, 1), at("tvdb-1", 1, 2)}},
		},
		{"renumbered and renamed in one", []listed{one("a", "f1", 1)}, []listed{one("a", "f1", 5).on("/tv/new.mkv")}, false, []move{{at("tvdb-1", 1, 1), at("tvdb-1", 1, 5)}}},
		{"another file at another number", []listed{one("a", "f1", 1)}, []listed{one("x", "f9", 5)}, false, nil},
		{"the title's number corrected", []listed{one("a", "f1", 1)}, []listed{one("a", "f1", 1).of("tvdb-2")}, true, []move{{at("tvdb-1", 1, 1), at("tvdb-2", 1, 1)}}},
		{"another install's title under the same small numbers", []listed{one("a", "f1", 1)}, []listed{one("a", "f1", 1).of("tvdb-2").on("/tv/other.mkv")}, true, nil},
		{"the title's number lost", []listed{one("a", "f1", 1)}, []listed{one("a", "f1", 1).of("")}, true, nil},
		{"a double episode renumbered onto itself", []listed{double("a", 1), double("b", 2)}, []listed{double("a", 2), double("b", 3)}, false, []move{{at("tvdb-1", 1, 1), at("tvdb-1", 1, 2)}, {at("tvdb-1", 1, 2), at("tvdb-1", 1, 3)}}},
		{"an episode added to a file", []listed{double("a", 1)}, []listed{double("a", 1), double("b", 2)}, false, nil},
		{"a double episode under new inner ids, by its own", []listed{double("a", 1).id(901), double("b", 2).id(902)}, []listed{double("x", 2).id(901), double("y", 1).id(902)}, false, []move{{at("tvdb-1", 1, 1), at("tvdb-1", 1, 2)}, {at("tvdb-1", 1, 2), at("tvdb-1", 1, 1)}}},
		{"no file, by its own id", []listed{one("a", "", 1).on("").id(901)}, []listed{one("x", "", 2).on("").id(901)}, false, []move{{at("tvdb-1", 1, 1), at("tvdb-1", 1, 2)}}},
		{"no file and no id of its own", []listed{one("a", "", 1).on("")}, []listed{one("a", "", 2).on("")}, false, nil},
		{"two entries want one number", []listed{one("a", "f1", 1), one("b", "f2", 2)}, []listed{one("a", "f1", 3), one("b", "f2", 3)}, false, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := movesOf(c.old, c.now, paired(c.old, c.now, !c.renamed))
			if !slices.Equal(got, c.want) {
				t.Errorf("moves %v, want %v", got, c.want)
			}
			slices.Reverse(c.now)
			back := movesOf(c.old, c.now, paired(c.old, c.now, !c.renamed))
			slices.Reverse(back)
			if !slices.Equal(back, c.want) {
				t.Errorf("listed backwards: moves %v, want %v", back, c.want)
			}
		})
	}
}

func TestAllowed(t *testing.T) {
	e := func(n int) place { return at("tvdb-1", 1, n) }
	for _, c := range []struct {
		name  string
		moves []move
		taken []place
		want  []move
	}{
		{"into an empty place", []move{{e(1), e(2)}}, []place{e(1)}, []move{{e(1), e(2)}}},
		{"into a taken place", []move{{e(1), e(2)}}, []place{e(1), e(2)}, nil},
		{"a swap of two taken places", []move{{e(1), e(2)}, {e(2), e(1)}}, []place{e(1), e(2)}, []move{{e(1), e(2)}, {e(2), e(1)}}},
		{"a chain whose end is free", []move{{e(1), e(2)}, {e(2), e(3)}}, []place{e(1), e(2)}, []move{{e(1), e(2)}, {e(2), e(3)}}},
		{"a chain whose end is taken", []move{{e(1), e(2)}, {e(2), e(3)}, {e(3), e(4)}}, []place{e(1), e(2), e(3), e(4)}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := allowed(c.moves, func(at place) (bool, error) { return slices.Contains(c.taken, at), nil })
			if err != nil || !slices.Equal(got, c.want) {
				t.Errorf("allowed %v, %v; want %v", got, err, c.want)
			}
		})
	}
}

// TestAllowedAsWritten holds allowed to its own sentence, worked out the slow way: take
// away what ends on a kept place nobody leaves, until nothing changes.
func TestAllowedAsWritten(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	for range 20_000 {
		var moves []shift[int]
		for range rnd.IntN(8) {
			if m := (shift[int]{from: rnd.IntN(7), to: rnd.IntN(7)}); m.from != m.to && !slices.Contains(moves, m) {
				moves = append(moves, m)
			}
		}
		kept := rnd.IntN(1 << 7)
		taken := func(p int) (bool, error) { return kept>>p&1 == 1, nil }
		want := slices.DeleteFunc(slices.Clone(moves), func(m shift[int]) bool {
			return slices.ContainsFunc(moves, func(o shift[int]) bool { return o != m && o.to == m.to })
		})
		for n := -1; n != len(want); {
			n = len(want)
			all := slices.Clone(want)
			want = slices.DeleteFunc(want, func(m shift[int]) bool {
				return kept>>m.to&1 == 1 && !slices.ContainsFunc(all, func(o shift[int]) bool { return o.from == m.to })
			})
		}
		if got, err := allowed(moves, taken); err != nil || !slices.Equal(got, want) {
			t.Fatalf("%v with %07b kept: %v, %v; want %v", moves, kept, got, err, want)
		}
	}
}
