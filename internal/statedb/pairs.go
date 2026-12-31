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

// asleep gives each entry of now without a place the last one it had, under name,
// the title's number of today, so that what was made for it waits there. Where
// another entry stands now it has none, and what is kept there is that one's.
func asleep(old, now []listed, of []int, name string) {
	stands := map[place]bool{}
	for i := range now {
		stands[now[i].at] = now[i].at.name != ""
	}
	for i, j := range of {
		if j < 0 || now[i].at.name != "" || old[j].at.name == "" {
			continue
		}
		if at := (place{name, old[j].at.season, old[j].at.episode}); !stands[at] {
			now[i].at = at
		}
	}
}

// movesOf are the places of now that differ from those of the entries they are,
// less each that two episodes had or claim: nobody knows whose the things there are.
func movesOf(old, now []listed, of []int) []move {
	had, have := claims(old), claims(now)
	var out []move
	for i, j := range of {
		if j < 0 || now[i].at.name == "" || old[j].at.name == "" || now[i].at == old[j].at || had[old[j].at] > 1 || have[now[i].at] > 1 {
			continue
		}
		if m := (move{from: old[j].at, to: now[i].at}); !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out
}

// claims counts the episodes at each place. Two files of one are its copies.
func claims(all []listed) map[place]int {
	type claim struct {
		at     place
		native string
	}
	seen, out := map[claim]bool{}, map[place]int{}
	for i := range all {
		if c := (claim{all[i].at, all[i].native}); !seen[c] {
			seen[c] = true
			out[c.at]++
		}
	}
	return out
}

// allowed are the moves that end alone where nothing is kept, or where another
// allowed one leaves. A move that is not made keeps its own place taken, so it stops the
// one that ends there.
func allowed[P comparable](moves []shift[P], taken func(P) (bool, error)) ([]shift[P], error) {
	ends, occupied := make(map[P]int, len(moves)), make(map[P]bool, len(moves))
	for _, m := range moves {
		ends[m.to]++
	}
	moves = slices.DeleteFunc(slices.Clone(moves), func(m shift[P]) bool { return ends[m.to] > 1 })
	for _, m := range moves {
		t, err := taken(m.to)
		if err != nil {
			return nil, err
		}
		occupied[m.to] = t
	}
	return unblocked(moves, occupied), nil
}

// unblocked leaves out of moves, no two of which end at one place, each that ends at
// an occupied one nobody leaves, and then each that one of those would have made room for.
func unblocked[P comparable](moves []shift[P], occupied map[P]bool) []shift[P] {
	leaving, endsAt := make(map[P]int, len(moves)), make(map[P]int, len(moves)) // how many leave a place, and which move ends there
	for i, m := range moves {
		leaving[m.from]++
		endsAt[m.to] = i
	}
	stopped := map[shift[P]]bool{}
	for _, m := range moves {
		for occupied[m.to] && leaving[m.to] == 0 && !stopped[m] {
			stopped[m] = true
			leaving[m.from]--
			if next, ok := endsAt[m.from]; ok {
				m = moves[next]
			}
		}
	}
	return slices.DeleteFunc(moves, func(m shift[P]) bool { return stopped[m] })
}
