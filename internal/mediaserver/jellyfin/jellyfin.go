// Package jellyfin is Jellyfin 12.4 as a mediaserver adapter. The adapter
// finds a video's item by name inside the library that owns the path, and
// Jellyfin re-reads a video from its path or, for a version of another
// file's item, from that item, so the adapter keeps nothing between calls.
package jellyfin

import (
	"context"
	"log/slog"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/jellyapi"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediasource"
)

// Kind is the jellyfin row of the media server registry.
var Kind = mediaserver.AdapterKind{Type: "jellyfin", New: newAdapter}

// adapter is one Jellyfin server. It is safe for concurrent use.
type adapter struct{ c *jellyapi.Client }

var _ mediaserver.Adapter = (*adapter)(nil)

// newJellyfin builds jellyapi's own client with deps.Logger and deps.Proxy; a
// path of the address is kept, as Jellyfin's base URL setting. It makes no
// request.
func newJellyfin(cfg mediaserver.Config, deps mediasource.Deps) (*adapter, error) {
	log := deps.Logger
	if log == nil {
		log = slog.Default()
	}
	c, err := jellyapi.New(cfg.URL, cfg.APIKey, jellyapi.WithLogger(log), jellyapi.WithProxy(deps.Proxy))
	if err != nil {
		return nil, mediaserver.Refused(err)
	}
	return &adapter{c: c}, nil
}

func newAdapter(cfg mediaserver.Config, deps mediasource.Deps) (mediaserver.Adapter, error) {
	a, err := newJellyfin(cfg, deps)
	if err != nil {
		return nil, err
	}
	return a, nil
}

// videoLibraries are the content types whose libraries can hold a video
// subflux writes a subtitle for; "" is a library with no content type.
var videoLibraries = map[string]bool{"movies": true, "tvshows": true, "homevideos": true, "mixed": true, "": true}

// Folders answers every location of each video library, with the library
// handle "<CollectionType>/<ItemID>"; music, book and other libraries are
// left out.
func (a *adapter) Folders(ctx context.Context) ([]mediaserver.Folder, error) {
	libs, err := a.c.Libraries(ctx)
	if err != nil {
		return nil, classify(err)
	}
	var out []mediaserver.Folder
	for i := range libs {
		l := &libs[i]
		if !videoLibraries[l.CollectionType] {
			continue
		}
		for _, p := range l.Locations {
			out = append(out, mediaserver.Folder{Path: mediaserver.ServerText(p), Library: l.CollectionType + "/" + l.ItemID})
		}
	}
	return out, nil
}

// Refresh asks Jellyfin to re-read the video at t.Path. A version whose
// file is a media source of an item whose Path is another file gets that
// item's refresh, since a report of its path re-reads the whole library
// folder or season. Any other video, a name miss, an unscanned file and a
// locate read answered with a permanent failure included, is reported as
// modified once whatever its owners, which Jellyfin answers 204 for any
// path. A transient locate failure is returned, so the refresh is retried.
func (a *adapter) Refresh(ctx context.Context, t mediaserver.Target) error {
	it, _, _, err := a.locate(ctx, t)
	switch {
	case err != nil && httpclient.IsTransient(err):
		return err
	case err == nil && it != nil && it.Path != t.Path.Unredacted():
		return classify(a.c.RefreshItem(ctx, it.ID))
	}
	return classify(a.c.ReportMediaUpdated(ctx, []jellyapi.MediaUpdate{{Path: t.Path.Unredacted(), Type: jellyapi.UpdateModified}}))
}
