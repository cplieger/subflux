package cache

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// fetch is GetOrFetch of v for key, reporting whether fn ran.
func fetch(t *testing.T, c *Cache[[]int], key string, v []int) (got []int, called bool) {
	t.Helper()
	got, err := c.GetOrFetch(t.Context(), key, func(context.Context) ([]int, error) { called = true; return v, nil })
	if err != nil {
		t.Fatal(err)
	}
	return got, called
}

func TestCacheTTLs(t *testing.T) {
	cases := []struct {
		name  string
		value []int
		ttl   time.Duration
	}{
		{name: "hit", value: []int{7}, ttl: 6 * time.Hour},
		{name: "empty", value: nil, ttl: 15 * time.Minute},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c := New(NonEmpty[int])
				fetch(t, c, "k", tc.value)
				time.Sleep(tc.ttl - time.Second)
				if _, called := fetch(t, c, "k", tc.value); called {
					t.Errorf("fetched again before %v", tc.ttl)
				}
				time.Sleep(time.Second)
				if _, called := fetch(t, c, "k", tc.value); !called {
					t.Errorf("still kept at %v", tc.ttl)
				}
			})
		})
	}
}

func TestCacheBound(t *testing.T) {
	t.Run("expired_first", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c := New(NonEmpty[int])
			for i := range maxEntries {
				v := []int{i}
				if i%2 == 0 {
					v = nil
				}
				fetch(t, c, strconv.Itoa(i), v)
			}
			time.Sleep(emptyTTL)
			fetch(t, c, "new", []int{1})
			if got, want := len(c.entries), maxEntries/2+1; got != want {
				t.Errorf("entries = %d, want %d (the expired half dropped, no hit)", got, want)
			}
			if _, called := fetch(t, c, "1", []int{1}); called {
				t.Error("a live hit went with the expired entries")
			}
		})
	})
	t.Run("least_recently_used", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c := New(NonEmpty[int])
			for i := range maxEntries {
				fetch(t, c, strconv.Itoa(i), []int{i})
			}
			fetch(t, c, "0", nil)
			fetch(t, c, "new", []int{1})
			if got := len(c.entries); got != maxEntries {
				t.Errorf("entries = %d, want %d", got, maxEntries)
			}
			if _, called := fetch(t, c, "0", []int{0}); called {
				t.Error("the just-used oldest key was dropped")
			}
			if _, called := fetch(t, c, "1", []int{1}); !called {
				t.Error("the least recently used key was kept")
			}
			if got := len(c.entries); got > maxEntries {
				t.Errorf("entries = %d, over %d", got, maxEntries)
			}
		})
	})
}

// TestGetOrFetchNilInterface: an interface-typed cache answers a nil value
// as the zero value, kept as an empty answer.
func TestGetOrFetchNilInterface(t *testing.T) {
	c := New(func(v error) bool { return v != nil })
	for range 2 {
		got, err := c.GetOrFetch(t.Context(), "k", func(context.Context) (error, error) { return nil, nil })
		if got != nil || err != nil {
			t.Errorf("GetOrFetch = %v, %v; want nil, nil", got, err)
		}
	}
}

func TestGetOrFetchCoalesces(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := New(NonEmpty[int])
		var calls atomic.Int32
		release := make(chan struct{})
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				_, _ = c.GetOrFetch(t.Context(), "k", func(context.Context) ([]int, error) {
					calls.Add(1)
					<-release
					return []int{1}, nil
				})
			})
		}
		synctest.Wait()
		close(release)
		wg.Wait()
		if n := calls.Load(); n != 1 {
			t.Errorf("fn ran %d times, want 1", n)
		}
	})
}

// outcome is what one GetOrFetch caller observed; raised is what it
// recovered, and panicked and stack the type and stack of a re-raised fetch
// panic.
type outcome struct {
	raised   any
	panicked any
	err      error
	got      []int
	stack    string
}

func callRecovering(ctx context.Context, c *Cache[[]int], fn func(context.Context) ([]int, error)) (o outcome) {
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		o.raised, o.panicked = r, r
		if p, ok := r.(*panicError); ok {
			o.panicked, o.stack = p.attr("panic_type"), p.attr("stack")
		}
	}()
	o.got, o.err = c.GetOrFetch(ctx, "k", fn)
	return o
}

