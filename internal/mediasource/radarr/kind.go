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
	"github.com/cplieger/go/errcode"
	"github.com/cplieger/go/masked"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/arr"
)

// Kind is the registry row app adds to settings.Registries.Sources.
var Kind = mediasource.AdapterKind{Type: "radarr", Display: "Radarr", Schema: arr.Schema("Radarr"), New: newAdapter}

// Adapter answers for one Radarr entry. It is safe for concurrent use.
type Adapter struct {
	c       *arrradarr.Client
	poster  *arr.Poster
	log     *slog.Logger
	v       arr.Values
	version arr.Version
	noID    atomic.Int64 // movies with no TMDB id in the last completed walk
}

var _ mediasource.Adapter = (*Adapter)(nil)

// errClient is arrapi's refusal of an entry ReadValues passed, whose text
// subflux does not relay.
var errClient = &formschema.FieldError{Code: errcode.FieldMalformed, Message: "the client refuses url or api_key"}

// newAdapter is Kind.New: it validates the entry and builds the client,
// making no request. With no Deps.HTTP, arrapi's own client sends through
// Deps.Proxy; a nil Deps field otherwise leaves arrapi's default.
func newAdapter(cfg mediasource.Config, deps mediasource.Deps) (mediasource.Adapter, error) { //nolint:gocritic // hugeParam: Config is the section value AdapterKind.New takes
	v, err := arr.ReadValues(cfg.Values)
	if err != nil {
		return nil, err
	}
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
	log = log.With("source", cfg.ID)
	if deps.Logger != nil {
		opts = append(opts, arrradarr.WithLogger(log))
	}
	c, err := arrradarr.New(v.URL, masked.NewSecret(v.APIKey), opts...)
	if err != nil {
		return nil, errClient
	}
	return &Adapter{c: c, poster: arr.NewPoster(deps.HTTP, deps.Proxy), log: log, v: v}, nil
}
