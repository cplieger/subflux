// Package sites is every site subflux can ask for subtitles, each kept to the
// pace it allows.
package sites

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cplieger/go/outbound/site"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/animemap"
	"github.com/cplieger/subflux/internal/provider/animetosho"
	"github.com/cplieger/subflux/internal/provider/assrt"
	"github.com/cplieger/subflux/internal/provider/betaseries"
	"github.com/cplieger/subflux/internal/provider/gestdown"
	"github.com/cplieger/subflux/internal/provider/hdbits"
	"github.com/cplieger/subflux/internal/provider/jimaku"
	"github.com/cplieger/subflux/internal/provider/moviesubtitles"
	"github.com/cplieger/subflux/internal/provider/opensubtitles"
	"github.com/cplieger/subflux/internal/provider/subdl"
	"github.com/cplieger/subflux/internal/provider/subsource"
	"github.com/cplieger/subflux/internal/provider/subsro"
	"github.com/cplieger/subflux/internal/provider/subx"
	"github.com/cplieger/subflux/internal/provider/tsukihime"
	"github.com/cplieger/subflux/internal/provider/tvsubtitles"
	"github.com/cplieger/subflux/internal/provider/yifysubtitles"
)

// More are sites that only a build for trying the app has.
var More []provider.Entry

// animes is the map of the numbers of anime, which two sites read together.
var animes = sync.OnceValue(animemap.New)

// Table is every site, by name.
func Table() []provider.Entry {
	return append([]provider.Entry{
		animetosho.NewEntry(animes()), assrt.NewEntry(), betaseries.NewEntry(), gestdown.NewEntry(), hdbits.NewEntry(), jimaku.NewEntry(),
		moviesubtitles.NewEntry(), opensubtitles.NewEntry(), subdl.NewEntry(), subsource.NewEntry(),
		subsro.NewEntry(), subx.NewEntry(), tsukihime.NewEntry(animes()), tvsubtitles.NewEntry(), yifysubtitles.NewEntry(),
	}, More...)
}

const (
	// atOnce is how many requests one site gets at the same time.
	atOnce = 2
	// askedPage and everyCall are the least time between two requests to a site
	// that is read as a page, and to one that has an interface for programs.
	askedPage = 10 * time.Second
	everyCall = time.Second
	// rest is how long a site that is read as a page is left alone after it
	// said no.
	rest = time.Hour
)

// Setting is one site in the settings.
type Setting struct {
	provider.Config
	// KeyID changes with the key and says nothing about it.
	KeyID string
}

// Pace is where the pace of each site is kept, so that a restart forgets none.
type Pace interface {
	Pace(ctx context.Context, name string) (site.State, error)
	SetPace(ctx context.Context, name string, s *site.State) error
}

// Paces holds the pace of each site for as long as the app runs, whatever happens
// to the settings, so that a site never sees two.
type Paces struct {
	kept  Pace
	log   *slog.Logger
	sites map[string]*paced
	mu    sync.Mutex
}

type paced struct {
	*site.Site
	keyID string
}

// NewPaces keeps what must be remembered in kept.
func NewPaces(kept Pace, log *slog.Logger) *Paces {
	return &Paces{kept: kept, log: log, sites: map[string]*paced{}}
}

// of is the pace of e, with the key that keyID stands for.
func (p *Paces) of(ctx context.Context, e *provider.Entry, keyID string) (*site.Site, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	name := string(e.ID)
	if s := p.sites[name]; s != nil {
		if s.keyID != keyID {
			s.keyID = keyID
			s.Restart(keyID)
		}
		return s.Site, nil
	}
	state, err := p.kept.Pace(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("read the pace of %s: %w", name, err)
	}
	c := site.Config{
		Name: name, KeyID: keyID, State: state, Log: p.log, Refusals: 3, Read: reader(e), //nolint:bodyclose // the transport closes it
		Every: everyCall, AtOnce: atOnce,
		Save: func(st site.State) error { return p.kept.SetPace(context.WithoutCancel(ctx), name, &st) },
	}
	if e.Exception {
		c.Every, c.AtOnce = askedPage, 1
	}
	if e.LocksAccounts {
		c.Refusals = 1
	}
	s := &paced{site.New(c), keyID}
	p.sites[name] = s
	return s.Site, nil
}