func (o outcome) String() string {
	return fmt.Sprintf("{panicked %v (stack %d bytes), err %v, got %v}", o.panicked, len(o.stack), o.err, o.got)
}

func (o outcome) matches(want outcome) bool {
	if want.panicked != nil {
		return o.panicked == want.panicked && strings.Contains(o.stack, "TestFlightLifecycle") && o.err == nil
	}
	return o.panicked == nil && errors.Is(o.err, want.err) && slices.Equal(o.got, want.got)
}

// lockedBuffer is a log sink the fetch goroutine writes while the test reads.
type lockedBuffer struct {
	buf bytes.Buffer
	mu  sync.Mutex
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestFlightLifecycle: two callers share one fetch, the first optionally
// leaving before it ends, or both leaving before an fn that ignores its
// context panics. Each caller sees the fetch's end its own way, a panic no
// caller saw is logged, no flight stays listed, and a later call fetches
// again unless a value was kept.
func TestFlightLifecycle(t *testing.T) {
	boom := errors.New("boom")
	const panicValue, panicType = "fetch failed", "string"
	succeed := func(context.Context) ([]int, error) { return []int{1}, nil }
	panics := func(context.Context) ([]int, error) { panic(panicValue) }
	cases := []struct {
		name          string
		fn            func(context.Context) ([]int, error)
		first, second outcome
		cancelFirst   bool
		allLeave      bool
		kept          bool
	}{
		{name: "success", fn: succeed, first: outcome{got: []int{1}}, second: outcome{got: []int{1}}, kept: true},
		{
			name:  "error",
			fn:    func(context.Context) ([]int, error) { return nil, boom },
			first: outcome{err: boom}, second: outcome{err: boom},
		},
		{name: "panic", fn: panics, first: outcome{panicked: panicType}, second: outcome{panicked: panicType}},
		{
			name:  "goexit",
			fn:    func(context.Context) ([]int, error) { runtime.Goexit(); return nil, nil },
			first: outcome{err: errFetchExited}, second: outcome{err: errFetchExited},
		},
		{
			name: "cancel_while_another_waits", fn: succeed, cancelFirst: true,
			first: outcome{err: context.Canceled}, second: outcome{got: []int{1}}, kept: true,
		},
		{
			name: "cancel_before_a_panic", fn: panics, cancelFirst: true,
			first: outcome{err: context.Canceled}, second: outcome{panicked: panicType},
		},
		{
			name: "every_caller_left_before_a_panic", fn: panics, allLeave: true,
			first: outcome{err: context.Canceled}, second: outcome{err: context.Canceled},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logs := &lockedBuffer{}
			prev := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
			t.Cleanup(func() { slog.SetDefault(prev) })
			synctest.Test(t, func(t *testing.T) {
				c := New(NonEmpty[int])
				release := make(chan struct{})
				var runs atomic.Int32
				fn := func(ctx context.Context) ([]int, error) {
					runs.Add(1)
					if tc.allLeave {
						<-release
						return tc.fn(ctx)
					}
					select {
					case <-release:
						return tc.fn(ctx)
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				firstCtx, cancel := context.WithCancel(t.Context())
				defer cancel()
				secondCtx, cancelSecond := context.WithCancel(t.Context())
				defer cancelSecond()
				var first, second outcome
				var wg sync.WaitGroup
				wg.Go(func() { first = callRecovering(firstCtx, c, fn) })
				synctest.Wait()
				wg.Go(func() { second = callRecovering(secondCtx, c, fn) })
				synctest.Wait()
				if tc.allLeave {
					cancel()
					cancelSecond()
					wg.Wait()
				}
				if tc.cancelFirst {
					cancel()
					synctest.Wait()
					if !first.matches(tc.first) {
						t.Errorf("first caller before the fetch ended = %v; want %v", first, tc.first)
					}
				}
				close(release)
				wg.Wait()
				synctest.Wait()
				logged := logs.String()
				if got := strings.Contains(logged, "cache: a fetch panicked after every caller left"); got != tc.allLeave {
					t.Errorf("unseen-panic log line written = %v; want %v (log %q)", got, tc.allLeave, logged)
				}
				if tc.allLeave && (!strings.Contains(logged, "panic_type=string") || !strings.Contains(logged, "TestFlightLifecycle")) {
					t.Errorf("unseen-panic log = %q; want the panic's type and the fetch's stack", logged)
				}
				if !first.matches(tc.first) {
					t.Errorf("first caller = %v; want %v", first, tc.first)
				}
				if !second.matches(tc.second) {
					t.Errorf("second caller = %v; want %v", second, tc.second)
				}
				if n := runs.Load(); n != 1 {
					t.Errorf("fn ran %d times, want 1", n)
				}
				if n := len(c.flights); n != 0 {
					t.Errorf("%d flights still listed after the fetch ended", n)
				}
				if _, called := fetch(t, c, "k", []int{2}); called == tc.kept {
					t.Errorf("a later call fetched again = %v; want %v", called, !tc.kept)
				}
			})
		})
	}
}

// TestCallerTakesEndedFetch: a caller whose ctx ends as the fetch finishes
// takes the fetch's result, since finish counted it as still waiting. Both
// select arms are ready, so the rounds cover the ctx arm.
func TestCallerTakesEndedFetch(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for range 64 {
		c := New(NonEmpty[int])
		f := &flight[[]int]{done: make(chan struct{}), cancel: func() {}, value: []int{3}}
		close(f.done)
		c.flights["k"] = f
		got, err := c.GetOrFetch(ctx, "k", func(context.Context) ([]int, error) { return nil, nil })
		if err != nil || !slices.Equal(got, []int{3}) {
			t.Fatalf("GetOrFetch on an ended fetch = %v, %v; want [3], nil", got, err)
		}
	}
}

// TestGetOrFetchLastCallerEndsFetch: the fetch's context ends once its only
// caller has left, and a call after that starts a fetch of its own rather
// than joining the ending one.
func TestGetOrFetchLastCallerEndsFetch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := New(NonEmpty[int])
		release := make(chan struct{})
		var sawEnd atomic.Bool
		ctx, cancel := context.WithCancel(t.Context())
		var first error
		var wg sync.WaitGroup
		wg.Go(func() {
			_, first = c.GetOrFetch(ctx, "k", func(ctx context.Context) ([]int, error) {
				<-ctx.Done()
				sawEnd.Store(true)
				<-release
				return nil, ctx.Err()
			})
		})
		synctest.Wait()
		cancel()
		synctest.Wait()
		if !errors.Is(first, context.Canceled) || !sawEnd.Load() {
			t.Errorf("caller err = %v, fetch saw its end %v; want context.Canceled, true", first, sawEnd.Load())
		}
		got, called := fetch(t, c, "k", []int{2})
		close(release)
		wg.Wait()
		if !called || len(got) != 1 || got[0] != 2 {
			t.Errorf("call after the last caller left: %v, fetched %v; want its own [2]", got, called)
		}
	})
}

