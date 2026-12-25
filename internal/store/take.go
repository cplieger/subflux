package store

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"path"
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
	// Folders are those with the videos of titles that are new, changed or gone,
	// the ones that no title of the reading has any more first: what was moved
	// is missed there before it is found.
	Folders []string
	// Videos are the files that no title had before, or not like this.
	Videos  []string
	Written int // titles that are new or changed
	Gone    int
	Moved   int // locks, waits and lines of the history that followed a title or an episode
}

// Take brings the titles of a source to what it answered. What is kept for a
// title or an episode follows it to another number: all changes are judged at
// once, so two that swapped take their own along.
func (s *Store) Take(ctx context.Context, in Reading) (Taken, error) {
	// What moved and the titles it moved with are one save, which also reads what
	// it judges by: a lock somebody sets meanwhile waits for it. The other titles
	// follow in portions; after a kill between them the next reading writes the
	// rest.
	var before world
	var c *change
	err := s.db.Update(ctx, func(tx *bolttable.Tx) (err error) {
		c, err = before.begin(tx, in)
		return err
	})
	if err != nil {
		return Taken{}, err
	}
	var saves []func(*bolttable.Tx) error
	for part := range slices.Chunk(c.later, 200) {
		saves = append(saves, func(tx *bolttable.Tx) error { return before.put(tx, c.now, part) })
	}
	if in.Mark != nil {
		saves = append(saves, func(tx *bolttable.Tx) error { return sources.Put(tx, in.Source, in.Mark) })
	}
	for _, save := range saves {
		if err := s.db.Update(ctx, save); err != nil {
			return Taken{}, err
		}
	}
	return Taken{Folders: before.folders(c), Videos: before.videos(c), Written: len(c.first) + len(c.later), Gone: len(c.gone), Moved: c.moves.count()}, nil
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
	homes  map[string]Home
	locks  map[string]Lock
	waits  map[string]Wait
	events map[uint64]Event
	plans  map[string]Plan
}

// folders lists where something may have changed on the disk.
func (w *world) folders(c *change) []string {
	was, is := map[string]bool{}, map[string]bool{}
	note := func(to map[string]bool, t *Title) {
		if t == nil {
			return
		}
		for _, f := range t.Files {
			to[path.Dir(f.Path)] = true
		}
	}
	for _, k := range c.gone {
		note(was, w.titles[k])
	}
	for _, k := range slices.Concat(c.first, c.later) {
		note(was, w.titles[k])
		note(is, c.now[k])
	}
	maps.DeleteFunc(was, func(f string, _ bool) bool { return is[f] })
	return append(slices.Sorted(maps.Keys(was)), slices.Sorted(maps.Keys(is))...)
}

// videos lists the files that are new in c.
func (w *world) videos(c *change) []string {
	out := map[string]bool{}
	for _, k := range slices.Concat(c.first, c.later) {
		had := map[string]int64{}
		if old := w.titles[k]; old != nil {
			for _, f := range old.Files {
				had[f.Path] = f.Size
			}
		}
		for _, f := range c.now[k].Files {
			if size, known := had[f.Path]; !known || size != f.Size {
				out[f.Path] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(out))
}

func (w *world) home(source, folder string) *Home {
	if h, ok := w.homes[Home{Source: source, Folder: folder}.key()]; ok {
		return &h
	}
	return nil
}

// last is the last number t had, "" if it is new. In the folder it lives in now
// the source's own number or one of the files proves that it is the same title.
// In the folder it lived in before, that number proves it only while t has no
// public one: a newly installed source gives its numbers to other titles.
func (w *world) last(t *Title) ID {
	if h := w.home(t.Source, t.Folder); h != nil && (h.Inner == t.Inner || h.shares(t)) {
		return h.ID
	}
	if old := w.titles[t.Key()]; old != nil {
		if h := w.home(t.Source, old.Folder); h != nil && (t.ID == "" || h.shares(t)) {
			return h.ID
		}
	}
	return ""
}

// begin reads the world, compares it with in and saves what moves.
func (w *world) begin(tx *bolttable.Tx, in Reading) (*change, error) {
	if err := w.read(tx.Read()); err != nil {
		return nil, err
	}
	c, err := w.compare(in)
	if err != nil {
		return nil, err
	}
	if err := c.moves.save(tx); err != nil {
		return nil, err
	}
	for _, k := range c.gone {
		if _, err := titles.Delete(tx, k); err != nil {
			return nil, err
		}
	}
	return c, w.put(tx, c.now, c.first)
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

// put writes titles and where they live. One that has no number now, or that
// moved to another folder, keeps the last number it had.
func (w *world) put(tx *bolttable.Tx, now map[string]*Title, keys []string) error {
	for _, k := range keys {
		t := now[k]
		if err := titles.Put(tx, k, t); err != nil {
			return err
		}
		h := Home{Source: t.Source, Folder: t.Folder, Inner: t.Inner, ID: cmp.Or(t.ID, w.last(t)), Files: t.prints()}
		if h.ID == "" || h.Folder == "" || reflect.DeepEqual(w.homes[h.key()], h) {
			continue
		}
		if err := homes.Put(tx, h.key(), &h); err != nil {
			return err
		}
	}
	return nil
}

func (w *world) read(r *bolttable.ReadTx) error {
	w.titles, w.homes, w.plans = map[string]*Title{}, map[string]Home{}, map[string]Plan{}
	w.locks, w.waits, w.events = map[string]Lock{}, map[string]Wait{}, map[uint64]Event{}
	return errors.Join(
		titles.Scan(r, bolttable.Range{}, func(k string, t *Title) (bool, error) {
			own := *t
			w.titles[k] = &own
			return true, nil
		}),
		homes.Scan(r, bolttable.Range{}, func(k string, h *Home) (bool, error) {
			w.homes[k] = *h
			return true, nil
		}),
		plans.Scan(r, bolttable.Range{}, func(k string, p *Plan) (bool, error) {
			w.plans[k] = *p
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
