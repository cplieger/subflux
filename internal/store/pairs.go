package store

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
	found := make([]int, len(p.now))
	wanted := make([]int, len(p.old))
	for i := range p.now {
		found[i] = -1
		if p.of[i] >= 0 {
			continue
		}
		for j := range p.old {
			if p.taken[j] || !same(&p.old[j], &p.now[i]) {
				continue
			}
			wanted[j]++
			if found[i] >= 0 {
				found[i] = -2
				break
			}
			found[i] = j
		}
	}
	for i, j := range found {
		if j >= 0 && wanted[j] == 1 {
			p.of[i], p.taken[j] = j, true
		}
	}
}

// move takes what was made for from to to.
type move struct{ from, to place }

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
func allowed(moves []move, taken func(place) (bool, error)) ([]move, error) {
	leaving := make(map[place]bool, len(moves))
	for _, m := range moves {
		leaving[m.from] = true
	}
	occupied := make(map[place]bool, len(moves))
	for _, m := range moves {
		for _, at := range []place{m.from, m.to} {
			if _, known := occupied[at]; known {
				continue
			}
			t, err := taken(at)
			if err != nil {
				return nil, err
			}
			occupied[at] = t
		}
	}
	for {
		kept := slices.DeleteFunc(slices.Clone(moves), func(m move) bool { return occupied[m.to] && !leaving[m.to] })
		if len(kept) == len(moves) {
			return kept, nil
		}
		clear(leaving)
		for _, m := range kept {
			leaving[m.from] = true
		}
		moves = kept
	}
}
