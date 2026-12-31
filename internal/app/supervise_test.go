package app

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"testing/synctest"

	"github.com/cplieger/go/core/lifecycle"
	"github.com/cplieger/go/core/slogx/capture"
	"github.com/cplieger/subflux/internal/errtext"
)

// TestSupervision: the log and Run's error name the part that ended subflux, and the one
// that a stop waited for too long, with what it waits for and no secret. Under a late one
// nothing is closed.
func TestSupervision(t *testing.T) {
	works := func(ctx context.Context) error { <-ctx.Done(); return nil }
	for name, c := range map[string]struct {
		run    func(context.Context) error
		says   string
		line   string
		closed bool
	}{
		"fails":   {run: func(context.Context) error { return errtext.New("the disk is gone") }, says: "the writer component failed: the disk is gone", line: "app.component.stopped", closed: true},
		"exits":   {run: func(context.Context) error { return nil }, says: "the writer component exited", line: "app.component.stopped", closed: true},
		"hangs":   {run: func(context.Context) error { select {} }, says: "the stop took too long for: writer (on /media/[redacted])", line: "app.drain.failed"},
		"is told": {run: works, closed: true},
		"fails when told": {run: func(ctx context.Context) error {
			<-ctx.Done()
			return errtext.New("the last record is lost")
		}, says: "the writer component failed: the last record is lost", line: "app.drain.failed", closed: true},
	} {
		t.Run(name, func(t *testing.T) {
			logger, logs := capture.New()
			prev := slog.Default()
			slog.SetDefault(logger)
			defer slog.SetDefault(prev)
			synctest.Test(t, func(t *testing.T) {
				if name == "hangs" {
					hold := make(chan struct{})
					c.run = func(context.Context) error { <-hold; return nil }
					defer func() { close(hold); synctest.Wait() }()
				}
				var closed, drained bool
				s := &supervision{
					parts:   []lifecycle.Part{{Name: "ports", Run: works}, {Name: "writer", Run: c.run, Last: true}},
					close:   func(context.Context) error { closed = true; return nil },
					waits:   func() []string { return []string{"/media/a-secret"} },
					secrets: func() []string { return []string{"a-secret"} },
				}
				ctx, cancel := context.WithCancel(t.Context())
				if c.line != "app.component.stopped" {
					cancel()
				}
				err := s.run(ctx, func() { drained = true })
				cancel()
				if got := errtext.Line(err); got != c.says || closed != c.closed || !drained {
					t.Errorf("run = %q, closed %v, drained %v; want %q, closed %v", got, closed, drained, c.says, c.closed)
				}
				if errors.Is(err, context.Canceled) {
					t.Errorf("run = %v, which is the end that was asked for", err)
				}
			})
			if want := min(len(c.line), 1); logs.CountLevel(slog.LevelError, c.line) != want {
				t.Errorf("the log has %q, want %d errors %q", logs.Messages(), want, c.line)
			}
		})
	}
}
