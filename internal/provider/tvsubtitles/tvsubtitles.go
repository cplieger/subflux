// Package tvsubtitles is the TVsubtitles.net provider: TV episode subtitles
// read from the site's pages by show title, season and episode. It scrapes
// HTML, as the site publishes no API, so its entry is a named Exception.
package tvsubtitles

import (
	"context"
	"errors"
	"net/http"

	"github.com/cplieger/subflux/internal/cache"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
)

// ID is TVsubtitles.net's provider id.
const ID provider.ProviderID = "tvsubtitles"

const (
	host    = "www.tvsubtitles.net"
	siteURL = "https://" + host

	// maxPageBody holds the show index, about 600 KB in the capture.
	maxPageBody     = 2 << 20
	maxDownloadBody = 10 << 20
)

// NewEntry is TVsubtitles.net's row of the provider table.
func NewEntry() provider.Entry {
	return provider.Entry{
		ID:        ID,
		Summary:   "TV episode subtitles read from the TVsubtitles.net site by show title; needs no account.",
		Hosts:     []string{host},
		Languages: languages,
		Kinds:     []media.Kind{media.Episode},
		Schemes:   []media.Scheme{media.TVDB},
		Exception: true,
		New: func(c provider.Client, _ formschema.Values) (provider.Adapter, error) {
			return &adapter{c: c, index: cache.New(cache.NonEmpty[show])}, nil
		},
	}
}

type adapter struct {
	index *cache.Cache[[]show]
	c     provider.Client
}

var _ provider.Closer = (*adapter)(nil)

// Close ends the show index's fetch in flight and waits for it.
func (a *adapter) Close(ctx context.Context) error { return a.index.Close(ctx) }

func (a *adapter) page(ctx context.Context, u string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := a.c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return provider.ReadAll(resp, limit)
}

func notFound(err error) bool {
	f, ok := errors.AsType[*provider.Failure](err)
	return ok && f.Kind == provider.NotFound
}
