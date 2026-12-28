// Package server answers the calls of the API: it reads subflux's stores and
// engines and words what they say as wirespec's documents.
package server

import (
	"context"
	"log/slog"
	"slices"

	"github.com/cplieger/go/errcode"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/clientaddr"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/scan"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/syncsched"
)

// Deps is what the calls read.
type Deps struct {
	Store  *statedb.Store
	Status *status.Store
	Writer *mediawrite.Writer
	Sync   *syncsched.Aligner
	Scan   *scan.Scanner
	Logger *slog.Logger // nil for slog.Default()
	// Active is what works on the library, false until there are languages and a
	// source that can be read.
	Active func() (Active, bool)
	// Stored is what a person has set up.
	Stored func() Stored
	// Exposure is why requests from public addresses are a danger, false when
	// none was seen.
	Exposure func() (clientaddr.Exposure, bool)
	// Caller names who sent the request ctx belongs to.
	Caller func(ctx context.Context) status.Caller
}

// Active is what works on the library.
type Active struct {
	Languages language.Policy
	Sources   *mediasource.Set
	Servers   *mediaserver.Set
	Search    *search.Engine
	// IgnoredCodecs are the embedded tracks' codecs that satisfy no target.
	IgnoredCodecs []string
}

// Stored is what a person has set up, whether it works or not.
type Stored struct {
	Languages language.Policy
	Sources   []statedb.SourceRow
	Servers   []statedb.ServerRow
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
	return slices.Concat(s.setup(), s.library(), s.files(), s.candidates(), s.starts(), s.jobs(), s.config())
}

const noInstance errcode.Code = "instance_unknown"

// refused is the answer of a call that names what is not there.
func refused(code errcode.Code, message string) error {
	return &httpwire.Error{Code: code, Message: message}
}

func errNotConfigured() error {
	return refused("not_configured", "subflux has no working settings yet")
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
