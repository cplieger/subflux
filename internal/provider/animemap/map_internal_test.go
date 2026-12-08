package animemap

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/provider"
)

// holdRefresh makes every refresh wait for its end, then take wind to
// return, counting the attempts begun and returned.
func holdRefresh(t *testing.T, wind time.Duration) (begun, returned *atomic.Int32) {
	begun, returned = new(atomic.Int32), new(atomic.Int32)
	prev := attemptFn
	attemptFn = func(ctx context.Context, _ provider.Client, _ string, _ func(string) error) outcome {
		begun.Add(1)
		<-ctx.Done()
		time.Sleep(wind)
		returned.Add(1)
		return outcome{err: ctx.Err()}
	}
	t.Cleanup(func() { attemptFn = prev })
	return begun, returned
}

// TestCloseJoinsRefresh: Close ends the refresh in flight and returns only
// once its goroutine has, the ended attempt reports nothing, and an Index
// call after Close starts none.
func TestCloseJoinsRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		begun, returned := holdRefresh(t, time.Second)
		m := New()
		var reports atomic.Int32
		m.Report("animetosho", func(string, bool) { reports.Add(1) })
		var wg sync.WaitGroup
		wg.Go(func() { m.Index(t.Context(), provider.Client{}) })
		synctest.Wait()
		if begun.Load() != 1 {
			t.Fatalf("%d refreshes begun, want 1", begun.Load())
		}
		start := time.Now()
		if err := m.Close(t.Context()); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if took := time.Since(start); returned.Load() != 1 || took != time.Second {
			t.Errorf("Close returned after %v with %d refreshes returned; want after the refresh's 1s wind-down", took, returned.Load())
		}
		wg.Wait()
		if n := reports.Load(); n != 1 {
			t.Errorf("%d reports, want only Report's own: the ended attempt reports nothing", n)
		}
		if x := m.Index(t.Context(), provider.Client{}); x != nil || begun.Load() != 1 {
			t.Errorf("Index after Close: %v, %d refreshes begun; want the held nil index and none begun", x, begun.Load())
		}
		if err := m.Close(t.Context()); err != nil {
			t.Errorf("a second Close: %v", err)
		}
	})
}

// TestFinishEndsFlight: finish closes the flight it clears before it returns,
// so a Close that finds no flight has no refresh goroutine left to wait for.
func TestFinishEndsFlight(t *testing.T) {
	for name, closed := range map[string]bool{"open": false, "closed": true} {
		t.Run(name, func(t *testing.T) {
			m := New()
			done := make(chan struct{})
			m.flight, m.cancel, m.closed = done, func() {}, closed
			m.finish(&outcome{})
			select {
			case <-done:
			default:
				t.Error("finish cleared the flight and left it open")
			}
		})
	}
}

// TestCloseIdle: Close with no refresh in flight returns at once.
func TestCloseIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		if err := New().Close(t.Context()); err != nil || time.Since(start) != 0 {
			t.Errorf("Close: %v after %v, want nil at once", err, time.Since(start))
		}
	})
}

// TestCloseBoundedByContext: a refresh slower to wind down than Close's
// context keeps Close waiting only until that context ends.
func TestCloseBoundedByContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		holdRefresh(t, time.Minute)
		m := New()
		var wg sync.WaitGroup
		wg.Go(func() { m.Index(t.Context(), provider.Client{}) })
		synctest.Wait()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := m.Close(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Close: %v, want its context's DeadlineExceeded", err)
		}
		wg.Wait()
		time.Sleep(time.Minute)
	})
}

// TestRefreshPanicFailsTheAttempt: a panic in an attempt ends that attempt
// as a failed one, its flight closed and its cause the panic's type, and
// no log line or alert holds the panic's value.
func TestRefreshPanicFailsTheAttempt(t *testing.T) {
	const marker = "MARKERa1b2c3d4"
	var logs bytes.Buffer
	prevLog := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prevLog) })
	prev := attemptFn
	attemptFn = func(context.Context, provider.Client, string, func(string) error) outcome {
		panic(errors.New("GET https://release-assets.githubusercontent.com/?sig=" + marker))
	}
	t.Cleanup(func() { attemptFn = prev })
	m := New()
	var text string
	var active bool
	m.Report("animetosho", func(s string, a bool) { text, active = s, a })
	if x := m.Index(t.Context(), provider.Client{}); x != nil {
		t.Fatalf("Index = %v, want no index", x)
	}
	m.mu.Lock()
	flight := m.flight
	m.mu.Unlock()
	if flight != nil {
		t.Error("the panicked attempt left its flight open")
	}
	if want := "animetosho's anime map could not be downloaded: panicked: *errors.errorString"; !active || text != want {
		t.Errorf("alert = %q, %v; want %q, active", text, active, want)
	}
	if !strings.Contains(logs.String(), "panic_type=*errors.errorString") {
		t.Errorf("logs %q, want the panic's type", logs.String())
	}
	if strings.Contains(logs.String(), marker) || strings.Contains(text, marker) {
		t.Errorf("logs %q or alert %q hold the panic value", logs.String(), text)
	}
}
