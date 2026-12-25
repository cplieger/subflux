package app

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/cplieger/go/textsafe"
	"github.com/cplieger/subflux/internal/errtext"
)

// component is one long-running part of the process, named for the cause it
// becomes when it returns. A producer's stop, when set, ends what its
// context's cancellation does not (HTTP shutdown); the drain calls it, then
// waits for that producer's return with no deadline of its own, so the stop
// bounds its producer. A sink's outstanding, when set, names what its run
// is still waiting for; a drain overrun reports it.
type component struct {
	run         func(ctx context.Context) error
	stop        func(ctx context.Context) error
	outstanding func() []string
	name        string
}

// supervision is what supervise runs and drains. closeProviders,
// closeStore and secrets may be nil; secrets lists every configured secret,
// redacted from what a sink's outstanding names.
type supervision struct {
	beginDrain       func()
	shutdownSettings func(ctx context.Context) error
	closeProviders   func(ctx context.Context) error
	closeStore       func() error
	secrets          func() []string
	producers, sinks []component
	drainBudget      time.Duration
	httpGrace        time.Duration
}

type exit struct {
	err  error
	name string
	live bool
}

// supervise returns at the first of: ctx ends (nil), or a component returns
// while its phase is live, the cause even when nil ("<name> exited"). Each
// cause runs one drain: beginDrain; within httpGrace the producers cancelled,
// stopped (each stop bounding its own) and awaited, then the settings shut
// down; then the sinks cancelled and awaited, and the providers closed,
// until drainBudget. An overrun or a drain-time error joins the cause and
// leaves the store open for a request or job still on it.
func supervise(ctx context.Context, sv *supervision) error {
	// Only the drain stops a component, so beginDrain precedes every stop.
	prodCtx, cancelProducers := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelProducers()
	sinkCtx, cancelSinks := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelSinks()
	exits := make(chan exit, len(sv.producers)+len(sv.sinks))
	producers := start(prodCtx, sv.producers, exits)
	sinks := start(sinkCtx, sv.sinks, exits)

	var cause error
	select {
	case <-ctx.Done():
	case e := <-exits:
		cause = e.err
		slog.Error("a component stopped; shutting down", "component", e.name, "error", errtext.Line(e.err), "error_type", errtext.Type(e.err))
	}

	deadline := time.Now().Add(sv.drainBudget)
	sv.beginDrain()
	cancelProducers()
	drainErrs := sv.phaseOne(producers)
	cancelSinks()
	phase2, cancel2 := context.WithDeadline(context.Background(), deadline)
	defer cancel2()
	if !awaitAll(phase2, sinks) {
		if held := stillRunning(sv.sinks, sinks, sv.secrets); len(held) > 0 {
			drainErrs = append(drainErrs, errtext.Errorf("the sinks overran the drain budget: %s", errtext.Own(strings.Join(held, "; "))))
		}
	}
	if sv.closeProviders != nil {
		if err := sv.closeProviders(phase2); err != nil {
			drainErrs = append(drainErrs, errtext.Errorf("the providers' goroutines overran the drain budget: %w", err))
		}
	}
	for len(exits) > 0 {
		drainErrs = appendDrainErr(drainErrs, <-exits)
	}
	if len(drainErrs) > 0 {
		err := errors.Join(drainErrs...)
		slog.Error("the drain did not finish cleanly; leaving the store open", "error", errtext.Line(err), "error_type", errtext.Type(err))
		return errors.Join(cause, err)
	}
	if sv.closeStore != nil {
		if err := sv.closeStore(); err != nil {
			return errors.Join(cause, errtext.Errorf("could not close the store: %w", err))
		}
	}
	return cause
}

func (sv *supervision) phaseOne(producers []<-chan struct{}) []error {
	ctx, cancel := context.WithTimeout(context.Background(), sv.httpGrace)
	defer cancel()
	var errs []error
	for i, c := range sv.producers {
		if c.stop == nil {
			continue
		}
		if err := c.stop(ctx); err != nil {
			errs = append(errs, errtext.Errorf("the %s component did not stop cleanly: %w", errtext.Own(c.name), err))
		}
		<-producers[i]
	}
	if !awaitAll(ctx, producers) {
		errs = append(errs, errtext.New("the producers overran the HTTP grace"))
	}
	if err := sv.shutdownSettings(ctx); err != nil {
		errs = append(errs, errtext.Errorf("a settings save overran the HTTP grace: %w", err))
	}
	return errs
}

// appendDrainErr keeps the error of a component that returned after the
// first cause; a return at its context's cancellation is a clean stop.
func appendDrainErr(errs []error, e exit) []error {
	if e.err == nil || (!e.live && errors.Is(e.err, context.Canceled)) {
		return errs
	}
	return append(errs, e.err)
}

// start runs each component on ctx, reporting its return on exits, and
// returns one channel per component, closed once its exit is on exits.
func start(ctx context.Context, cs []component, exits chan<- exit) []<-chan struct{} {
	done := make([]<-chan struct{}, len(cs))
	for i, c := range cs {
		returned := make(chan struct{})
		done[i] = returned
		go func() {
			defer close(returned)
			err := c.run(ctx)
			live := ctx.Err() == nil
			switch {
			case err == nil && live:
				err = errtext.Errorf("the %s component exited", errtext.Own(c.name))
			case err != nil:
				err = errtext.Errorf("the %s component failed: %w", errtext.Own(c.name), err)
			}
			exits <- exit{name: c.name, err: err, live: live}
		}()
	}
	return done
}

// stillRunning names each of cs whose done channel is open, with what its
// outstanding lists with every secret redacted, since what a sink waits on
// can be text a server supplied.
func stillRunning(cs []component, done []<-chan struct{}, secrets func() []string) []string {
	held := make([]string, 0, len(cs))
	for i, c := range cs {
		select {
		case <-done[i]:
			continue
		default:
		}
		h := c.name
		if c.outstanding != nil {
			if on := c.outstanding(); len(on) > 0 {
				h += " (on " + redact(strings.Join(on, ", "), secrets) + ")"
			}
		}
		held = append(held, h)
	}
	return held
}

// redact is s with every secret replaced. s is not cut here: errtext.Line
// cuts the sentence it joins.
func redact(s string, secrets func() []string) string {
	if secrets == nil {
		return s
	}
	t, _ := textsafe.RedactSingleLineCapped(s, math.MaxInt, "…", secrets()...)
	return t
}

func awaitAll(ctx context.Context, done []<-chan struct{}) bool {
	for _, d := range done {
		if !await(ctx, d) {
			return false
		}
	}
	return true
}

func await(ctx context.Context, done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	case <-ctx.Done():
		select {
		case <-done:
			return true
		default:
			return false
		}
	}
}
