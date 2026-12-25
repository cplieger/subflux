// Package store is what subflux remembers.
//
// One part can be read again and may be emptied by an update: the titles as
// their sources report them. The other is kept in every update and copy: the
// subtitles subflux wrote, by their path, and what belongs to a title or an
// episode, by its public number.
package store

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cplieger/bolttable/v2"
	"github.com/cplieger/bolttable/v2/ordkey"
	"github.com/cplieger/bolttable/v2/settings"
	"github.com/cplieger/go/parts/jobtable"
)

// ID names a title in the calls and in what is kept: its kind and its public
// number, such as "movie-tmdb-603" and "series-tvdb-81189". It is empty while
// the source gives no number.
type ID string

// MovieID names a film by its number at TMDB; 0 is none.
func MovieID(tmdb uint64) ID { return numbered("movie-tmdb-", tmdb) }

// SeriesID names a series by its number at TVDB; 0 is none.
func SeriesID(tvdb uint64) ID { return numbered("series-tvdb-", tvdb) }

func numbered(kind string, n uint64) ID {
	if n == 0 {
		return ""
	}
	return ID(kind + strconv.FormatUint(n, 10))
}

// Episode is a place in a title: a season and a number in the order of the
// public list. A film has the one place 0, 0.
type Episode struct {
	Season int `json:"season,omitempty"`
	Number int `json:"number,omitempty"`
}

// Title is one film or series as one source reported it.
type Title struct {
	Files    map[string]File `json:"files,omitempty"`  // by the source's own number of the file
	Source   string          `json:"source"`           // the source's name in the settings
	Inner    string          `json:"inner"`            // the source's own number of the title
	ID       ID              `json:"id,omitempty"`     // empty: the title rests
	Folder   string          `json:"folder,omitempty"` // as subflux sees it
	Name     string          `json:"name"`
	Original string          `json:"original,omitempty"` // the language it was made in, a tag
	IMDb     string          `json:"imdb,omitempty"`     // "tt" and digits; some sites search by it
	TMDB     uint64          `json:"tmdb,omitempty"`     // of a series, for the same reason; a film has it in its ID
	Names    []string        `json:"names,omitempty"`    // other names to search by
	Episodes []Listed        `json:"episodes,omitempty"`
	Year     int             `json:"year,omitempty"`
	LeftOut  bool            `json:"left_out,omitempty"` // by a tag: not searched and not counted
}

// IsSeries reports whether t is a series: a film has the one place 0, 0.
func (t *Title) IsSeries() bool {
	return len(t.Episodes) != 1 || t.Episodes[0].Episode != (Episode{})
}

// Listed is an episode of a title as the source reported it.
type Listed struct {
	Episode
	Name     string `json:"name,omitempty"`
	Aired    string `json:"aired,omitempty"`
	File     string `json:"file,omitempty"` // a key of Title.Files, empty for none
	Absolute int    `json:"absolute,omitempty"`
	TVDB     uint64 `json:"tvdb,omitempty"` // the episode's own number, which stays when its place changes
}

// File is one video. It can hold several episodes.
type File struct {
	Path     string    `json:"path"` // as subflux sees it
	Release  string    `json:"release,omitempty"`
	Modified time.Time `json:"modified,omitzero"`
	Size     int64     `json:"size,omitempty"`
}

// Key is the title's key: its source and the source's own number.
func (t *Title) Key() string { return t.Source + "/" + t.Inner }

// Place is an episode of a title, which locks, waits and history belong to.
type Place struct {
	Title ID `json:"title"`
	Episode
}

// Of is a place and the episode's own number, 0 where there is none, by which
// what belongs to the episode follows it to another place.
type Of struct {
	Place
	TVDB uint64 `json:"tvdb,omitempty"`
}

func (p Place) key() []byte {
	b := ordkey.AppendString(nil, string(p.Title))
	b = ordkey.AppendInt64(b, int64(p.Season))
	return ordkey.AppendInt64(b, int64(p.Number))
}

func (p Place) String() string {
	return fmt.Sprintf("%s %dx%02d", p.Title, p.Season, p.Number)
}

// Speech is a language and what a subtitle in it is for: "" the dialogue, or
// "forced" or "sdh".
type Speech struct {
	Lang string `json:"lang"`
	Kind string `json:"kind,omitempty"`
}

// Lock keeps what is there in one language: nothing is searched, replaced or
// timed by itself.
type Lock struct {
	At time.Time `json:"at"`
	Of
	Speech
	By string `json:"by,omitempty"` // who set it
}

// Wait is how a site last answered for one episode and language.
type Wait struct {
	Asked time.Time `json:"asked"`
	Of
	Speech
	Site  string `json:"site"`
	Empty int    `json:"empty,omitempty"` // how often in a row it had nothing
}