// Site is one that is switched on.
type Site struct {
	provider.Adapter
	Entry    provider.Entry
	pace     *site.Site
	Priority int
}

// Set is the sites that are switched on. Close it when the settings change.
type Set struct{ List []Site }

// Open makes the sites of settings. robots must be the same for as long as the
// app runs, and proxy picks the way out, nil for none.
func Open(ctx context.Context, entries []provider.Entry, settings []Setting, paces *Paces, robots *provider.Robots, proxy func(*http.Request) (*url.URL, error)) (*Set, error) {
	out := &Set{}
	for i := range settings {
		s := &settings[i]
		if !s.Enabled {
			continue
		}
		at := slices.IndexFunc(entries, func(e provider.Entry) bool { return e.ID == s.ID })
		if at < 0 {
			return nil, fmt.Errorf("there is no site %q", s.ID)
		}
		one, err := open(ctx, &entries[at], s, paces, robots, proxy)
		if err != nil {
			return nil, errors.Join(err, out.Close(ctx))
		}
		out.List = append(out.List, one)
	}
	slices.SortStableFunc(out.List, func(a, b Site) int {
		if a.Priority != b.Priority {
			return a.Priority - b.Priority
		}
		return strings.Compare(string(a.Entry.ID), string(b.Entry.ID))
	})
	return out, nil
}

func open(ctx context.Context, e *provider.Entry, s *Setting, paces *Paces, robots *provider.Robots, proxy func(*http.Request) (*url.URL, error)) (Site, error) {
	pace, err := paces.of(ctx, e, s.KeyID)
	if err != nil {
		return Site{}, err
	}
	a, err := provider.Build(*e, s.Config, robots, proxy, pace.Wrap)
	if err != nil {
		return Site{}, err
	}
	return Site{Adapter: a, Entry: *e, Priority: s.Priority, pace: pace}, nil
}

// said is how much of an answer is looked at for a refusal: those are short.
const said = 64 << 10

// reader is how the answers of e are read.
func reader(e *provider.Entry) func(*http.Response) site.Answer {
	key := slices.ContainsFunc(e.Schema.Fields, func(f formschema.Field) bool { return f.Kind == formschema.Secret })
	return func(r *http.Response) site.Answer {
		a := site.Read(r)
		if own := ownWords(e, r, a); own.Kind != site.Other {
			return own
		}
		switch {
		case e.Exception && (r.StatusCode == http.StatusForbidden || r.StatusCode == http.StatusTooManyRequests || r.StatusCode == http.StatusServiceUnavailable):
			return site.Answer{Kind: site.TooMany, Wait: max(a.Wait, rest)}
		case key && r.StatusCode == http.StatusForbidden && a.Kind == site.Other:
			return site.Answer{Kind: site.Refused}
		case !key && a.Kind == site.Refused: // it has none to refuse
			return site.Answer{Kind: site.Other}
		}
		return a
	}
}

// ownWords is what an answer says in the way of e alone, Other if that is nothing.
func ownWords(e *provider.Entry, r *http.Response, a site.Answer) site.Answer {
	var says error
	switch {
	case r.StatusCode >= 400 && e.Quirk != nil:
		says = e.Quirk(r, site.Peek(r, 4<<10))
	case a.Kind == site.Good && e.Says != nil:
		if body := bytes.TrimSpace(site.Peek(r, said)); bytes.HasPrefix(body, []byte("{")) {
			says = e.Says(body)
		}
	}
	f, ok := errors.AsType[*provider.Failure](says)
	switch {
	case ok && f.Kind == provider.Auth:
		return site.Answer{Kind: site.Refused}
	case ok && f.Kind == provider.RateLimited:
		return site.Answer{Kind: site.TooMany, Wait: max(a.Wait, f.RetryAfter)}
	}
	return site.Answer{}
}

// State is how the site is doing.
func (s *Site) State() site.State { return s.pace.State() }

// Restart lets a stopped site go on with the same key, because a person wants it.
func (s *Site) Restart() { s.pace.Restart(s.pace.State().KeyID) }

// Close ends what the sites still do.
func (s *Set) Close(ctx context.Context) error {
	var errs []error
	for i := range s.List {
		if c, ok := s.List[i].Adapter.(provider.Closer); ok {
			errs = append(errs, c.Close(ctx))
		}
	}
	return errors.Join(errs...)
}
