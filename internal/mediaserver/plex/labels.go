package plex

import (
	"context"

	"github.com/cplieger/plexapi/v4"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/mediaserver"
)

// maxLabels bounds one file's labels; the Set bounds each string.
const maxLabels = 64

// Labels lists the sidecar subtitle streams, the ones carrying a key, of the
// media part at t.Path, at most 64. The file search runs in each owning
// section until one lists an item, none listing one being ErrNotHeld; then
// the listed items' metadata are read in turn until one holds the part, so
// a file that moved between the two reads is read from the next item, and
// none holding it is CauseChanged. Every episode of a multi-episode file
// holds a part over the same file and streams, so one part is read. File
// stays "", since a Plex stream names no file.
func (a *adapter) Labels(ctx context.Context, t mediaserver.Target) ([]mediaserver.Label, error) {
	var items []plexapi.Item
	for _, s := range sections(t) {
		var err error
		if items, err = a.c.ItemsByFile(ctx, s.key, s.kind, t.Path.Unredacted()); err != nil {
			return nil, classify(err)
		}
		if len(items) > 0 {
			break
		}
	}
	if len(items) == 0 {
		return nil, mediaserver.ErrNotHeld
	}
	for i := range items {
		it, err := a.c.Metadata(ctx, plexapi.RatingKey(items[i].RatingKey))
		if err != nil {
			return nil, classify(err)
		}
		if p := partAt(it, t.Path.Unredacted()); p != nil {
			return sidecars(p.Stream), nil
		}
	}
	return nil, mediaserver.Classified(mediaserver.CauseChanged, 0, true, nil)
}

// partAt answers the item's first media part over serverPath, nil when none.
func partAt(it *plexapi.Item, serverPath string) *plexapi.Part {
	for i := range it.Media {
		for j := range it.Media[i].Part {
			if p := &it.Media[i].Part[j]; p.File == serverPath {
				return p
			}
		}
	}
	return nil
}

// sidecars answers each sidecar subtitle stream's label, at most maxLabels.
func sidecars(streams []plexapi.Stream) []mediaserver.Label {
	var out []mediaserver.Label
	for i := range streams {
		s := &streams[i]
		if !s.IsSubtitle() || s.Key == "" {
			continue
		}
		if len(out) == maxLabels {
			break
		}
		out = append(out, mediaserver.Label{
			LanguageTag: s.LanguageTag,
			Display:     s.DisplayTitle,
			Flags:       language.Flags{HI: s.HearingImpaired, Forced: s.Forced},
		})
	}
	return out
}
