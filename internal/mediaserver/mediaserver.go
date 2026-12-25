// Package mediaserver tells a Plex or a Jellyfin that the subtitles beside a video
// changed, so that it shows them without a scan of the whole library.
package mediaserver

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"

	"github.com/cplieger/go/outbound/httpclient"
	"github.com/cplieger/jellyapi"
	"github.com/cplieger/plexapi/v4"
)

var (
	// ErrFolder is a video in none of the server's libraries.
	ErrFolder = errors.New("no library of the server holds this folder")
	// ErrNotYet is a video in a library of the server that the server did not
	// find yet. When it does, it finds the subtitles too.
	ErrNotYet = errors.New("the server does not know this video yet")
)

// Server is one Plex or Jellyfin.
type Server interface {
	// Check asks for what Tell needs, and changes nothing.
	Check(ctx context.Context) error
	// Tell says that what lies beside a video changed. The path is as the server
	// sees it.
	Tell(ctx context.Context, video string) error
}

// Plex tells c.
func Plex(c *plexapi.Client) Server { return plex{c} }

// Jellyfin tells c.
func Jellyfin(c *jellyapi.Client) Server { return jellyfin{c} }

type plex struct{ c *plexapi.Client }

func (p plex) Check(ctx context.Context) error {
	_, err := p.c.Sections(ctx)
	return err
}

// Tell has Plex read every item again that the video is a file of: one film can
// lie in two libraries, and one file can hold two episodes.
func (p plex) Tell(ctx context.Context, video string) error {
	all, err := p.c.Sections(ctx)
	if err != nil {
		return err
	}
	known, found := false, false
	for i := range all {
		s := &all[i]
		kind := map[string]int{plexapi.SectionTypeMovie: plexapi.MetadataTypeMovie, plexapi.SectionTypeShow: plexapi.MetadataTypeEpisode}[s.Type]
		if kind == 0 || !holds(s.Locations, video) {
			continue
		}
		here, err := p.again(ctx, plexapi.RatingKey(s.Key), kind, video)
		if err != nil {
			return err
		}
		known, found = true, found || here
	}
	switch {
	case !known:
		return ErrFolder
	case !found:
		return ErrNotYet
	}
	return nil
}

// again has the items of one library read again that video is a file of, and
// reports whether there is one.
func (p plex) again(ctx context.Context, library plexapi.RatingKey, kind int, video string) (found bool, err error) {
	items, err := p.c.ItemsByFile(ctx, library, kind, video)
	if err != nil {
		return false, err
	}
	for i := range items {
		err := p.c.RefreshMetadata(ctx, plexapi.RatingKey(items[i].RatingKey))
		if missing(err) {
			continue // it was just replaced
		}
		if err != nil {
			return false, err
		}
		found = true
	}
	return found, nil
}

func holds(folders []plexapi.Location, video string) bool {
	for _, f := range folders {
		if inside(f.Path, video) {
			return true
		}
	}
	return false
}

func inside(folder, path string) bool {
	rel, err := filepath.Rel(folder, path)
	return err == nil && filepath.IsLocal(rel)
}

func missing(err error) bool {
	s, ok := errors.AsType[*httpclient.StatusError](err)
	return ok && s.Code == http.StatusNotFound
}

type jellyfin struct{ c *jellyapi.Client }

func (j jellyfin) Check(ctx context.Context) error {
	_, err := j.c.Libraries(ctx)
	return err
}

// Tell reports the video as changed. Jellyfin says yes to any path, so the
// libraries tell first whether it can know this one.
func (j jellyfin) Tell(ctx context.Context, video string) error {
	all, err := j.c.Libraries(ctx)
	if err != nil {
		return err
	}
	for i := range all {
		for _, f := range all[i].Locations {
			if inside(f, video) {
				return j.c.ReportMediaUpdated(ctx, []jellyapi.MediaUpdate{{Path: video, Type: jellyapi.UpdateModified}})
			}
		}
	}
	return ErrFolder
}
