package app

import (
	"context"
	"log/slog"
	"time"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/subflux/internal/errtext"
)

// part is a piece of subflux that somebody relies on without looking at it.
type part struct {
	late   func() bool
	id     string // for the log
	reason string // for /healthz, which answers with no sign-in
}

// partsTick is how often the parts are looked at. One that is late three times in a row
// has stopped.
var partsTick = time.Minute

// parts says which part of subflux has stopped while the others go on.
type parts struct {
	loops *health.Loops
	of    []part
	beats []*health.Loop
	tick  time.Duration
}

func newParts(of ...part) (*parts, error) {
	loops, err := health.NewLoops(health.NewStatus(), health.LoopsOptions{Logger: slog.Default()})
	if err != nil {
		return nil, errtext.Errorf("could not set up the watch over subflux's parts: %w", err)
	}
	specs := make([]health.LoopSpec, len(of))
	for i := range of {
		specs[i] = health.LoopSpec{ID: of[i].id, Lease: health.Lease{Interval: partsTick, Cycles: 3}}
	}
	beats, err := loops.AddAll(specs...)
	if err != nil {
		return nil, errtext.Errorf("could not watch subflux's parts: %w", err)
	}
	// A part that has not begun yet has not hung.
	for _, b := range beats {
		b.Beat()
	}
	return &parts{loops: loops, of: of, beats: beats, tick: partsTick}, nil
}

// checks are one for each part.
func (p *parts) checks() []health.Check {
	out := make([]health.Check, len(p.of))
	for i := range p.of {
		out[i] = health.Check{Signal: p.beats[i], Reason: p.of[i].reason}
	}
	return out
}

// run looks at each part by itself: one that does not even answer makes no other late,
// and is not waited for at the end.
func (p *parts) run(ctx context.Context) error {
	for i := range p.of {
		go p.watch(ctx, i)
	}
	return p.loops.Run(ctx)
}

func (p *parts) watch(ctx context.Context, i int) {
	tick := time.NewTicker(p.tick)
	defer tick.Stop()
	for {
		if !p.of[i].late() {
			p.beats[i].Beat()
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
