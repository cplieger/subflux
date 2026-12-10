// Package plex is Plex Media Server as a mediaserver adapter. Plex finds a
// video's items with a file search inside each section that owns the path,
// so the adapter keeps nothing between calls.
package plex

import (
	"context"
	"log/slog"
	"net/url"
	"slices"
	"strings"

	"github.com/cplieger/go/masked"
	"github.com/cplieger/plexapi/v4"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediasource"
)

// Kind is the plex row of the media server registry.
var Kind = mediaserver.AdapterKind{Type: "plex", Schema: schema, New: newAdapter}

var schema = formschema.Schema{Fields: []formschema.Field{
	{Key: "url", Label: "Plex URL", Help: "The address of one Plex server. A URL that spreads requests over several servers isn't supported.", Kind: formschema.String, Required: true},
	{Key: "token", Label: "Plex token", Help: "An X-Plex-Token for an account that administers the server.", Kind: formschema.Secret, Required: true},
}}

// adapter is one Plex Media Server. It is safe for concurrent use.
type adapter struct{ c *plexapi.Client }

var _ mediaserver.Adapter = (*adapter)(nil)

var errURLPath = &formschema.RefusedError{Fields: []formschema.FieldError{{
	Path: "url", Message: "must be the server's address with no path; a path prefix is not supported",
}}}

// newPlex builds plexapi's own client over the entry's url and token, with
// deps.Logger and mediaserver.DirectClient, after mediaserver.CheckURL,
// which refuses every url plexapi.New would and names no value. A url with
// a path is refused too: plexapi resolves its absolute routes against the
// url, which drops the path, so a prefix would reach the host's root. It
// never passes deps.HTTP, whose client may follow a redirect or a proxy
// with the token. It makes no request.
func newPlex(cfg mediaserver.Config, deps mediasource.Deps) (*adapter, error) {
	log := deps.Logger
	if log == nil {
		log = slog.Default()
	}
	raw := cfg.Values.String("url")
	if err := mediaserver.CheckURL(raw); err != nil {
		return nil, err
	}
	if u, err := url.Parse(raw); err != nil || u.Path != "" && u.Path != "/" {
		return nil, errURLPath
	}
	hc, err := mediaserver.DirectClient()
	if err != nil {
		return nil, mediaserver.Classified(mediaserver.CauseSetup, 0, false, err)
	}
	c, err := plexapi.New(raw, masked.NewSecret(cfg.Values.Secret("token")), plexapi.WithLogger(log), plexapi.WithHTTPClient(hc))
	if err != nil {
		return nil, mediaserver.Classified(mediaserver.CauseSetup, 0, false, err)
	}
	return &adapter{c: c}, nil
}

func newAdapter(cfg mediaserver.Config, deps mediasource.Deps) (mediaserver.Adapter, error) {
	a, err := newPlex(cfg, deps)
	if err != nil {
		return nil, err
	}
	return a, nil
}

// Folders answers every location of each movie and show section, with the
// library handle "<key>/<type>"; music and photo sections hold nothing
// subflux writes a subtitle for.
func (a *adapter) Folders(ctx context.Context) ([]mediaserver.Folder, error) {
	secs, err := a.c.Sections(ctx)
	if err != nil {
		return nil, classify(err)
	}
	var out []mediaserver.Folder
	for i := range secs {
		s := &secs[i]
		if s.Type != plexapi.SectionTypeMovie && s.Type != plexapi.SectionTypeShow {
			continue
		}
		for _, l := range s.Locations {
			out = append(out, mediaserver.Folder{Path: mediaserver.ServerText(l.Path), Library: s.Key + "/" + s.Type})
		}
	}
	return out, nil
}

// section is one owning section of a target, searched by its key with the
// metadata type its kind holds.
type section struct {
	key  plexapi.RatingKey
	kind int
}

// sections answers t's owning sections, deepest first, each once.
func sections(t mediaserver.Target) []section {
	var out []section
	seen := map[string]bool{}
	for _, o := range t.Owners {
		if seen[o.Library] {
			continue
		}
		seen[o.Library] = true
		key, typ, _ := strings.Cut(o.Library, "/")
		kind := plexapi.MetadataTypeMovie
		if typ == plexapi.SectionTypeShow {
			kind = plexapi.MetadataTypeEpisode
		}
		out = append(out, section{key: plexapi.RatingKey(key), kind: kind})
	}
	return out
}

// search answers the keys of every item holding t.Path in t's owning
// sections, each once, in the order the answers list them.
func (a *adapter) search(ctx context.Context, t mediaserver.Target) ([]string, error) {
	var keys []string
	for _, s := range sections(t) {
		items, err := a.c.ItemsByFile(ctx, s.key, s.kind, t.Path.Unredacted())
		if err != nil {
			return nil, classify(err)
		}
		for i := range items {
			if k := items[i].RatingKey; !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
	}
	return keys, nil
}

// Refresh sends a metadata refresh to every item a file search in each
// owning section finds holding t.Path; none is ErrNotHeld. One failure
// doesn't stop the others. A 404 doesn't prove the item gone, so after any
// the sections are searched once more (recheck); the answer is transient
// when any failure is.
func (a *adapter) Refresh(ctx context.Context, t mediaserver.Target) error {
	keys, err := a.search(ctx, t)
	if err != nil {
		return err
	}
	if len(keys) == 0 {
		return mediaserver.ErrNotHeld
	}
	var failed []error
	missing := map[string]error{}
	for _, k := range keys {
		if err := a.c.RefreshMetadata(ctx, plexapi.RatingKey(k)); err != nil {
			if is404(err) {
				missing[k] = classify(err)
				continue
			}
			failed = append(failed, classify(err))
		}
	}
	if len(missing) > 0 {
		failed = append(failed, a.recheck(ctx, t, keys, missing)...)
	}
	return worst(failed)
}

// recheck searches t's sections again for the keys whose refresh answered
// 404: a key no longer listed is gone and skipped, a key still listed keeps
// its 404, and a key the first search didn't list (a replacement at the
// same path) gets its refresh, with no further search. A failed search
// explains no 404 and stands for them.
func (a *adapter) recheck(ctx context.Context, t mediaserver.Target, sent []string, missing map[string]error) []error {
	now, err := a.search(ctx, t)
	if err != nil {
		return []error{err}
	}
	var failed []error
	for _, k := range sent {
		if err, ok := missing[k]; ok && slices.Contains(now, k) {
			failed = append(failed, err)
		}
	}
	for _, k := range now {
		if slices.Contains(sent, k) {
			continue
		}
		if err := a.c.RefreshMetadata(ctx, plexapi.RatingKey(k)); err != nil {
			failed = append(failed, classify(err))
		}
	}
	return failed
}