// Event is one line of the history. A file with several episodes names them all.
type Event struct {
	At time.Time `json:"at"`
	Speech
	What    string `json:"what"` // a word of a fixed list, such as "saved"
	Path    string `json:"path,omitempty"`
	Site    string `json:"site,omitempty"`
	Release string `json:"release,omitempty"`
	Of      []Of   `json:"of"`
	ByHand  bool   `json:"by_hand,omitempty"` // stays; the others end after a year
}

// Source is how far a source was read.
type Source struct {
	Whole time.Time `json:"whole"`           // when its whole list was last taken
	UpTo  time.Time `json:"up_to,omitzero"`  // every change before this moment was taken; zero asks for a whole read
	Print string    `json:"print,omitempty"` // of the settings it was read with; others ask for a whole read
}

// Home is the last public number of the title in one folder of a source, and
// what lay there. It tells a corrected number from another title that took the
// folder, also after an update emptied the titles or while the source gives no
// number.
type Home struct {
	Source string   `json:"source"`
	Folder string   `json:"folder"`
	Inner  string   `json:"inner"`
	ID     ID       `json:"id"`
	Files  []string `json:"files,omitempty"` // some of its files, by name and size
}

// homeFiles is how many files of a title a Home remembers.
const homeFiles = 20

// prints are the names and sizes of some files of t. The folder is left out,
// since it can be renamed with the title.
func (t *Title) prints() []string {
	out := make([]string, 0, len(t.Files))
	for _, f := range t.Files {
		out = append(out, fmt.Sprintf("%s %d", path.Base(f.Path), f.Size))
	}
	slices.Sort(out)
	return out[:min(len(out), homeFiles)]
}

// shares reports whether one of the files that lay in h is a file of t.
func (h *Home) shares(t *Title) bool {
	all := map[string]bool{}
	for _, f := range t.Files {
		all[fmt.Sprintf("%s %d", path.Base(f.Path), f.Size)] = true
	}
	return slices.ContainsFunc(h.Files, func(p string) bool { return all[p] })
}

func (h Home) key() string { return h.Source + "\x00" + h.Folder }

var (
	schema = bolttable.Must(bolttable.NewSchema("subflux"))
	seen   = bolttable.Must(schema.Namespace("seen", bolttable.NamespaceOptions{ID: "subflux.seen", Clearable: true}))
	kept   = bolttable.Must(schema.Namespace("kept", bolttable.NamespaceOptions{ID: "subflux.kept"}))

	// Settings are the app's settings, which their part of the library keeps.
	Settings = bolttable.Must(settings.New(kept, "subflux.settings"))
	// Jobs are the background jobs, which theirs keeps.
	Jobs = bolttable.Must(jobtable.Define(kept, "subflux.jobs"))

	titles = bolttable.Must(bolttable.DefineTable(seen, "titles", bolttable.StringKey{}, bolttable.JSON[Title](),
		bolttable.TableOptions{ID: "subflux.titles"}))
	titlesByID = bolttable.Must(bolttable.DefineIndex(titles, "id", bolttable.IndexOptions{},
		func(_ string, t *Title) ([]bolttable.Entry, error) {
			if t.ID == "" {
				return nil, nil
			}
			return []bolttable.Entry{{Key: []byte(t.ID)}}, nil
		}))
	titlesByPath = bolttable.Must(bolttable.DefineIndex(titles, "path", bolttable.IndexOptions{},
		func(_ string, t *Title) ([]bolttable.Entry, error) {
			out := make([]bolttable.Entry, 0, len(t.Files))
			for _, f := range t.Files {
				out = append(out, bolttable.Entry{Key: []byte(f.Path)})
			}
			return out, nil
		}))

	sources = bolttable.Must(bolttable.DefineTable(seen, "sources", bolttable.StringKey{}, bolttable.JSON[Source](),
		bolttable.TableOptions{ID: "subflux.sources"}))

	homes = bolttable.Must(bolttable.DefineTable(kept, "homes", bolttable.StringKey{}, bolttable.JSON[Home](),
		bolttable.TableOptions{ID: "subflux.homes"}))
	locks = bolttable.Must(bolttable.DefineTable(kept, "locks", bolttable.BytesKey{}, bolttable.JSON[Lock](),
		bolttable.TableOptions{ID: "subflux.locks"}))
	waits = bolttable.Must(bolttable.DefineTable(kept, "waits", bolttable.BytesKey{}, bolttable.JSON[Wait](),
		bolttable.TableOptions{ID: "subflux.waits"}))
	_ = bolttable.Must(0, bolttable.DefineEnd(waits, bolttable.EndOptions[[]byte, Wait]{
		At: func(_ []byte, w *Wait) time.Time { return w.Asked.AddDate(1, 0, 0) }, // far longer than any site is left alone
	}))
	events = bolttable.Must(bolttable.DefineTable(kept, "events", bolttable.Uint64Key{}, bolttable.JSON[Event](),
		bolttable.TableOptions{ID: "subflux.events"}))
	eventsByTitle = bolttable.Must(bolttable.DefineIndex(events, "title", bolttable.IndexOptions{},
		func(id uint64, e *Event) ([]bolttable.Entry, error) {
			var out []bolttable.Entry
			for i, o := range e.Of {
				if !slices.ContainsFunc(e.Of[:i], func(p Of) bool { return p.Title == o.Title }) {
					out = append(out, bolttable.Entry{Key: ordkey.AppendUint64(ordkey.AppendString(nil, string(o.Title)), id)})
				}
			}
			return out, nil
		}))
	_ = bolttable.Must(0, bolttable.DefineEnd(events, bolttable.EndOptions[uint64, Event]{
		At: func(_ uint64, e *Event) time.Time {
			if e.ByHand {
				return time.Time{}
			}
			return e.At.AddDate(1, 0, 0)
		},
	}))
)

