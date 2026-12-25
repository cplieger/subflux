package library

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/cplieger/subflux/internal/disk"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/store"
)

// The kinds of a subtitle beside the plain one.
const (
	Forced = "forced"
	SDH    = "sdh"
)

// Rules is which subtitles a video should have.
type Rules struct {
	Languages language.Policy
	// Ignored are formats of tracks in a video that do not count, such as "pgs".
	Ignored []string
}

// State is why nothing can be said, or searched, for a video. Empty is ready.
type State string

// The states of a video.
const (
	Ready     State = ""
	NotLooked State = "not_looked"     // nobody looked at its folder since the start
	Away      State = "away"           // its media folder is not there
	Gone      State = "gone"           // the source lists it and it is not there
	Shared    State = "shared"         // another video has its name up to the extension
	NotRead   State = "tracks_unknown" // nobody could look into it
)

// Have is what there is of a wanted subtitle.
type Have string

// What there is.
const (
	There   Have = "there"
	Close   Have = "close" // in a close form of the language, such as another country's
	Missing Have = "missing"
	Unknown Have = "unknown" // the State says why
)

// Want is a subtitle the rules ask for.
type Want struct {
	store.Speech
	Have   Have
	Locked bool // stays as it is: nothing is searched
}

// Video is one file of a title.
type Video struct {
	State  State
	Path   string
	Of     []store.Of
	Wants  []Want
	Tracks store.Tracks
	disk.Beside
}

// Locks is every lock, for Videos.
type Locks map[lockKey]bool

type lockKey struct {
	store.Place
	store.Speech
}

// Locks reads every lock.
func (l *Library) Locks(ctx context.Context) (Locks, error) {
	list, err := l.store.Locks(ctx)
	if err != nil {
		return nil, err
	}
	out := Locks{}
	for i := range list {
		out[lockKey{list[i].Place, list[i].Speech}] = true
	}
	return out, nil
}

// Videos judges the videos of a title, by path.
func (l *Library) Videos(ctx context.Context, t *store.Title, locks Locks) ([]Video, error) {
	out := make([]Video, 0, len(t.Files))
	for _, f := range slices.SortedFunc(maps.Values(t.Files), func(a, b store.File) int { return strings.Compare(a.Path, b.Path) }) {
		v, err := l.Video(ctx, t, f.Path, locks)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// Video judges one video of a title.
func (l *Library) Video(ctx context.Context, t *store.Title, path string, locks Locks) (Video, error) {
	v := Video{Path: path, Of: t.At(path)}
	var err error
	if v.State, err = l.see(ctx, &v); err != nil {
		return Video{}, err
	}
	l.mu.RLock()
	rules := l.rules
	l.mu.RUnlock()
	v.Wants = rules.wants(t, &v)
	for i := range v.Wants {
		w := &v.Wants[i]
		w.Locked = slices.ContainsFunc(v.Of, func(o store.Of) bool { return locks[lockKey{o.Place, w.Speech}] })
	}
	return v, nil
}

// Folder is what the last look at the folder of video found, nil if there is
// none.
func (l *Library) Folder(video string) *disk.Folder {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.folders[filepath.Dir(video)].found
}

// see fills in what lies beside and inside v.
func (l *Library) see(ctx context.Context, v *Video) (State, error) {
	l.mu.RLock()
	seen, looked := l.folders[filepath.Dir(v.Path)]
	l.mu.RUnlock()
	switch {
	case !looked:
		return NotLooked, nil
	case errors.Is(seen.err, disk.ErrVideoGone):
		return Gone, nil
	case seen.err != nil:
		return Away, nil
	case seen.found.Videos[v.Path] == nil:
		return Gone, nil
	}
	v.Beside = *seen.found.Videos[v.Path]
	if v.Shared {
		return Shared, nil
	}
	tracks, known, err := l.store.TracksOf(ctx, v.Path, v.Version)
	if err != nil {
		return "", err
	}
	if !known {
		return NotRead, nil
	}
	v.Tracks = tracks
	return Ready, nil
}

func (r *Rules) wants(t *store.Title, v *Video) []Want {
	if silent(v.Tracks.List) {
		return nil
	}
	original, _ := language.Parse(t.Original)
	var audio []language.Tag
	have := make([]store.Speech, 0, len(v.Files)+len(v.Tracks.List))
	for i := range v.Tracks.List {
		switch track := &v.Tracks.List[i]; {
		case track.Sound:
			if tag, ok := language.Parse(track.Lang); ok {
				audio = append(audio, tag)
			}
		case !slices.Contains(r.Ignored, track.Codec):
			have = append(have, track.Speech)
		}
	}
	for i := range v.Files {
		have = append(have, v.Files[i].Speech)
	}
	var out []Want
	for _, target := range r.Languages.TargetsFor(original, audio) {
		for _, variant := range target.Variants {
			w := Want{Lang: target.Tag.String(), Kind: kindOf(variant), Have: r.best(target.Tag, variant, have)}
			if w.Have != There && v.State != Ready {
				w.Have = Unknown
			}
			out = append(out, w)
		}
	}
	return out
}

// silent reports whether every sound track says that nobody speaks in it. Then
// there is nothing to translate.
func silent(tracks []store.Track) bool {
	sounds := 0
	for i := range tracks {
		if tracks[i].Sound && !tracks[i].Silent {
			return false
		}
		if tracks[i].Sound {
			sounds++
		}
	}
	return sounds > 0
}

func kindOf(v language.Variant) string {
	switch v {
	case language.Forced:
		return Forced
	case language.HI:
		return SDH
	case language.Standard:
	}
	return ""
}

func (r *Rules) best(target language.Tag, v language.Variant, have []store.Speech) Have {
	best := Missing
	for _, s := range have {
		tag, ok := language.Parse(s.Lang)
		if !ok || !(language.Flags{HI: s.Kind == SDH, Forced: s.Kind == Forced}).Serves(v) {
			continue
		}
		switch r.Languages.Grade(target, tag).Class {
		case language.Exact:
			return There
		case language.Substitute:
			best = Close
		case language.ManualOnly, language.ClassUnrelated:
		}
	}
	return best
}
