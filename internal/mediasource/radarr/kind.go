// Package radarr is the media source over Radarr (API v3), through arrapi
// v4. A movie is a root of kind Movie holding one item, its file's path,
// scene name and decimal file id (its Variant) when it has one; both
// natives are the decimal movie id.
package radarr

import (
	"log/slog"
	"sync/atomic"
	"time"

	arrradarr "github.com/cplieger/arrapi/v4/radarr"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/arr"
)

// Kind is the row of the source table.
var Kind = mediasource.AdapterKind{Type: "radarr", Display: "Radarr", New: newAdapter}

// Adapter answers for one Radarr entry. It is safe for concurrent use.
type Adapter struct {
	c       *arrradarr.Client
	log     *slog.Logger
	link    string
	version arr.Version
	noID    atomic.Int64 // movies with no TMDB id in the last completed walk
}

var _ mediasource.Adapter = (*Adapter)(nil)

// newAdapter is Kind.New: it builds the client and makes no request. With no Deps.HTTP, arrapi's own client sends through
// Deps.Proxy; a nil Deps field otherwise leaves arrapi's default.
func newAdapter(cfg mediasource.Config, deps mediasource.Deps) (mediasource.Adapter, error) {
	opts := []arrradarr.Option{arrradarr.WithTimeout(30 * time.Second), arrradarr.WithMaxAttempts(3)}
	if deps.HTTP != nil {
		opts = append(opts, arrradarr.WithHTTPClient(deps.HTTP))
	} else {
		opts = append(opts, arrradarr.WithProxy(deps.Proxy))
	}
	log := slog.Default()
	if deps.Logger != nil {
		log = deps.Logger
	}
	log = log.With("source_id", cfg.ID)
	if deps.Logger != nil {
		opts = append(opts, arrradarr.WithLogger(log))
	}
	c, err := arrradarr.New(cfg.URL, cfg.APIKey, opts...)
	if err != nil {
		return nil, arr.ErrClient
	}
	return &Adapter{c: c, log: log, link: cfg.LinkBase()}, nil
}
