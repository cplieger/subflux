package app

import (
	"context"
	"slices"
	"sync/atomic"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/status"
)

// engines runs one search engine at a time, the one of the settings in force.
type engines struct {
	deps search.Deps
	// queueAll has the whole library searched, each site asked as often as ever, and due is
	// that the settings in force need it.
	queueAll func(context.Context) error
	due      bool
	sites    []provider.Entry
	live     atomic.Pointer[search.Engine]
	// end stops the live engine and waits for it.
	end func()
	now *settings.Values
	// lacking are the sites whose condition is that they lack their login.
	lacking []string
}

// apply starts an engine over v when it differs from the live one's, after that
// one has ended: two would search the same files. On an error none runs.
func (g *engines) apply(ctx context.Context, v *settings.Values) error {
	if g.now != nil && sameSearch(g.now, v) {
		return nil
	}
	g.due = g.due || g.now != nil && g.asksMore(g.now, v)
	g.stop()
	if g.due {
		if err := g.queueAll(ctx); err != nil {
			return err
		}
		g.due = false
	}
	g.report(v.Sites)
	e, err := search.New(g.deps, g.sites, v.Sites, v.Languages, v.Search, v.Timing)
	if err != nil {
		return err
	}
	if v.Paused {
		e.Pause()
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_ = e.Drain(ctx) // ctx's own end
	}()
	g.end = func() { cancel(); <-ended }
	g.live.Store(e)
	g.now = v
	return nil
}

// late reports whether the live engine hangs.
func (g *engines) late() bool {
	e := g.live.Load()
	return e != nil && e.Late()
}

// stop ends the live engine.
func (g *engines) stop() {
	if g.end != nil {
		g.end()
	}
	g.end, g.now = nil, nil
}

// report makes the sites that are on the ones whose conditions count, and raises
// it for each that lacks what it needs to sign in.
func (g *engines) report(sites []provider.Config) {
	var on, lacking []string
	for i := range sites {
		c := &sites[i]
		if !c.Enabled {
			continue
		}
		on = append(on, string(c.ID))
		if !g.complete(c) {
			lacking = append(lacking, string(c.ID))
		}
	}
	g.deps.Status.Configure(status.SubjectProvider, on)
	var facts health.Facts
	facts.SetText(status.FactReason, status.ReasonIncomplete)
	for _, id := range lacking {
		g.deps.Status.Report(status.CodeProvider, id, true, facts)
	}
	for _, id := range g.lacking {
		if !slices.Contains(lacking, id) {
			g.deps.Status.Report(status.CodeProvider, id, false, nil)
		}
	}
	g.lacking = lacking
}

// asksMore reports whether v can use a site that was off or set otherwise, or wants other
// languages, so that videos which were through with the search can get something now.
func (g *engines) asksMore(was, v *settings.Values) bool {
	return was.Languages.Digest() != v.Languages.Digest() || slices.ContainsFunc(v.Sites, func(c provider.Config) bool {
		return c.Enabled && g.complete(&c) && !slices.ContainsFunc(was.Sites, func(o provider.Config) bool { return o.Equal(&c) })
	})
}

// complete reports whether c has the login its site asks for.
func (g *engines) complete(c *provider.Config) bool {
	j := slices.IndexFunc(g.sites, func(e provider.Entry) bool { return e.ID == c.ID })
	return g.sites[j].Complete(&c.Account)
}

func sameSearch(a, b *settings.Values) bool {
	return a.Paused == b.Paused && a.Languages.Digest() == b.Languages.Digest() && a.Timing == b.Timing && a.Search.Equal(&b.Search) &&
		slices.EqualFunc(a.Sites, b.Sites, func(x, y provider.Config) bool { return x.Equal(&y) })
}
