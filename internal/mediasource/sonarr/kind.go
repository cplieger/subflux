// Package sonarr is the media source over Sonarr v4 (API v3) and v5 (API
// v5), through arrapi v4. A series is a root of kind Episode; every episode
// Sonarr lists is an item placed in the series' own order, with its file's
// path and scene name when it has one, numbered in the series' scheme.
package sonarr

import (
	"log/slog"
	"time"

	arrsonarr "github.com/cplieger/arrapi/v4/sonarr"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/arr"
)

// Kind is the row of the source table.
var Kind = mediasource.AdapterKind{Type: "sonarr", Display: "Sonarr", New: newAdapter}

// Adapter answers for one Sonarr entry. It is safe for concurrent use.
type Adapter struct {
	c       *arrsonarr.Client
	log     *slog.Logger
	link    string
	version arr.Version
}

var _ mediasource.Adapter = (*Adapter)(nil)

// newAdapter is Kind.New: it builds the client and makes no request. With no Deps.HTTP, arrapi's own client sends through
// Deps.Proxy; a nil Deps field otherwise leaves arrapi's default.
func newAdapter(cfg mediasource.Config, deps mediasource.Deps) (mediasource.Adapter, error) {
	opts := []arrsonarr.Option{arrsonarr.WithTimeout(30 * time.Second), arrsonarr.WithMaxAttempts(3)}
	if deps.HTTP != nil {
		opts = append(opts, arrsonarr.WithHTTPClient(deps.HTTP))
	} else {
		opts = append(opts, arrsonarr.WithProxy(deps.Proxy))
	}
	log := slog.Default()
	if deps.Logger != nil {
		log = deps.Logger
	}
	log = log.With("source_id", cfg.ID)
	if deps.Logger != nil {
		opts = append(opts, arrsonarr.WithLogger(log))
	}
	c, err := arrsonarr.New(cfg.URL, cfg.APIKey, opts...)
	if err != nil {
		return nil, arr.ErrClient
	}
	return &Adapter{c: c, log: log, link: cfg.LinkBase()}, nil
}
