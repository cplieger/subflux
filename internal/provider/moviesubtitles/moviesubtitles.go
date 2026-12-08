// Package moviesubtitles is the MovieSubtitles.org provider: film subtitles
// read from the site's pages by title and year. It scrapes HTML, as the site
// publishes no API, so its entry is a named Exception.
package moviesubtitles

import (
	"errors"
	"net/http"

	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
)

// ID is MovieSubtitles.org's provider id.
const ID provider.ProviderID = "moviesubtitles"

const (
	host    = "www.moviesubtitles.org"
	siteURL = "https://" + host

	// maxPageBody holds a film page, about 120 KB for 61 blocks in the
	// capture.
	maxPageBody     = 2 << 20
	maxDownloadBody = 10 << 20
)

// NewEntry is MovieSubtitles.org's row of the provider table.
func NewEntry() provider.Entry {
	return provider.Entry{
		ID:        ID,
		Summary:   "Film subtitles read from the MovieSubtitles.org site by title and year; needs no account.",
		Hosts:     []string{host},
		Languages: languages,
		Kinds:     []media.Kind{media.Movie},
		Exception: true,
		New: func(c provider.Client, _ formschema.Values) (provider.Adapter, error) {
			return &adapter{c: c}, nil
		},
	}
}

type adapter struct{ c provider.Client }

func (a *adapter) read(req *http.Request, limit int64) ([]byte, error) {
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
