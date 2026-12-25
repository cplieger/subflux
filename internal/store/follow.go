package store

import (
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
}

func (m *moves) count() int { return len(m.locks) + len(m.waits) + len(m.events) }

// follow finds what moves when the titles become after.
func (w *world) follow(after map[string]*Title) *moves {
	m := &moves{titles: w.renumbered(after), touched: map[ID]bool{}, events: map[uint64]Event{}}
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
		of, moved := slices.Clone(e.Of), false
		for i := range of {
			var one bool
			of[i], one = goes(of[i])
			moved = moved || one
		}
		if moved {
			e.Of = of
			m.events[id] = e
		}
	}
	return m
}

// renumbered finds the titles whose public number changed: the folder is the
// same, and nobody who had the old number before still has it.
func (w *world) renumbered(after map[string]*Title) map[ID]ID {
	was := func(t *Title) ID { return w.homes[Home{Source: t.Source, Folder: t.Folder}.key()] }
	out, stays := map[ID]ID{}, map[ID]bool{}
	for _, t := range after {
		if t.ID != "" && was(t) == t.ID {
			stays[t.ID] = true
		}
	}
	for _, t := range after {
		old := was(t)
		if t.ID == "" || t.Folder == "" || old == "" || old == t.ID || stays[old] {
			continue
		}
		if other, twice := out[old]; twice && other != t.ID {
			stays[old] = true // two went different ways: not guessed
			delete(out, old)
			continue
		}
		out[old] = t.ID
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
	before map[Place]Listed            // what stood where
	files  map[Place]string            // and the path of its file
	now    map[ID]map[uint64][]Episode // by the episode's own number
	held   map[ID]map[string][]Episode // by the path of the file
}

func newPlaces(before, after map[string]*Title, renumbered map[ID]ID) *places {
	p := &places{titles: renumbered, before: map[Place]Listed{}, files: map[Place]string{}, now: map[ID]map[uint64][]Episode{}, held: map[ID]map[string][]Episode{}}
	for _, t := range before {
		for _, e := range t.Episodes {
			at := Place{Title: t.ID, Episode: e.Episode}
			p.before[at], p.files[at] = e, t.Files[e.File].Path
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
		own = p.before[o.Place].TVDB
	}
	at := p.now[n.Title][own]
	if own == 0 {
		at = nil
		if path := p.files[o.Place]; path != "" {
			at = p.held[n.Title][path]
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
	for i := range m.locks {
		if err := locks.Put(tx, m.locks[i].key(), &m.locks[i]); err != nil {
			return err
		}
	}
	for i := range m.waits {
		if err := waits.Put(tx, m.waits[i].key(), &m.waits[i]); err != nil {
			return err
		}
	}
	for id, e := range m.events {
		if err := events.Put(tx, id, &e); err != nil {
			return err
		}
	}
	return nil
}
