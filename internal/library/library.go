// Package library knows every title of the sources, what lies beside and inside
// its videos, and which subtitles are missing.
//
// The titles stand in the store. What lies beside a video is only known from a
// look at the disk since the start, so nothing is said from an old list.
package library

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/subflux/internal/disk"
	"github.com/cplieger/subflux/internal/store"
	"github.com/cplieger/subflux/internal/subsync/ffmpeg"
)

var (
	// ErrNoSource is a name that is not in the settings.
	ErrNoSource = errors.New("there is no such source")
	// ErrRestarted is a source that was restarted, replaced or set anew while it
	// was read.
	// Nothing was taken from it.
	ErrRestarted = errors.New("the source restarted while it was read")
)

// Reader is one Sonarr or Radarr.
type Reader interface {
	Info(ctx context.Context) (arrapi.Info, error)
	// All reads every title, One the title with the source's own number. The
	// paths are as the source sees them.
	All(ctx context.Context) ([]store.Title, error)
	One(ctx context.Context, inner string) (store.Title, bool, error)
	// Since reads what changed the files of titles from then on, the oldest first.
	Since(ctx context.Context, then time.Time) ([]change, error)
}

// change is an event in the history of a source.
type change struct {
	At    time.Time
	Inner string // the title
	ID    int
}

// Source is one of the settings.
type Source struct {
	Reader Reader
	Name   string
	Print  string // changes with anything that changes what is read
	Paths  []Mapping
}

// Library is made with New.
type Library struct {
	store   *store.Store
	disk    *disk.Disk
	log     *slog.Logger
	probe   func(context.Context, *os.File) ([]ffmpeg.Stream, error)
	sources map[string]*source
	folders map[string]look
	rules   Rules
	mu      sync.RWMutex
}

type source struct {
	Source
	seen map[int]time.Time // changes that were read, for as long as they are asked for again
	one  sync.Mutex        // held while it is read
}

// look is what the last one at a folder found.
type look struct {
	found *disk.Folder
	err   error
}

// New is the library of st. probe lists the streams of a video.
func New(st *store.Store, d *disk.Disk, probe func(context.Context, *os.File) ([]ffmpeg.Stream, error), log *slog.Logger) *Library {
	return &Library{store: st, disk: d, probe: probe, log: log, sources: map[string]*source{}, folders: map[string]look{}}
}

// Set brings the library to the settings.
func (l *Library) Set(sources []Source, rules Rules) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := map[string]*source{}
	for _, s := range sources {
		now[s.Name] = &source{Source: s, seen: map[int]time.Time{}}
	}
	l.sources, l.rules = now, rules
}

func (l *Library) source(name string) (*source, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if s := l.sources[name]; s != nil {
		return s, nil
	}
	return nil, ErrNoSource
}

// Print is that of the source name as it is set now.
func (l *Library) Print(name string) string {
	if s, err := l.source(name); err == nil {
		return s.Print
	}
	return ""
}

// current reports whether s is still in the settings as it is.
func (l *Library) current(s *source) bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.sources[s.Name] == s
}

// Read is what a reading of a source came to.
type Read struct {
	store.Taken
	// Refused are files left out because their path has a sign that no path
	// should have, such as a line break.
	Refused int
}

const (
	// back is how far the first reading looks for the newest change, by which
	// the source's clock is known: ours can be wrong.
	back = 24 * time.Hour
	// again is how much of the time already read is asked for again: a source
	// can write down an event a little after its time.
	again = 2 * time.Minute
	// many is from how many changed titles on the whole list is read instead.
	many = 100
)

// ReadAll reads every title of a source. emptied confirms a source that lists
// none any more. Look at the folders it answers next.
func (l *Library) ReadAll(ctx context.Context, name string, emptied bool) (Read, error) {
	s, err := l.source(name)
	if err != nil {
		return Read{}, err
	}
	s.one.Lock()
	defer s.one.Unlock()
	return l.readAll(ctx, s, emptied)
}

func (l *Library) readAll(ctx context.Context, s *source, emptied bool) (Read, error) {
	before, err := s.Reader.Info(ctx)
	if err != nil {
		return Read{}, err
	}
	// First how far the history goes, then the titles: what changes between is
	// read twice, never missed.
	begun := time.Now()
	upTo := begun.Add(-back)
	changes, err := s.Reader.Since(ctx, upTo)
	if err != nil {
		return Read{}, err
	}
	for _, c := range changes {
		if c.At.After(upTo) {
			upTo = c.At
		}
	}
	titles, err := s.Reader.All(ctx)
	if err != nil {
		return Read{}, err
	}
	after, err := s.Reader.Info(ctx)
	if err != nil {
		return Read{}, err
	}
	if before != after || !l.current(s) {
		return Read{}, ErrRestarted
	}
	out := Read{Refused: s.place(titles)}
	out.Taken, err = l.store.Take(ctx, store.Reading{
		Source: s.Name, Titles: titles, Whole: true, Emptied: emptied,
		Mark: &store.Source{Whole: begun.UTC(), UpTo: upTo.UTC(), Print: s.Print},
	})
	return out, err
}