func (l *Lock) key() []byte { return speechKey(l.Place, l.Speech) }

func (w *Wait) key() []byte { return ordkey.AppendString(speechKey(w.Place, w.Speech), w.Site) }

func speechKey(p Place, s Speech) []byte {
	return ordkey.AppendString(ordkey.AppendString(p.key(), s.Lang), s.Kind)
}

// Store is the open memory.
type Store struct{ db *bolttable.DB }

// Open opens the memory in file and makes it when it is missing.
func Open(ctx context.Context, file string, opts bolttable.Options) (*Store, error) {
	opts.Name = "subflux"
	db, err := bolttable.Open(ctx, file, schema, opts)
	if err != nil {
		return nil, err
	}
	return &Store{db: db}, nil
}

// Restore replaces the memory in file by the copy from, while nobody has it open.
// Changes that had not ended are dropped: what they were for may be there already,
// or is asked for again.
func Restore(ctx context.Context, file, from string) error {
	if _, err := bolttable.Restore(ctx, file, from, schema, bolttable.Options{Name: "subflux"}); err != nil {
		return err
	}
	s, err := Open(ctx, file, bolttable.Options{})
	if err != nil {
		return err
	}
	return errors.Join(s.db.Update(ctx, dropPlans), s.Close(ctx))
}

// KeepSources drops the titles of every source but those of names. What is kept
// for a title stays, for the day another source has it.
func (s *Store) KeepSources(ctx context.Context, names ...string) error {
	return s.db.Update(ctx, func(tx *bolttable.Tx) error {
		var gone, left []string
		err := errors.Join(
			titles.Scan(tx.Read(), bolttable.Range{}, func(k string, t *Title) (bool, error) {
				if !slices.Contains(names, t.Source) {
					gone = append(gone, k)
				}
				return true, nil
			}),
			sources.Scan(tx.Read(), bolttable.Range{}, func(k string, _ *Source) (bool, error) {
				if !slices.Contains(names, k) {
					left = append(left, k)
				}
				return true, nil
			}),
		)
		for _, k := range gone {
			_, derr := titles.Delete(tx, k)
			err = errors.Join(err, derr)
		}
		for _, k := range left {
			_, derr := sources.Delete(tx, k)
			err = errors.Join(err, derr)
		}
		return err
	})
}

func dropPlans(tx *bolttable.Tx) error {
	var open []string
	err := plans.Scan(tx.Read(), bolttable.Range{}, func(k string, _ *Plan) (bool, error) {
		open = append(open, k)
		return true, nil
	})
	for _, k := range open {
		_, gone := plans.Delete(tx, k)
		err = errors.Join(err, gone)
	}
	return err
}

// DB is for the parts of the libraries that stand in the same file.
func (s *Store) DB() *bolttable.DB { return s.db }

// Close ends the store.
func (s *Store) Close(ctx context.Context) error { return s.db.Close(ctx) }

// Titles reads every title, or those of one source.
func (s *Store) Titles(ctx context.Context, source string) ([]Title, error) {
	var out []Title
	err := s.db.View(ctx, func(r *bolttable.ReadTx) error {
		var err error
		out, err = titlesOf(r, source)
		return err
	})
	return out, err
}

// TitlesByID reads the titles with a public number, one from each source that
// has it.
func (s *Store) TitlesByID(ctx context.Context, id ID) ([]Title, error) {
	var out []Title
	err := s.db.View(ctx, func(r *bolttable.ReadTx) error {
		return titlesByID.Scan(r, bolttable.Exact([]byte(id)), func(h bolttable.IndexHit[string]) (bool, error) {
			t, found, err := titlesByID.Row(r, h)
			if err == nil && found {
				out = append(out, t)
			}
			return err == nil, err
		})
	})
	return out, err
}

