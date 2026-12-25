package store

import (
	"errors"
	"maps"
	"slices"

	"github.com/cplieger/bolttable/v2"
)

// moves is what follows a title or an episode to its new number.
type moves struct {
	titles  map[ID]ID   // of titles whose public number changed
	touched map[ID]bool // titles something moves within or to
	dropped [][]byte    // keys of locks that move
	locks   []Lock
	unwait  [][]byte
	waits   []Wait
	events  map[uint64]Event
	plans   map[string]Plan
}

func (m *moves) count() int { return len(m.locks) + len(m.waits) + len(m.events) }

// follow finds what moves when the titles become after.
func (w *world) follow(after map[string]*Title) *moves {
	m := &moves{titles: w.renumbered(after), touched: map[ID]bool{}, events: map[uint64]Event{}, plans: map[string]Plan{}}
	to := newPlaces(w.titles, after, m.titles)
	for _, id := range m.titles {
		m.touched[id] = true
	}

	goes := func(o Of) (Of, bool) {
		n := to.of(o)
		if n != o {
			m.touched[n.Title] = true
		}
		return n, n.Place != o.Place
	}
	for _, k := range arrivals(w.locks, func(l Lock) (string, bool) {
		var moved bool
		l.Of, moved = goes(l.Of)
		return string(l.key()), moved
	}) {
		l := w.locks[k]
		l.Of = to.of(l.Of)
		m.dropped, m.locks = append(m.dropped, []byte(k)), append(m.locks, l)
	}
	for _, k := range arrivals(w.waits, func(v Wait) (string, bool) {
		var moved bool
		v.Of, moved = goes(v.Of)
		return string(v.key()), moved
	}) {
		v := w.waits[k]
		v.Of = to.of(v.Of)
		m.unwait, m.waits = append(m.unwait, []byte(k)), append(m.waits, v)
	}
	for id, e := range w.events {
		if e.move(goes) {
			m.events[id] = e
		}
	}
	for k, p := range w.plans { // a change that has not ended ends under the new number
		if p.move(goes) {
			m.plans[k] = p
		}
	}
	return m
}

// moveAll brings every place of of to where it stands now, in a copy.
func moveAll(of *[]Of, goes func(Of) (Of, bool)) (moved bool) {
	*of = slices.Clone(*of)
	for i, o := range *of {
		n, one := goes(o)
		(*of)[i], moved = n, moved || one
	}
	return moved
}

func (e *Event) move(goes func(Of) (Of, bool)) bool { return moveAll(&e.Of, goes) }

func (p *Plan) move(goes func(Of) (Of, bool)) bool {
	moved := moveAll(&p.For, goes)
	for _, lines := range []*[]Event{&p.Tell, &p.Failed} {
		*lines = slices.Clone(*lines)
		for i := range *lines {
			moved = (*lines)[i].move(goes) || moved
		}
	}
	return moved
}

// renumbered finds the titles whose public number changed: the folder and a file
// in it are the same, nobody who had the old number before still has it, and
// the new one has nothing of its own.
func (w *world) renumbered(after map[string]*Title) map[ID]ID {
	stays := map[ID]bool{}
	for _, t := range after {
		if h := w.home(t.Source, t.Folder); t.ID != "" && h != nil && h.ID == t.ID {
			stays[t.ID] = true
		}
	}
	out := map[ID]ID{}
	for _, t := range after {
		old := w.last(t)
		if t.ID == "" || old == "" || old == t.ID || stays[old] {
			continue
		}
		if other, twice := out[old]; twice && other != t.ID {
			stays[old] = true // two went different ways: not guessed
			delete(out, old)
			continue
		}
		out[old] = t.ID
	}
	w.unblocked(out, stays)
	return out
}

// unblocked leaves only the changes to a number that is free: nobody stays
// there, and what is kept for it leaves too.
func (w *world) unblocked(moves map[ID]ID, stays map[ID]bool) {
	own := w.owners()
	for n := -1; n != len(moves); {
		n = len(moves)
		maps.DeleteFunc(moves, func(_, to ID) bool {
			_, leaves := moves[to]
			return stays[to] || own[to] && !leaves
		})
	}
}

// owners are the titles something is kept for.
func (w *world) owners() map[ID]bool {
	out := map[ID]bool{}
	for _, l := range w.locks {
		out[l.Title] = true
	}
	for _, v := range w.waits {
		out[v.Title] = true
	}
	for _, e := range w.events {
		for _, o := range e.Of {
			out[o.Title] = true
		}
	}
	return out
}