// TestCloseJoinsFetches: Close ends every fetch goroutine, the one its
// caller still waits on and the one every caller left, and returns only once
// both have returned; a call after Close starts none.
func TestCloseJoinsFetches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := New(NonEmpty[int])
		var exited atomic.Int32
		windDown := func(d time.Duration) func(context.Context) ([]int, error) {
			return func(ctx context.Context) ([]int, error) {
				<-ctx.Done()
				time.Sleep(d)
				exited.Add(1)
				return nil, ctx.Err()
			}
		}
		var waited error
		var wg sync.WaitGroup
		wg.Go(func() { _, waited = c.GetOrFetch(t.Context(), "held", windDown(time.Second)) })
		left, leave := context.WithCancel(t.Context())
		wg.Go(func() { _, _ = c.GetOrFetch(left, "left", windDown(2*time.Second)) })
		synctest.Wait()
		leave()
		synctest.Wait()
		start := time.Now()
		if err := c.Close(t.Context()); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if n, took := exited.Load(), time.Since(start); n != 2 || took != 2*time.Second {
			t.Errorf("Close returned after %v with %d fetches returned; want both, after the slower one's 2s", took, n)
		}
		wg.Wait()
		if !errors.Is(waited, context.Canceled) {
			t.Errorf("the waiting caller got %v, want its ended fetch's context.Canceled", waited)
		}
		called := false
		if _, err := c.GetOrFetch(t.Context(), "after", func(context.Context) ([]int, error) { called = true; return nil, nil }); !errors.Is(err, errClosed) || called {
			t.Errorf("GetOrFetch after Close: %v, fetched %v; want errClosed and no fetch", err, called)
		}
		if err := c.Close(t.Context()); err != nil {
			t.Errorf("a second Close: %v", err)
		}
	})
}

