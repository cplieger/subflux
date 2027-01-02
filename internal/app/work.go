package app

import (
	"context"
	"log/slog"
	"time"

	"github.com/cplieger/go/measure/v3"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/embedded"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/keygate"
	"github.com/cplieger/subflux/internal/mediarefresh"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/posters"
	"github.com/cplieger/subflux/internal/providercalls"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/syncsched"
)

// work is what reads the library, searches, times and writes subtitles.
type work struct {
	refresher *mediarefresh.Refresher
	told      *mediarefresh.Servers
	posters   *posters.Posters
	live      *liveSources
	aligner   *syncsched.Aligner
	funnel    *providercalls.Funnel
	sources   *mediaSources
	servers   *mediaServers
	engine    *engines
	searched  chan struct{} // holds one after the line of searches has changed
}

// newWork builds it over p's library and first's sources; the first enforce
// brings the media servers and the sites. h is the hasher of the sites'
// credentials.
func newWork(p *process, st *status.Store, h *accounts.Hasher, deps mediasource.Deps, first *stored) (*work, error) {
	store, log := p.stores.library, slog.Default()
	deps.Keys = keygate.New(&keyStore{store, h}, log)
	w := &work{searched: make(chan struct{}, 1), refresher: mediarefresh.New(mediarefresh.Deps{Store: store, Logger: log}), funnel: providercalls.NewFunnel(store, h, st, p.proxy)}
	w.live = newLiveSources(w.refresher, mediawrite.Deps{Store: store, Alerts: st, Policy: store.Policy, Logger: log, StateDir: deps.StateDir})
	var err error
	if w.posters, err = posters.Open(p.posters, w.live.load); err != nil {
		return nil, err
	}
	prober := embedded.New(store)
	w.aligner = syncsched.New(syncsched.Deps{Store: store, Writer: w.live.writer, Prober: prober, Status: st, Policy: store.Policy, Logger: log})
	tvdb := newTVDB(deps, store)
	orders := p.orders
	if orders == nil {
		orders = catalogues(tvdb, deps, store)
	}
	w.sources, err = newMediaSources(&mediaSources{catalogues: orders, store: store, log: log, live: w.live, alerts: st, deps: deps}, first)
	if err != nil {
		return nil, err
	}
	w.servers = &mediaServers{alerts: st, live: w.live, deps: deps}
	w.told = mediarefresh.NewServers(store, log, func() mediarefresh.MediaServers {
		if set := w.servers.set.Load(); set != nil {
			return set
		}
		return nil
	})
	w.servers.other = w.told.Look
	w.engine = &engines{sites: p.providers.Entries, queueAll: p.stores.library.EnqueueAll, deps: search.Deps{
		Store: store, Funnel: w.funnel, Writer: w.live.writer, Prober: prober, Aligner: w.aligner, Evidence: tvdb, Status: st, Logger: log, Moved: w.tellSearched,
	}}
	return w, nil
}

// tellSearched says that the line of searches has changed.
func (w *work) tellSearched() {
	select {
	case w.searched <- struct{}{}:
	default:
	}
}

// collectors are the metrics of all of it.
func (w *work) collectors() []measure.Metric {
	out := w.sources.scan.Collectors()
	out = append(out, w.funnel.Collectors()...)
	return append(out, w.aligner.Collectors()...)
}

// scan reads the sources until ctx ends, then closes them.
func (w *work) scan(ctx context.Context) error {
	defer func() { w.live.load().Close() }()
	return w.sources.scan.Run(ctx)
}

// keepPosters closes them once ctx ends.
func (w *work) keepPosters(ctx context.Context) error {
	<-ctx.Done()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
	defer cancel()
	return w.posters.Close(ctx)
}

// resumeEvery is how often a sync of many files that was cut off is gone on
// with, once the folders it needs are there.
const resumeEvery = time.Minute

func (w *work) resume(ctx context.Context) error {
	t := time.NewTicker(resumeEvery)
	defer t.Stop()
	for {
		if _, known := w.live.MediaRoots(ctx); known {
			if err := w.aligner.Resume(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("sync.job.waiting", "detail", "a sync cannot go on yet", "error", errtext.Line(err), "", errtext.Detail(err))
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}
