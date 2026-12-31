// Package mediarefresh tells the sources and the media servers that subtitle
// files changed. It hears of every write from statedb: one sink per source
// rescans the roots it owns, and [Servers] asks each media server to look at the
// video. A write never waits for one, and an outage delays it without losing it.
package mediarefresh

import (
	"context"
	"log/slog"
	"slices"
	"sync"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/statedb"
)

// feed is mediarefresh's subset of *statedb.Store.
type feed interface {
	OnWritten(do func(roots []media.RootKey, videos []string)) (stop func())
	RootTargets(ctx context.Context, root media.RootKey) ([]statedb.RootTarget, error)
}

// sources is mediarefresh's subset of *mediasource.Set; Probe tells an
// outage from a root's own failure after a transient Rescan error, and
// Subscribe wakes a sink holding roots for its source's first good probe.
type sources interface {
	Sources() []media.SourceID
	Snapshot(media.SourceID) (mediasource.Snapshot, error)
	Subscribe() (<-chan media.SourceID, func())
	Rescan(context.Context, media.SourceID, mediasource.NativeRef) error
	Probe(context.Context, media.SourceID) (mediasource.Snapshot, error)
}

var _ sources = (*mediasource.Set)(nil)

// Deps are what a Refresher reads; a nil Logger is slog.Default().
type Deps struct {
	Store  feed
	Logger *slog.Logger
}

// Refresher runs one sink per configured source, whatever its snapshot
// says, from the first ReloadSources on. Run it once; ReloadSources may
// come before or during it.
type Refresher struct {
	store feed
	log   *slog.Logger
	// wake is signalled by each ReloadSources; wakes coalesce, since Run
	// starts every sink not yet started.
	wake  chan struct{}
	stop  func() // ends the store's calls
	sinks map[media.SourceID]*sink
	mu    sync.Mutex
}

// New is a Refresher over d with no sources. It hears of every write from now
// until Run returns.
func New(d Deps) *Refresher {
	log := d.Logger
	if log == nil {
		log = slog.Default()
	}
	r := &Refresher{store: d.Store, log: log, wake: make(chan struct{}, 1), sinks: map[media.SourceID]*sink{}}
	r.stop = d.Store.OnWritten(r.written)
	return r
}

func (r *Refresher) written(roots []media.RootKey, _ []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range r.sinks {
		s.add(roots)
	}
}

// Run owns the sinks until ctx ends, then waits for each to return; it
// returns nil.
func (r *Refresher) Run(ctx context.Context) error {
	defer r.stop()
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-r.wake:
			r.startSinks(ctx, &wg)
		}
	}
}

// ReloadSources hands the sinks src, the latest call winning. The sink of a
// source src no longer lists, or that restart names because its scope
// changed, is cancelled and has returned before ReloadSources does, its
// roots dropped. Each source left without a sink gets one, which hears of the
// writes from here on. Every other sink calls src from its next call, keeping
// its roots and retry state.
func (r *Refresher) ReloadSources(src sources, restart []media.SourceID) {
	ids := src.Sources()
	var stopped []*sink
	r.mu.Lock()
	for id, s := range r.sinks {
		if slices.Contains(ids, id) && !slices.Contains(restart, id) {
			s.use(src)
			continue
		}
		if s.cancel != nil {
			s.cancel()
		}
		stopped = append(stopped, s)
		delete(r.sinks, id)
	}
	for _, id := range ids {
		if _, ok := r.sinks[id]; !ok {
			r.sinks[id] = newSink(r.store, r.log.With("source_id", id), id, src)
		}
	}
	r.mu.Unlock()
	for _, s := range stopped {
		if s.done != nil {
			<-s.done
		}
	}
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// startSinks starts every sink not started yet.
func (r *Refresher) startSinks(ctx context.Context, wg *sync.WaitGroup) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range r.sinks {
		if s.done != nil {
			continue
		}
		sctx, cancel := context.WithCancel(ctx)
		s.cancel, s.done = cancel, make(chan struct{})
		done := s.done
		wg.Go(func() {
			defer close(done)
			s.run(sctx)
		})
	}
}
