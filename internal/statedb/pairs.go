package statedb

import "slices"

// place is where what people made for an entry is kept: a title's public name,
// a season and an episode, noPlace for both of a film's.
type place struct {
	name            string
	season, episode int
}

const noPlace = -1

// listed is one entry of a title as a report or the store has it. Its place has
// no name while the title has none and never had one.
type listed struct {
	native, file string
	path         string
	ownID        uint64
	at           place
}

// paired answers, for each entry of now, the index of the entry of old it is,
// -1 for none. What makes an entry the same is its file, which a source's own
// number tells only while the title kept its public name, since the numbers of
// another install stand for other files; then, in a file of several episodes
// and with no file, the entry's own ids.
func paired(old, now []listed, sameName bool) []int {
	p := pairing{old: old, now: now, of: make([]int, len(now)), taken: make([]bool, len(old))}
	for i := range p.of {
		p.of[i] = -1
	}
	sameFile := func(o, n *listed) bool {
		return n.path != "" && (o.path == n.path || sameName && o.path != "" && o.file != "" && o.file == n.file)
	}
	both := func(more func(o, n *listed) bool) func(o, n *listed) bool {
		return func(o, n *listed) bool { return sameFile(o, n) && more(o, n) }
	}
	sameNative := func(o, n *listed) bool { return o.native == n.native }
	sameOwnID := func(o, n *listed) bool { return o.ownID != 0 && o.ownID == n.ownID }
	p.take(both(sameNative))
	p.take(both(sameOwnID))
	p.take(sameFile)
	p.take(func(o, n *listed) bool { return (o.path == "" || n.path == "") && sameOwnID(o, n) })
	return p.of
}

type pairing struct {
	old, now []listed
	of       []int
	taken    []bool
}

// take pairs each entry of now with the one free entry of old that is the same
// by same, and none where two could be it.
func (p *pairing) take(same func(o, n *listed) bool) {
	found := make([][]int, len(p.now))
	wanted := make([]int, len(p.old))
	for i := range p.now {
		if p.of[i] < 0 {
			found[i] = p.free(&p.now[i], same)
		}
		for _, j := range found[i] {
			wanted[j]++
		}
	}
	for i, js := range found {
		if len(js) == 1 && wanted[js[0]] == 1 {
			p.of[i], p.taken[js[0]] = js[0], true
		}
	}
}

// free are the entries of old nobody has yet that n may be.
func (p *pairing) free(n *listed, same func(o, n *listed) bool) []int {
	var out []int
	for j := range p.old {
		if !p.taken[j] && same(&p.old[j], n) {
			out = append(out, j)
		}
	}
	return out
}

// shift is a step from one place to another.
type shift[P comparable] struct{ from, to P }

type (
	move   = shift[place]  // of what was made for an episode
	rename = shift[string] // of a file, by its path
)

// movesOf are the places of now that differ from those of the entries they are,
// less each two entries of now claim.
func movesOf(old, now []listed, of []int) []move {
	claimed := map[place]int{}
	for i := range now {
		if now[i].at.name != "" {
			claimed[now[i].at]++
		}
	}
	var out []move
	for i, j := range of {
		if j < 0 || now[i].at.name == "" || old[j].at.name == "" || now[i].at == old[j].at || claimed[now[i].at] > 1 {
			continue
		}
		out = append(out, move{from: old[j].at, to: now[i].at})
	}
	return out
}

// allowed are the moves that end where nothing is kept, or where another allowed
// one leaves. A move that is not made keeps its own place taken, so it stops the
// one that ends there.
func allowed[P comparable](moves []shift[P], taken func(P) (bool, error)) ([]shift[P], error) {
	occupied := make(map[P]bool, len(moves))
	for _, m := range moves {
		t, err := taken(m.to)
		if err != nil {
			return nil, err
		}
		occupied[m.to] = t
	}
	for {
		leaving := make(map[P]bool, len(moves))
		for _, m := range moves {
			leaving[m.from] = true
		}
		kept := slices.DeleteFunc(slices.Clone(moves), func(m shift[P]) bool { return occupied[m.to] && !leaving[m.to] })
		if len(kept) == len(moves) {
			return kept, nil
		}
		moves = kept
	}
}
