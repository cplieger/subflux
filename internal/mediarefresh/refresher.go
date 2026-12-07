// Package mediarefresh tells the sources that can rescan that a root's
// subtitle files changed: one sink per configured source reads statedb's
// change feed from its own cursor and rescans the roots it owns, so a write
// never waits on a source and an outage delays a rescan without losing it.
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
	Changed() <-chan struct{}
	Since(ctx context.Context, epoch [16]byte, after uint64) (statedb.Delta, error)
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

// Position is a place in statedb's change feed, a Since answer's Epoch and
// Rev. A sink started there handles every root written after it; the zero
// Position starts it at the head its first read finds.
type Position struct {
	Epoch [16]byte
	Rev   uint64
}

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
	sinks map[media.SourceID]*sink
	mu    sync.Mutex
}

// New is a Refresher over d with no sources.
func New(d Deps) *Refresher {
	log := d.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Refresher{store: d.Store, log: log, wake: make(chan struct{}, 1), sinks: map[media.SourceID]*sink{}}
}

// Run owns the sinks until ctx ends, then waits for each to return; it
// returns nil.
func (r *Refresher) Run(ctx context.Context) error {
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

// ReloadSources hands the sinks src, the latest call winning; at is the
// feed position captured before src's sources could write. The sink of a
// source src no longer lists, or that restart names because its scope
// changed, is cancelled and has returned before ReloadSources does, its
// pending roots dropped. Each source left without a sink gets one starting
// at at once Run sees the call. Every other sink calls src from its next
// call, keeping its cursor, pending roots and retry state.
func (r *Refresher) ReloadSources(src sources, at Position, restart []media.SourceID) {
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
			r.sinks[id] = newSink(r.store, r.log.With("source", id), id, src, at)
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