// TestCloseBoundedByContext: a fetch that ignores its end keeps Close
// waiting only until Close's own context ends.
func TestCloseBoundedByContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := New(NonEmpty[int])
		var wg sync.WaitGroup
		wg.Go(func() {
			_, _ = c.GetOrFetch(t.Context(), "k", func(context.Context) ([]int, error) { time.Sleep(time.Minute); return nil, nil })
		})
		synctest.Wait()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := c.Close(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Close: %v, want its context's DeadlineExceeded", err)
		}
		wg.Wait()
	})
}

func BenchmarkGetOrFetch(b *testing.B) {
	c := New(NonEmpty[int])
	fn := func(context.Context) ([]int, error) { return []int{1}, nil }
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			_, _ = c.GetOrFetch(b.Context(), strconv.Itoa(i%64), fn)
			i++
		}
	})
}

// TestLeftFetchNeverOverwrites pins that only the fetch still listed for a
// key keeps its result: a fetch every caller left that ends after a newer
// one would otherwise overwrite the newer value with older data.
func TestLeftFetchNeverOverwrites(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := New(NonEmpty[int])
		release := make(chan struct{})
		ctx, cancel := context.WithCancel(t.Context())
		var left error
		var wg sync.WaitGroup
		wg.Go(func() {
			_, left = c.GetOrFetch(ctx, "k", func(context.Context) ([]int, error) { <-release; return []int{1}, nil })
		})
		synctest.Wait()
		cancel()
		wg.Wait()
		if !errors.Is(left, context.Canceled) {
			t.Errorf("the leaving caller got %v, want context.Canceled", left)
		}
		if got, called := fetch(t, c, "k", []int{2}); !called || !slices.Equal(got, []int{2}) {
			t.Errorf("the newer fetch = %v (ran %v), want [2] from its own fn", got, called)
		}
		close(release)
		synctest.Wait()
		if got, called := fetch(t, c, "k", []int{3}); called || !slices.Equal(got, []int{2}) {
			t.Errorf("after the left fetch ended: %v (fetched %v), want the kept [2]", got, called)
		}
	})
}

// TestFoundPanicReachesCallers pins that a panic in New's found runs under
// the fetch's recover: every waiting caller re-panics with it, nothing is
// kept, and a later call fetches again.
func TestFoundPanicReachesCallers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		c := New(func([]int) bool {
			if calls.Add(1) == 1 {
				panic("found failed")
			}
			return true
		})
		release := make(chan struct{})
		fn := func(context.Context) ([]int, error) { <-release; return []int{1}, nil }
		var first, second outcome
		var wg sync.WaitGroup
		wg.Go(func() { first = callRecovering(t.Context(), c, fn) })
		synctest.Wait()
		wg.Go(func() { second = callRecovering(t.Context(), c, fn) })
		synctest.Wait()
		close(release)
		wg.Wait()
		for i, o := range []outcome{first, second} {
			if o.panicked != "string" || !strings.Contains(o.stack, "TestFoundPanicReachesCallers") {
				t.Errorf("caller %d = %v, want a re-panic with found's panic type and stack", i, o)
			}
		}
		if got, called := fetch(t, c, "k", []int{2}); !called || !slices.Equal(got, []int{2}) {
			t.Errorf("after found panicked: %v (fetched %v), want a fresh fetch of [2]", got, called)
		}
	})
}

