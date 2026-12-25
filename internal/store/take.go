package store

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"

	"github.com/cplieger/bolttable/v2"
)

// ErrEmptied is a source that had titles and now lists none. Nothing was
// changed: ask a person before taking it for true.
var ErrEmptied = errors.New("the source lists no title any more")

// Reading is what one source answered.
type Reading struct {
	Source string
	Titles []Title
	// Whole says that these are all its titles, so what is missing is gone. A
	// source that failed, or answered in part, is never whole.
	Whole bool
	// Emptied confirms a whole reading without a title.
	Emptied bool
	// Mark is how far this reading brings the source, nil to leave it.
	Mark *Source
}

// Taken says what a reading changed.
type Taken struct {
	Written int // titles that are new or changed
	Gone    int
	Moved   int // locks, waits and lines of the history that followed a title or an episode
}

// Take brings the titles of a source to what it answered. What is kept for a
// title or an episode follows it to another number: all changes are judged at
// once, so two that swapped take their own along.
func (s *Store) Take(ctx context.Context, in Reading) (Taken, error) {
	var before world
	if err := s.db.View(ctx, before.read); err != nil {
		return Taken{}, err
	}
	c, err := before.compare(in)
	if err != nil {
		return Taken{}, err
	}
	// What moved and the titles it moved with are one save. The others follow in
	// portions; after a kill between them the next reading writes the rest.
	saves := []func(*bolttable.Tx) error{func(tx *bolttable.Tx) error {
		if err := c.moves.save(tx); err != nil {
			return err
		}
		for _, k := range c.gone {
			if _, err := titles.Delete(tx, k); err != nil {
				return err
			}
		}
		return put(tx, c.now, c.first, before.homes)
	}}
	for part := range slices.Chunk(c.later, 200) {
		saves = append(saves, func(tx *bolttable.Tx) error { return put(tx, c.now, part, before.homes) })
	}
	if in.Mark != nil {
		saves = append(saves, func(tx *bolttable.Tx) error { return sources.Put(tx, in.Source, in.Mark) })
	}
	for _, save := range saves {
		if err := s.db.Update(ctx, save); err != nil {
			return Taken{}, err
		}
	}
	return Taken{Written: len(c.first) + len(c.later), Gone: len(c.gone), Moved: c.moves.count()}, nil
}

// change is what a reading does to the world.
type change struct {
	now          map[string]*Title
	moves        *moves
	first, later []string // titles to write: those something moves with, and the others
	gone         []string
}

// world is everything a move is judged by.
type world struct {
	titles map[string]*Title
	homes  map[string]ID
	locks  map[string]Lock
	waits  map[string]Wait
	events map[uint64]Event
}

func (w *world) compare(in Reading) (*change, error) {
	c := &change{now: map[string]*Title{}}
	for i := range in.Titles {
		t := in.Titles[i]
		t.Source = in.Source
		c.now[t.Key()] = &t
	}
	after, had := maps.Clone(w.titles), false
	for k, t := range w.titles {
		if t.Source != in.Source {
			continue
		}
		had = true
		if in.Whole && c.now[k] == nil {
			c.gone = append(c.gone, k)
			delete(after, k)
		}
	}
	if in.Whole && len(c.now) == 0 && had && !in.Emptied {
		return nil, ErrEmptied
	}
	maps.Copy(after, c.now)
	c.moves = w.follow(after)
	for _, k := range slices.Sorted(maps.Keys(c.now)) {
		switch {
		case w.titles[k] != nil && reflect.DeepEqual(w.titles[k], c.now[k]):
		case c.moves.touched[c.now[k].ID]:
			c.first = append(c.first, k)
		default:
			c.later = append(c.later, k)
		}
	}
	return c, nil
}

func put(tx *bolttable.Tx, now map[string]*Title, keys []string, known map[string]ID) error {
	for _, k := range keys {
		t := now[k]
		if err := titles.Put(tx, k, t); err != nil {
			return err
		}
		h := Home{Source: t.Source, Folder: t.Folder, ID: t.ID}
		if t.ID == "" || t.Folder == "" || known[h.key()] == t.ID {
			continue
		}
		if err := homes.Put(tx, h.key(), &h); err != nil {
			return err
		}
	}
	return nil
}

func (w *world) read(r *bolttable.ReadTx) error {
	w.titles, w.homes = map[string]*Title{}, map[string]ID{}
	w.locks, w.waits, w.events = map[string]Lock{}, map[string]Wait{}, map[uint64]Event{}
	return errors.Join(
		titles.Scan(r, bolttable.Range{}, func(k string, t *Title) (bool, error) {
			own := *t
			w.titles[k] = &own
			return true, nil
		}),
		homes.Scan(r, bolttable.Range{}, func(k string, h *Home) (bool, error) {
			w.homes[k] = h.ID
			return true, nil
		}),
		locks.Scan(r, bolttable.Range{}, func(k []byte, l *Lock) (bool, error) {
			w.locks[string(k)] = *l
			return true, nil
		}),
		waits.Scan(r, bolttable.Range{}, func(k []byte, v *Wait) (bool, error) {
			w.waits[string(k)] = *v
			return true, nil
		}),
		events.Scan(r, bolttable.Range{}, func(k uint64, e *Event) (bool, error) {
			w.events[k] = *e
			return true, nil
		}),
	)
}
