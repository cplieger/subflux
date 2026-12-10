package jellyfin

import (
	"cmp"
	"context"
	"errors"
	"path"
	"slices"
	"strings"

	"github.com/cplieger/jellyapi"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/mediaserver"
)

const (
	// maxLabels bounds one file's labels; the Set bounds each string.
	maxLabels = 64
	// maxIDs is the most ids one ItemsByID request carries: Jellyfin 12.4
	// sends no answer at all to a request line past its 8 KB limit, which a
	// 300-id read reaches, so the read would only end at its deadline.
	maxIDs = 200
)

// owner is one library owning a target: its folder, content type and id.
type owner struct{ folder, collection, id string }

// owners answers t's owning libraries, deepest folder first, each once.
func owners(t mediaserver.Target) []owner {
	var out []owner
	seen := map[string]bool{}
	for _, o := range t.Owners {
		if seen[o.Library] {
			continue
		}
		seen[o.Library] = true
		collection, id, _ := strings.Cut(o.Library, "/")
		out = append(out, owner{folder: o.Path, collection: collection, id: id})
	}
	return out
}

// Labels lists the external subtitle streams of the media source at t.Path,
// at most 64. Jellyfin has no search by path, so each owning library is
// searched by the names Jellyfin gives the video's movie, home video or
// series, the hits in t.Path's directory are read with their sources, and
// the source at t.Path answers. A short listing's rows are used, the short
// answer being the line's error only when nothing is found; otherwise no
// source at t.Path is CauseNotFound, never ErrNotHeld, since a name miss
// doesn't prove the server lacks the video.
func (a *adapter) Labels(ctx context.Context, t mediaserver.Target) ([]mediaserver.Label, error) {
	var short error
	var asked string
	for _, o := range owners(t) {
		for _, s := range searches(o.folder, o.collection, t.Path) {
			asked = s.name
			src, cut, err := a.find(ctx, o.id, s, t.Path)
			if err != nil {
				return nil, classify(err)
			}
			if src != nil {
				return sidecars(src.Streams), nil
			}
			short = cmp.Or(cut, short)
		}
	}
	if short != nil {
		return nil, classify(short)
	}
	return nil, &mediaserver.ServerError{Cause: mediaserver.CauseNotFound, Name: asked, Answered: asked != ""}
}

// find runs s in the library lib and reads the items it keeps with their
// sources, answering the source at file. short is a listing's short answer
// beside its rows; err is any other failure, the item read's short answer
// included.
func (a *adapter) find(ctx context.Context, lib string, s search, file string) (src *jellyapi.MediaSource, short, err error) {
	kept, short, err := a.kept(ctx, lib, s, file)
	if err != nil || len(kept) == 0 {
		return nil, short, err
	}
	ids := make([]string, len(kept))
	for i := range kept {
		ids[i] = kept[i].ID
	}
	items, err := a.c.ItemsByID(ctx, ids...)
	if err != nil {
		return nil, nil, err
	}
	return sourceAt(items, file), short, nil
}

// kept runs s in the library lib and answers the items that may hold file:
// a video's hit at file, a movie's hits in file's directory (the versions of
// one movie folder are one movie whose Path is one of them), and a series
// hit's episodes in file's directory, listed under the series. Past maxIDs
// only the item at file is kept. A short listing's rows are kept, and its
// error is short.
func (a *adapter) kept(ctx context.Context, lib string, s search, file string) (kept []jellyapi.Item, short, err error) {
	hits, err := a.c.ItemsByName(ctx, lib, s.name, s.kind)
	if short, err = split(err); err != nil {
		return nil, nil, err
	}
	dir := path.Dir(file)
	for _, h := range hits {
		switch {
		case s.kind == jellyapi.KindVideo && h.Path == file,
			s.kind == jellyapi.KindMovie && path.Dir(h.Path) == dir:
			kept = append(kept, h)
		case s.kind == jellyapi.KindSeries && h.Path == s.folder:
			eps, cut, err := a.episodes(ctx, h.ID, dir)
			if err != nil {
				return nil, nil, err
			}
			kept, short = append(kept, eps...), cmp.Or(cut, short)
		}
	}
	if len(kept) > maxIDs {
		kept = slices.DeleteFunc(kept, func(it jellyapi.Item) bool { return it.Path != file })
	}
	return kept, short, nil
}

// episodes lists the series' episodes in dir, with a short listing's error
// as short.
func (a *adapter) episodes(ctx context.Context, series, dir string) (eps []jellyapi.Item, short, err error) {
	all, err := a.c.ItemsUnder(ctx, series, jellyapi.KindEpisode)
	if short, err = split(err); err != nil {
		return nil, nil, err
	}
	for _, e := range all {
		if path.Dir(e.Path) == dir {
			eps = append(eps, e)
		}
	}
	return eps, short, nil
}

// split parts a listing's error into its short answer, which comes beside
// usable rows, and any other failure.
func split(err error) (short, failed error) {
	if isShort(err) {
		return err, nil
	}
	return nil, err
}

func isShort(err error) bool {
	_, ok := errors.AsType[*jellyapi.ShortAnswerError](err)
	return ok
}

// sourceAt answers the first item's media source at file, nil when none.
func sourceAt(items []jellyapi.Item, file string) *jellyapi.MediaSource {
	for i := range items {
		for j := range items[i].Sources {
			if src := &items[i].Sources[j]; src.Path == file {
				return src
			}
		}
	}
	return nil
}

// sidecars answers each external subtitle stream's label, at most
// maxLabels, File being the sidecar's base name.
func sidecars(streams []jellyapi.MediaStream) []mediaserver.Label {
	out := []mediaserver.Label{}
	for i := range streams {
		s := &streams[i]
		if s.Type != "Subtitle" || !s.IsExternal {
			continue
		}
		if len(out) == maxLabels {
			break
		}
		out = append(out, mediaserver.Label{
			File:        path.Base(s.Path),
			LanguageTag: s.Language,
			Display:     s.DisplayTitle,
			Flags:       language.Flags{HI: s.IsHearingImpaired, Forced: s.IsForced},
		})
	}
	return out
}
