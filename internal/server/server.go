// Package server answers the calls of the API: it reads subflux's stores and
// engines and words what they say as wirespec's documents.
package server

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/httpwire"
	storesettings "github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/subflux/internal/clientaddr"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/posters"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/providercalls"
	"github.com/cplieger/subflux/internal/scan"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/syncsched"
	"github.com/cplieger/subflux/internal/tmdbcatalogue"
)

// Deps is what the calls read.
type Deps struct {
	Store  *statedb.Store
	Status *status.Store
	Writer *mediawrite.Writer
	Sync   *syncsched.Aligner
	Scan   *scan.Scanner
	Logger *slog.Logger // nil for slog.Default()
	// SourceKinds and ServerKinds are the programs there can be, and Outbound is
	// how a connection that is tried reaches them.
	SourceKinds []mediasource.AdapterKind
	ServerKinds []mediaserver.AdapterKind
	Outbound    mediasource.Deps
	// Sites are the subtitle sites, and Funnel is the way to them.
	Sites  []settings.Site
	Funnel *providercalls.Funnel
	// Metadata is the section of the TMDB token, and TryToken asks TMDB about one.
	Metadata *storesettings.Section[tmdbcatalogue.Metadata]
	TryToken func(ctx context.Context, token masked.Secret) error
	// Who names who makes a call, for the history of the settings.
	Who func(ctx context.Context) string
	// Zone is subflux's own time zone.
	Zone func(ctx context.Context) *time.Location
	// Roots are subflux's own media folders.
	Roots mediaserver.RootsFunc
	// Sources are the sources that are read.
	Sources func() *mediasource.Set
	// Posters are the pictures the sources have of their titles.
	Posters *posters.Posters
	// Active is what works on the library, false until there are languages and a
	// source that can be read.
	Active func() (Active, bool)
	// Stored reads what a person has set up.
	Stored func(ctx context.Context) (Stored, error)
	// Exposure is why requests from public addresses are a danger, false when
	// none was seen.
	Exposure func() (clientaddr.Exposure, bool)
	// Searched is told when a person has changed the line of searches.
	Searched func()
	// Caller names who sent the request ctx belongs to.
	Caller func(ctx context.Context) status.Caller
}

// Active is what works on the library.
type Active struct {
	Servers *mediaserver.Set
	Search  *search.Engine
	// IgnoredCodecs are the embedded tracks' codecs that satisfy no target.
	IgnoredCodecs []string
}

// Stored is what a person has set up, whether it works or not.
type Stored struct {
	Languages language.Policy
	Sources   []statedb.SourceRow
	Sites     []provider.Config
	// Address is where people reach subflux, empty when it has only its number.
	Address string
}

type server struct {
	Deps
	previews previews
}

// Bindings are the calls d serves, by the names of wirespec's table.
func Bindings(d Deps) []httpwire.Binding {
	s := &server{Deps: d}
	return slices.Concat(Status(d.Status, d.Zone), s.setup(), s.library(), s.files(), s.candidates(), s.starts(), s.searches(), s.jobs(), s.config(), s.connections(), s.sites())
}

const noInstance errcode.Code = "instance_unknown"

// refused is the answer of a call that names what is not there.
func refused(code errcode.Code, message string) error {
	return &httpwire.Error{Code: code, Message: message}
}

func errNotConfigured() error {
	return refused("not_configured", "subflux has no working settings yet")
}

// few pages rows that are all there already, in the order of their ids.
func few[R any](rows []R, id func(*R) string) func(context.Context, statedb.From, int) (statedb.Page[R], error) {
	return func(_ context.Context, from statedb.From, limit int) (p statedb.Page[R], _ error) {
		at, found := 0, false
		if from.Place != "" {
			at, found = slices.BinarySearchFunc(rows, from.Place, func(r R, place string) int { return cmp.Compare(id(&r), place) })
		}
		switch {
		case from.Back:
			at = max(at-limit, 0)
		case found:
			at++
		}
		if at >= len(rows) {
			at = max(len(rows)-limit, 0)
		}
		p.Rows, p.Offset, p.Total = rows[at:min(at+limit, len(rows))], at, len(rows)
		if len(p.Rows) > 0 {
			p.First, p.Last = id(&p.Rows[0]), id(&p.Rows[len(p.Rows)-1])
		}
		return p, nil
	}
}

// page answers the page a List call asks for: read's rows at the place the
// call's cursor holds, each as doc words it, sealed with the places of its ends.
func page[P, Q, R, D any](ctx context.Context, call *httpwire.Call[P, Q, httpwire.None, httpwire.None],
	read func(context.Context, statedb.From, int) (statedb.Page[R], error), doc func(*R) D,
) (l httpwire.List[D], err error) {
	place, back, err := call.OpenCursor(nil)
	if err != nil {
		return l, err
	}
	p, err := read(ctx, statedb.From{Place: string(place), Back: back}, call.Limit)
	if err != nil {
		return l, err
	}
	l.Offset, l.Total, l.Items = int64(p.Offset), int64(p.Total), make([]D, len(p.Rows))
	for i := range p.Rows {
		l.Items[i] = doc(&p.Rows[i])
	}
	if _, more := p.Next(); more {
		if l.NextCursor, err = call.SealNext([]byte(p.Last)); err != nil {
			return l, err
		}
	}
	if p.Offset > 0 && len(p.Rows) > 0 {
		l.PrevCursor, err = call.SealPrev([]byte(p.First))
	}
	return l, err
}
