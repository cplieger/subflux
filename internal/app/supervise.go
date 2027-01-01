package app

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"strings"

	"github.com/cplieger/go/core/lifecycle"
	"github.com/cplieger/go/core/textsafe"
	"github.com/cplieger/subflux/internal/errtext"
)

// supervision is everything that runs as long as subflux does, and how it ends.
type supervision struct {
	parts []lifecycle.Part
	// close runs once every part has ended.
	close func(ctx context.Context) error
	// waits says what the writer of the media folders waits for, nil without one, and
	// secrets are what no log line may show of it.
	waits, secrets func() []string
}

// run works until ctx ends or a part does, and stops the rest: drain first, then the
// parts, then those the others hand their work to. What is late is named, and the
// databases stay open under it.
func (s *supervision) run(ctx context.Context, drain func()) error {
	parts := make([]lifecycle.Part, len(s.parts))
	for i, p := range s.parts {
		parts[i] = p
		parts[i].Run = func(ctx context.Context) error {
			err := p.Run(ctx)
			if err == nil || errors.Is(err, context.Canceled) {
				return err
			}
			return errtext.Errorf("the %s component failed: %w", errtext.Own(p.Name), err)
		}
	}
	err := lifecycle.Run(ctx, lifecycle.Config{Drain: drain, Parts: parts, Close: []func(context.Context) error{s.close}, Within: drainBudget})
	var errs []error
	for _, e := range each(err) {
		switch e := e.(type) { //nolint:errorlint // each has taken the joins apart
		case *lifecycle.EndedError:
			slog.Error("app.run.failed", "detail", "a part stopped, so subflux ends", "stage", e.Part, "error", errtext.Line(e.Err), "", errtext.Detail(e.Err))
			if e.Err == nil {
				errs = append(errs, errtext.Errorf("the %s component exited", errtext.Own(e.Part)))
			} else {
				errs = append(errs, e.Err)
			}
		case *lifecycle.LateError:
			errs = append(errs, s.late(e))
		default:
			slog.Error("app.stop.failed", "detail", "something failed while subflux stopped", "error", errtext.Line(e), "", errtext.Detail(e))
			errs = append(errs, e)
		}
	}
	return errors.Join(errs...)
}

// late logs what overran the stop.
func (s *supervision) late(e *lifecycle.LateError) error {
	names := strings.Join(e.Parts, ", ")
	if s.waits != nil {
		if on := s.waits(); len(on) > 0 {
			on, _ := textsafe.SanitizeSingleLineCapped(strings.Join(on, ", "), math.MaxInt, "…", s.secrets()...)
			names += " (on " + on + ")"
		}
	}
	err := errtext.Errorf("the stop took too long for: %s", errtext.Own(names))
	slog.Error("app.stop.failed", "detail", "the stop took too long, so the databases stay open", "stage", strings.Join(e.Parts, ", "), "error", errtext.Line(err))
	return err
}

// each are the errors that err joins.
func each(err error) (out []error) {
	joined, ok := err.(interface{ Unwrap() []error }) //nolint:errorlint // the join itself
	switch {
	case err == nil:
		return nil
	case !ok:
		return []error{err}
	}
	for _, e := range joined.Unwrap() {
		out = append(out, each(e)...)
	}
	return out
}
