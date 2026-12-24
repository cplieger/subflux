package app

import (
	"context"
	"log/slog"
	"slices"

	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/embedded"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/obs"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/providercalls"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/syncsched"
)

// engineLoop runs the search engine of the settings in force. While
// search.enabled is off there is none: no site is asked and no subtitle
// written. A save ends the running engine, whose unfinished videos stay
// queued, and starts the one the new settings ask for.
type engineLoop struct {
	snapshot func() settings.Snapshot
	aligner  *syncsched.Aligner
	wake     chan struct{}
	deps     search.Deps
	entries  []provider.Entry
}

// newEngineLoop builds what every engine of the process shares, its series
// in m; ev reads the stored episode lists the engine checks names against.
func newEngineLoop(p *process, st *status.Store, m *obs.Metrics, w *mediawrite.Writer, h *accounts.Hasher, ev search.Evidence, snapshot func() settings.Snapshot) (*engineLoop, error) {
	log := slog.Default()
	funnel := providercalls.NewFunnel(p.store, h, st, p.proxy)
	prober := embedded.New(p.store)
	aligner := syncsched.New(syncsched.Deps{Writer: w, Prober: prober, Status: st, Policy: p.store.Policy, Logger: log})
	if err := m.Register(slices.Concat(funnel.Collectors(), aligner.Collectors(), w.Collectors())...); err != nil {
		return nil, err
	}
	return &engineLoop{
		snapshot: snapshot, aligner: aligner, wake: make(chan struct{}, 1), entries: p.providers.Entries,
		deps: search.Deps{
			Starts: search.NewStarts(), Store: p.store, Funnel: funnel, Writer: w, Prober: prober,
			Aligner: aligner, Evidence: ev, Status: st, Logger: log,
		},
	}, nil
}

// signal tells run the settings changed; it never blocks.
func (l *engineLoop) signal() {
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

func (l *engineLoop) run(ctx context.Context) error {
	for ctx.Err() == nil {
		if err := l.runOne(ctx); err != nil {
			return err
		}
	}
	return nil
}

// runOne runs the engine of the settings in force, or none, until a save or
// ctx's end. An engine that cannot be built or stops by itself is an error.
func (l *engineLoop) runOne(ctx context.Context) error {
	ectx, stop := context.WithCancel(ctx)
	defer stop()
	a, ok := l.snapshot().Active()
	if !ok || !a.Search.Enabled {
		slog.Info("automatic search is off")
		select {
		case <-ctx.Done():
		case <-l.wake:
		}
		return nil
	}
	e, err := search.New(l.deps, l.entries, a.Providers, a.Languages, a.Search, a.Timing)
	if err != nil {
		return err
	}
	slog.Info("automatic search is on", "old_videos_per_day", a.Search.OldVideosPerDay)
	go func() {
		select {
		case <-ectx.Done():
		case <-l.wake:
			stop()
		}
	}()
	if err := e.Drain(ectx); ectx.Err() == nil {
		return err
	}
	return nil
}