func titlesOf(r *bolttable.ReadTx, source string) ([]Title, error) {
	var out []Title
	err := titles.Scan(r, bolttable.Range{}, func(k string, t *Title) (bool, error) {
		if source == "" || strings.HasPrefix(k, source+"/") {
			out = append(out, *t)
		}
		return true, nil
	})
	return out, err
}

// SetLocks stores list, all or none: a video with two episodes is locked for
// both. An older lock of the same place and language goes.
func (s *Store) SetLocks(ctx context.Context, list ...Lock) error {
	return s.db.Update(ctx, func(tx *bolttable.Tx) error {
		for i := range list {
			if err := locks.Put(tx, list[i].key(), &list[i]); err != nil {
				return err
			}
		}
		return nil
	})
}

// EndLocks removes list, all or none. One that is not there is no error.
func (s *Store) EndLocks(ctx context.Context, list ...Lock) error {
	return s.db.Update(ctx, func(tx *bolttable.Tx) error {
		for i := range list {
			if _, err := locks.Delete(tx, list[i].key()); err != nil {
				return err
			}
		}
		return nil
	})
}

// Locks reads every lock.
func (s *Store) Locks(ctx context.Context) ([]Lock, error) { return all(ctx, s.db, locks) }

// SetWaits stores how sites answered.
func (s *Store) SetWaits(ctx context.Context, list ...Wait) error {
	return s.db.Update(ctx, func(tx *bolttable.Tx) error { return putAll(tx, waits, list, (*Wait).key) })
}

// WaitsOf reads how the sites last answered for one place.
func (s *Store) WaitsOf(ctx context.Context, p Place) ([]Wait, error) {
	var out []Wait
	err := s.db.View(ctx, func(r *bolttable.ReadTx) error {
		return waits.Scan(r, bolttable.Range{Prefix: p.key()}, func(_ []byte, w *Wait) (bool, error) {
			out = append(out, *w)
			return true, nil
		})
	})
	return out, err
}

// Waits reads every wait.
func (s *Store) Waits(ctx context.Context) ([]Wait, error) { return all(ctx, s.db, waits) }

func all[K, V any](ctx context.Context, db *bolttable.DB, t *bolttable.Table[K, V]) ([]V, error) {
	var out []V
	err := db.View(ctx, func(r *bolttable.ReadTx) error {
		return t.Scan(r, bolttable.Range{}, func(_ K, v *V) (bool, error) {
			out = append(out, *v)
			return true, nil
		})
	})
	return out, err
}

// Tell adds a line to the history.
func (s *Store) Tell(ctx context.Context, e *Event) error {
	return s.db.Update(ctx, func(tx *bolttable.Tx) error { return tell(tx, e) })
}

func tell(tx *bolttable.Tx, e *Event) error {
	id, err := events.NextID(tx)
	if err != nil {
		return err
	}
	return events.Put(tx, id, e)
}

// Line is a line of the whole history. A later one has a higher number.
type Line struct {
	Event
	ID uint64
}

// Lines reads up to n lines of the whole history, the newest first: those of one
// kind, or of every kind if what is empty, and only those before a number that is
// not 0.
func (s *Store) Lines(ctx context.Context, what string, before uint64, n int) ([]Line, error) {
	var out []Line
	err := s.db.View(ctx, func(r *bolttable.ReadTx) error {
		rg := bolttable.Range{Reverse: true}
		if before > 0 {
			rg.To = bolttable.Uint64Key{}.AppendKey(nil, before)
		}
		return events.Scan(r, rg, func(id uint64, e *Event) (bool, error) {
			if what == "" || e.What == what {
				out = append(out, Line{*e, id})
			}
			return len(out) < n, nil
		})
	})
	return out, err
}

// History reads up to n lines of a title, the newest first.
func (s *Store) History(ctx context.Context, title ID, n int) ([]Event, error) {
	var out []Event
	err := s.db.View(ctx, func(r *bolttable.ReadTx) error {
		rg := bolttable.Range{Prefix: ordkey.AppendString(nil, string(title)), Reverse: true}
		return eventsByTitle.Scan(r, rg, func(h bolttable.IndexHit[uint64]) (bool, error) {
			e, found, err := eventsByTitle.Row(r, h)
			if err != nil || !found {
				return err == nil, err
			}
			out = append(out, e)
			return len(out) < n, nil
		})
	})
	return out, err
}

// SourceOf reads how far a source was read, zero if never.
func (s *Store) SourceOf(ctx context.Context, name string) (Source, error) {
	out, _, err := one(ctx, s.db, sources, name)
	return out, err
}