// TestPanicValueStaysOut pins that fn's panic value reaches neither a
// waiter's re-panic nor the log of a panic no caller saw: only its type and
// a stack of positions, with none of debug.Stack's argument words.
func TestPanicValueStaysOut(t *testing.T) {
	leaks := func(text string) bool {
		return strings.Contains(text, "hunter2") || strings.Contains(text, "https://") || strings.Contains(text, "0x")
	}
	boom := func(context.Context) ([]int, error) { panic(fmt.Errorf("dial %s", "https://u:hunter2@h/x")) }
	t.Run("waiter", func(t *testing.T) {
		o := callRecovering(t.Context(), New(NonEmpty[int]), boom)
		p, ok := o.raised.(*panicError)
		if !ok {
			t.Fatalf("re-panic = %v, want a *panicError", o)
		}
		if text := p.Error(); leaks(text) || !strings.Contains(text, "*errors.errorString") || !strings.Contains(text, "TestPanicValueStaysOut") {
			t.Errorf("re-panic text %q, want the type and a position-only stack", text)
		}
	})
	t.Run("every_caller_left", func(t *testing.T) {
		logs := &lockedBuffer{}
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
		t.Cleanup(func() { slog.SetDefault(prev) })
		synctest.Test(t, func(t *testing.T) {
			c := New(NonEmpty[int])
			release := make(chan struct{})
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan struct{})
			go func() {
				defer close(done)
				_, _ = c.GetOrFetch(ctx, "season:MARKERshow", func(ctx context.Context) ([]int, error) { <-release; return boom(ctx) })
			}()
			synctest.Wait()
			cancel()
			<-done
			close(release)
			synctest.Wait()
			if text := logs.String(); leaks(text) || !strings.Contains(text, "panic_type=*errors.errorString") || !strings.Contains(text, "TestPanicValueStaysOut") {
				t.Errorf("unseen-panic log %q, want the type and a position-only stack", text)
			}
			if text := logs.String(); strings.Contains(text, "MARKER") || !strings.Contains(text, "key_sha256=") {
				t.Errorf("unseen-panic log %q, want the key's digest and not the key", text)
			}
		})
	})
}

// TestLeftFetchSparesARunningReplacement pins that an abandoned fetch ending
// while its replacement still runs neither unlists the replacement nor keeps
// its own value: a later caller joins the replacement and gets its answer.
func TestLeftFetchSparesARunningReplacement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := New(NonEmpty[int])
		releaseOld, releaseNew := make(chan struct{}), make(chan struct{})
		ctx, cancel := context.WithCancel(t.Context())
		var wg sync.WaitGroup
		wg.Go(func() {
			_, _ = c.GetOrFetch(ctx, "k", func(context.Context) ([]int, error) { <-releaseOld; return []int{1}, nil })
		})
		synctest.Wait()
		cancel()
		wg.Wait()
		var second []int
		wg.Go(func() {
			second, _ = c.GetOrFetch(t.Context(), "k", func(context.Context) ([]int, error) { <-releaseNew; return []int{2}, nil })
		})
		synctest.Wait()
		close(releaseOld)
		synctest.Wait()
		var third []int
		var thirdRan bool
		wg.Go(func() {
			third, _ = c.GetOrFetch(t.Context(), "k", func(context.Context) ([]int, error) { thirdRan = true; return []int{3}, nil })
		})
		synctest.Wait()
		close(releaseNew)
		wg.Wait()
		if !slices.Equal(second, []int{2}) || !slices.Equal(third, []int{2}) || thirdRan {
			t.Errorf("second %v, third %v (ran its own fn %v); want both [2] from the running replacement", second, third, thirdRan)
		}
	})
}

// TestFoundReadsAnotherKey pins that found runs outside c.mu: a found that
// reads another cached key through GetOrFetch completes, and that key is a
// hit. A found run under c.mu blocks on the mutex, which no synctest bubble
// can wait out, so this test bounds it in real time.
func TestFoundReadsAnotherKey(t *testing.T) {
	var c *Cache[[]int]
	var bHit atomic.Bool
	c = New(func(v []int) bool {
		if slices.Equal(v, []int{1}) {
			got, err := c.GetOrFetch(t.Context(), "b", func(context.Context) ([]int, error) { return nil, errors.New("b refetched") })
			bHit.Store(err == nil && slices.Equal(got, []int{9}))
		}
		return len(v) > 0
	})
	if got, _ := fetch(t, c, "b", []int{9}); !slices.Equal(got, []int{9}) {
		t.Fatalf("preload b = %v", got)
	}
	done := make(chan []int, 1)
	go func() {
		got, _ := c.GetOrFetch(t.Context(), "a", func(context.Context) ([]int, error) { return []int{1}, nil })
		done <- got
	}()
	select {
	case got := <-done:
		if !slices.Equal(got, []int{1}) || !bHit.Load() {
			t.Errorf("a = %v, b read as a hit %v; want [1] and true", got, bHit.Load())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a found reading key b never completed: found runs under c.mu")
	}
}
