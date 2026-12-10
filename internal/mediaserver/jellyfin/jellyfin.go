// Package jellyfin is Jellyfin 12.4 as a mediaserver adapter. The adapter
// finds a video's item by name inside the library that owns the path, and
// Jellyfin re-reads a video from its path or, for a version of another
// file's item, from that item, so the adapter keeps nothing between calls.
package jellyfin

import (
	"context"
	"errors"
	"log/slog"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/masked"
	"github.com/cplieger/jellyapi"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediasource"
)

// Kind is the jellyfin row of the media server registry.
var Kind = mediaserver.AdapterKind{Type: "jellyfin", Schema: schema, New: newAdapter}

var schema = formschema.Schema{Fields: []formschema.Field{
	{Key: "url", Label: "Jellyfin URL", Help: "The address of one Jellyfin server, 12.4 or later; Emby servers are not supported. A URL that spreads requests over several servers isn't supported.", Kind: formschema.String, Required: true},
	{Key: "api_key", Label: "API key", Help: "An API key from Jellyfin's Dashboard, under API Keys. subflux reads the library list, which needs an administrator's key.", Kind: formschema.Secret, Required: true},
}}

var errBadKey = &formschema.RefusedError{Fields: []formschema.FieldError{{
	Path: "api_key", Message: "must be printable characters with no space, quote or backslash",
}}}

// adapter is one Jellyfin server. It is safe for concurrent use.
type adapter struct{ c *jellyapi.Client }

var _ mediaserver.Adapter = (*adapter)(nil)

// newJellyfin builds jellyapi's own client over the entry's url and API key,
// with deps.Logger and mediaserver.DirectClient, after mediaserver.CheckURL,
// which refuses every url jellyapi.New would and names no value; a path is
// kept, as Jellyfin's base URL setting. jellyapi.New's remaining refusal is
// the key's. It never passes deps.HTTP, whose client may follow a proxy
// with the key. It makes no request.
func newJellyfin(cfg mediaserver.Config, deps mediasource.Deps) (*adapter, error) {
	log := deps.Logger
	if log == nil {
		log = slog.Default()
	}
	raw := cfg.Values.String("url")
	if err := mediaserver.CheckURL(raw); err != nil {
		return nil, err
	}
	hc, err := mediaserver.DirectClient()
	if err != nil {
		return nil, mediaserver.Classified(mediaserver.CauseSetup, 0, false, err)
	}
	c, err := jellyapi.New(raw, masked.NewSecret(cfg.Values.Secret("api_key")), jellyapi.WithLogger(log), jellyapi.WithHTTPClient(hc))
	if _, ok := errors.AsType[*jellyapi.ConfigError](err); ok {
		return nil, errBadKey
	}
	if err != nil {
		return nil, mediaserver.Classified(mediaserver.CauseSetup, 0, false, err)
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