// ReadChanges reads the titles of a source whose files changed since the last
// reading, or all if it was never read whole.
func (l *Library) ReadChanges(ctx context.Context, name string) (Read, error) {
	s, err := l.source(name)
	if err != nil {
		return Read{}, err
	}
	s.one.Lock()
	defer s.one.Unlock()
	mark, err := l.store.SourceOf(ctx, name)
	if err != nil {
		return Read{}, err
	}
	if mark.UpTo.IsZero() || mark.Print != s.Print {
		return l.readAll(ctx, s, false)
	}
	from := mark.UpTo.Add(-again)
	changes, err := s.Reader.Since(ctx, from)
	if err != nil {
		return Read{}, err
	}
	inners := s.news(changes)
	for _, c := range changes {
		if c.At.After(mark.UpTo) {
			mark.UpTo = c.At.UTC()
		}
	}
	var out Read
	switch {
	case len(inners) > many:
		out, err = l.readAll(ctx, s, false)
	case len(inners) > 0:
		out, err = l.readSome(ctx, s, inners, &mark)
	}
	if err != nil {
		return Read{}, err
	}
	for _, c := range changes {
		s.seen[c.ID] = c.At
	}
	maps.DeleteFunc(s.seen, func(_ int, at time.Time) bool { return at.Before(from) })
	return out, nil
}

// news are the titles in changes that were not read since.
func (s *source) news(changes []change) []string {
	out := map[string]bool{}
	for _, c := range changes {
		if _, known := s.seen[c.ID]; !known {
			out[c.Inner] = true
		}
	}
	return slices.Sorted(maps.Keys(out))
}

func (l *Library) readSome(ctx context.Context, s *source, inners []string, mark *store.Source) (Read, error) {
	titles := make([]store.Title, 0, len(inners))
	for _, inner := range inners {
		t, found, err := s.Reader.One(ctx, inner)
		if err != nil {
			return Read{}, err
		}
		if found { // else it is gone, which the next whole reading says
			titles = append(titles, t)
		}
	}
	if !l.current(s) {
		return Read{}, ErrRestarted
	}
	out := Read{Refused: s.place(titles)}
	var err error
	out.Taken, err = l.store.Take(ctx, store.Reading{Source: s.Name, Titles: titles, Mark: mark})
	return out, err
}

// Look looks at folders and remembers what lies there. It goes on after a folder
// that is away, and returns how many are.
func (l *Library) Look(ctx context.Context, folders ...string) (away int, err error) {
	for _, f := range folders {
		if err := ctx.Err(); err != nil {
			return away, err
		}
		found, err := l.disk.Look(ctx, f)
		if err != nil && !errors.Is(err, disk.ErrAway) && !errors.Is(err, disk.ErrVideoGone) {
			l.log.Warn("a media folder could not be read", "error", err)
		}
		if err != nil && !errors.Is(err, disk.ErrVideoGone) {
			away++
		}
		l.mu.Lock()
		l.folders[f] = look{found: found, err: err}
		l.mu.Unlock()
	}
	return away, nil
}

// Misplaced are the folders that hold titles of a source and are in none of the
// media folders, so that nothing is known of them. When not one of its videos is
// where the source says, they are the folders that should hold them.
func (l *Library) Misplaced(ctx context.Context, name string) ([]string, error) {
	titles, err := l.store.Titles(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("read the titles: %w", err)
	}
	outside, gone, seen := map[string]bool{}, map[string]bool{}, false
	l.mu.RLock()
	defer l.mu.RUnlock()
	for i := range titles {
		above := filepath.Dir(titles[i].Folder)
		for _, f := range titles[i].Files {
			switch at, looked := l.folders[folderOf(f.Path)]; {
			case looked && errors.Is(at.err, disk.ErrOutside):
				outside[above] = true
			case looked && errors.Is(at.err, disk.ErrVideoGone):
				gone[above] = true
			default:
				seen = true
			}
		}
	}
	if !seen {
		maps.Copy(outside, gone)
	}
	return slices.Sorted(maps.Keys(outside)), nil
}

// Folders are all to look at: first those that only a record of ours names, so
// that what was moved is missed there before it is found, then those with a video
// that a source lists.
func (l *Library) Folders(ctx context.Context) ([]string, error) {
	titles, err := l.store.Titles(ctx, "")
	if err != nil {
		return nil, fmt.Errorf("read the titles: %w", err)
	}
	listed := map[string]bool{}
	for i := range titles {
		for _, f := range titles[i].Files {
			listed[folderOf(f.Path)] = true
		}
	}
	ours, err := l.store.SubtitleFolders(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the folders of our subtitles: %w", err)
	}
	ours = slices.DeleteFunc(ours, func(f string) bool { return listed[f] })
	return append(ours, slices.Sorted(maps.Keys(listed))...), nil
}