// arrivals are the keys of the records that move, by the key each would get.
// One whose new place is held by a record that stays there stays too, and so
// does whoever counted on its place.
func arrivals[V any](records map[string]V, goes func(V) (key string, moved bool)) []string {
	to := map[string]string{}
	for k, v := range records {
		if n, moved := goes(v); moved && n != k {
			to[k] = n
		}
	}
	for {
		back := blocked(records, to)
		if len(back) == 0 {
			return slices.Sorted(maps.Keys(to))
		}
		for _, k := range back {
			delete(to, k)
		}
	}
}

// blocked are the records whose new place is held by one that stays, or that
// another one gets.
func blocked[V any](records map[string]V, to map[string]string) (back []string) {
	given := map[string]bool{}
	for _, k := range slices.Sorted(maps.Keys(to)) {
		_, taken := records[to[k]]
		_, leaves := to[to[k]]
		if taken && !leaves || given[to[k]] {
			back = append(back, k)
			continue
		}
		given[to[k]] = true
	}
	return back
}

// places tells where an episode stands now.
type places struct {
	titles map[ID]ID
	before map[Place]uint64            // the own number of what stood where, 0 if two sources did not agree
	files  map[Place][]string          // and the paths of its files
	now    map[ID]map[uint64][]Episode // by the episode's own number
	held   map[ID]map[string][]Episode // by the path of the file
}

func newPlaces(before, after map[string]*Title, renumbered map[ID]ID) *places {
	p := &places{titles: renumbered, before: map[Place]uint64{}, files: map[Place][]string{}, now: map[ID]map[uint64][]Episode{}, held: map[ID]map[string][]Episode{}}
	for _, t := range before {
		for _, e := range t.Episodes {
			at := Place{Title: t.ID, Episode: e.Episode}
			if own, known := p.before[at]; known && own != e.TVDB {
				p.before[at] = 0
			} else {
				p.before[at] = e.TVDB
			}
			if path := t.Files[e.File].Path; path != "" {
				p.files[at] = append(p.files[at], path)
			}
		}
	}
	for _, t := range after {
		if t.ID != "" {
			p.list(t)
		}
	}
	return p
}

func (p *places) list(t *Title) {
	if p.now[t.ID] == nil {
		p.now[t.ID], p.held[t.ID] = map[uint64][]Episode{}, map[string][]Episode{}
	}
	for _, e := range t.Episodes {
		if e.TVDB != 0 {
			p.now[t.ID][e.TVDB] = add(p.now[t.ID][e.TVDB], e.Episode)
		}
		if path := t.Files[e.File].Path; path != "" {
			p.held[t.ID][path] = add(p.held[t.ID][path], e.Episode)
		}
	}
}

// add is list with e once: two sources that agree say one thing.
func add(list []Episode, e Episode) []Episode {
	if slices.Contains(list, e) {
		return list
	}
	return append(list, e)
}

// of is where o stands now, o itself where nothing says that it moved.
func (p *places) of(o Of) Of {
	n := o
	if id := p.titles[o.Title]; id != "" {
		n.Title = id
	}
	own := o.TVDB
	if own == 0 {
		own = p.before[o.Place]
	}
	at := p.now[n.Title][own]
	if own == 0 {
		at = nil
		for _, path := range p.files[o.Place] {
			for _, e := range p.held[n.Title][path] {
				at = add(at, e)
			}
		}
	}
	if len(at) == 1 { // more is a file or a clash that does not say which
		n.Episode, n.TVDB = at[0], own
	}
	return n
}

// save writes the moves: first everything that leaves, then what arrives.
func (m *moves) save(tx *bolttable.Tx) error {
	for _, k := range m.dropped {
		if _, err := locks.Delete(tx, k); err != nil {
			return err
		}
	}
	for _, k := range m.unwait {
		if _, err := waits.Delete(tx, k); err != nil {
			return err
		}
	}
	return errors.Join(
		putAll(tx, locks, m.locks, (*Lock).key),
		putAll(tx, waits, m.waits, (*Wait).key),
		putMap(tx, events, m.events),
		putMap(tx, plans, m.plans),
	)
}

func putAll[K, V any](tx *bolttable.Tx, t *bolttable.Table[K, V], list []V, key func(*V) K) error {
	for i := range list {
		if err := t.Put(tx, key(&list[i]), &list[i]); err != nil {
			return err
		}
	}
	return nil
}

func putMap[K comparable, V any](tx *bolttable.Tx, t *bolttable.Table[K, V], list map[K]V) error {
	for k, v := range list {
		if err := t.Put(tx, k, &v); err != nil {
			return err
		}
	}
	return nil
}
