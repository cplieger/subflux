// Package posters keeps the pictures the media sources have of their series and
// films, so that a page of the library asks no source for them.
package posters

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/cplieger/go/core/filesafe"
	"github.com/cplieger/go/httpserver/v3/imagecache"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/arr"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/wirecodes"
)

// Posters are the pictures kept in one folder.
type Posters struct {
	cache *imagecache.Cache
	dir   *os.Root
}

// Open keeps them in dir, which it makes when it is not there, and asks the sources
// of now for those it does not have.
func Open(dir string, sources func() *mediasource.Set) (*Posters, error) {
	root, _, err := filesafe.OpenPrivateDir(dir)
	switch {
	case errors.Is(err, filesafe.ErrSymlinkTarget):
		return nil, errtext.New("the folder of the posters is a link: put a folder in its place")
	case errors.Is(err, filesafe.ErrNotOwned):
		return nil, errtext.New("the folder of the posters belongs to another user than the one subflux runs as")
	case err != nil:
		return nil, errtext.Errorf("could not open the folder of the posters: %w", err)
	}
	fetch := func(ctx context.Context, k imagecache.Key) (img imagecache.Image, found bool, err error) {
		ref := mediasource.NativeRef{ID: mediasource.NativeID(k.ID)}
		kind, wide := strings.CutPrefix(k.File, widePrefix)
		if wrong := ref.Kind.UnmarshalText([]byte(kind)); wrong != nil {
			return img, false, wrong
		}
		source, _, _ := strings.Cut(k.Space, "@")
		body, contentType, found, err := sources().Poster(ctx, media.SourceID(source), ref, wide)
		if err != nil || !found {
			return img, false, err
		}
		data, err := io.ReadAll(body) // the source bounds it
		return imagecache.Image{Type: contentType, Data: data}, true, errors.Join(err, body.Close())
	}
	cache, err := imagecache.New(imagecache.Options{Root: root, Fetch: fetch, Errors: wirecodes.Refuse(), MaxImage: arr.MaxPosterBytes})
	if err != nil {
		return nil, errtext.Errorf("could not read the folder of the posters: %w", errors.Join(err, root.Close()))
	}
	return &Posters{cache: cache, dir: root}, nil
}

// widePrefix stands before a title's kind in the name of the copy of its wide picture.
const widePrefix = "wide-"

// Serve answers the poster the source of t has of it, or the wide picture. Each install
// has pictures of its own, since another one has other titles under the same numbers.
func (p *Posters) Serve(w http.ResponseWriter, r *http.Request, t *statedb.SourceTitle, wide bool) error {
	kind, err := t.Native.Kind.MarshalText()
	if err != nil {
		return err
	}
	file := string(kind)
	if wide {
		file = widePrefix + file
	}
	install := sha256.Sum256([]byte(t.Install)) // it can be of any length
	p.cache.Serve(w, r, imagecache.Key{Space: string(t.Source) + "@" + hex.EncodeToString(install[:8]), ID: string(t.Native.ID), File: file})
	return nil
}

// Close ends the calls to the sources, until ctx ends at the latest.
func (p *Posters) Close(ctx context.Context) error {
	return errors.Join(p.cache.Shutdown(ctx), p.dir.Close())
}
