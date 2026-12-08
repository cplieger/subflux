// Package cache is a bounded TTL cache for provider lookups that coalesces
// concurrent fetches of one key. A found value is kept 6 hours and an empty
// answer 15 minutes, so a title a provider lacks today is asked again soon;
// each cache holds at most 4,096 entries, so its memory does not grow with
// the library.
package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"sync"
	"time"

	"github.com/cplieger/go/slogx"
	"github.com/cplieger/subflux/internal/errtext"
)

const (
	hitTTL     = 6 * time.Hour
	emptyTTL   = 15 * time.Minute
	maxEntries = 4096
)

// Cache maps keys to fetched values; the zero value is not usable, New
// makes one. Its owner ends it with Close.
type Cache[T any] struct {
	found   func(T) bool
	entries map[string]*entry[T]
	flights map[string]*flight[T]
	idle    chan struct{} // made by a Close that waits; closed when running reaches 0
	mu      sync.Mutex
	used    uint64 // the use clock entries' last uses read
	running int    // fetch goroutines not yet returned, listed or not
	closed  bool
}

type entry[T any] struct {
	expires time.Time
	value   T
	used    uint64
}

// flight is one fetch of a key and the callers waiting on it. value, err and
// panicked are set before done closes and never after.
type flight[T any] struct {
	done     chan struct{}
	cancel   context.CancelFunc
	panicked *panicError
	value    T
	err      error
	waiters  int
}

// errClosed answers GetOrFetch after Close.
var errClosed = errtext.New("cache: closed")

// errFetchExited answers the waiters of a fn that ended its goroutine
// (runtime.Goexit) without returning.
var errFetchExited = errtext.New("cache: the fetch exited without returning")

// panicError is what every waiting caller re-panics with: slogx.PanicAttrs
// of fn's panic value, its type and the fetch goroutine's position-only
// stack. The value itself is dropped, since a provider fetch's panic can
// quote the credential it holds.
type panicError struct{ attrs []slog.Attr }

// Error is the value's type, then the stack.
func (p *panicError) Error() string { return p.attr("panic_type") + "\n\n" + p.attr("stack") }

// attr is the text of p's attribute named key, "" for none.
func (p *panicError) attr(key string) string {
	for _, a := range p.attrs {
		if a.Key == key {
			return a.Value.String()
		}
	}
	return ""
}

// New makes a cache; found tells a hit from an empty answer.
func New[T any](found func(T) bool) *Cache[T] {
	return &Cache[T]{found: found, entries: map[string]*entry[T]{}, flights: map[string]*flight[T]{}}
}

// NonEmpty is New's found for a slice: a hit holds at least one element.
func NonEmpty[E any](s []E) bool { return len(s) > 0 }

// GetOrFetch returns key's live value, else fn's, which it keeps when fn
// succeeds and a caller still waits on it; an error is never kept.
// Concurrent calls for one key share one fn, run with the first caller's
// context values. A caller whose ctx ends first gets ctx's error while the
// others keep waiting; fn's context ends at Close or when every caller
// waiting on it has left, a later call then starting afresh. After Close it
// answers an error and starts nothing. A panic in fn is kept nowhere: each
// caller still waiting re-panics with its type and stack, else it is logged.
func (c *Cache[T]) GetOrFetch(ctx context.Context, key string, fn func(context.Context) (T, error)) (T, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		var zero T
		return zero, errClosed
	}
	if v, ok := c.live(key); ok {
		c.mu.Unlock()
		return v, nil
	}
	f, ok := c.flights[key]
	if !ok {
		fctx, cancel := context.WithCancel(context.WithoutCancel(ctx)) //nolint:gosec // G118: fetch's defer, the last leave and Close call f.cancel
		f = &flight[T]{done: make(chan struct{}), cancel: cancel}
		c.flights[key] = f
		c.running++
		go c.fetch(fctx, key, f, fn)
	}
	f.waiters++
	c.mu.Unlock()

	select {
	case <-f.done:
		return f.result()
	case <-ctx.Done():
		if c.leave(key, f) {
			return f.result()
		}
		var zero T
		return zero, ctx.Err()
	}
}

// result is the ended flight's answer; it re-panics fn's panic.
func (f *flight[T]) result() (T, error) {
	if f.panicked != nil {
		panic(f.panicked)
	}
	return f.value, f.err
}

// fetch's goroutine has no caller's recover above it, so the deferred
// finish turns a panic or a Goexit into the flight's result; done closes on
// every path, or the waiters would hang until their contexts end.
func (c *Cache[T]) fetch(ctx context.Context, key string, f *flight[T], fn func(context.Context) (T, error)) {
	var (
		v        T
		err      error
		hit      bool
		at       time.Time
		returned bool
	)
	defer func() {
		var p *panicError
		if !returned {
			if r := recover(); r != nil {
				p = &panicError{attrs: slogx.PanicAttrs(r)}
			} else {
				err = errFetchExited
			}
		}
		c.finish(key, f, v, hit, at, err, p)
	}()
	v, err = fn(ctx)
	// found is the caller's code, so it runs here, under the recover and
	// before c.mu: a panic in it reaches every waiter.
	if err == nil {
		at = time.Now()
		hit = c.found(v)
	}
	returned = true
}

// finish ends f with its result. Only the flight still listed for key keeps
// a value: one every caller left was unlisted, and a newer flight may
// already have kept a fresher value that this older one must not overwrite.
func (c *Cache[T]) finish(key string, f *flight[T], v T, hit bool, at time.Time, err error, p *panicError) {
	f.cancel()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.flights[key] == f {
		delete(c.flights, key)
		if err == nil && p == nil {
			c.setLocked(key, v, hit, at)
		}
	}
	f.value, f.err, f.panicked = v, err, p
	close(f.done)
	c.running--
	if c.running == 0 && c.idle != nil {
		close(c.idle)
		c.idle = nil
	}
	if p != nil && f.waiters == 0 {
		slog.LogAttrs(context.Background(), slog.LevelError, "cache: a fetch panicked after every caller left", append([]slog.Attr{slog.String("key_sha256", keyDigest(key))}, p.attrs...)...)
	}
}

// keyDigest is key's 8-byte SHA-256 prefix in hex: one key's panics share it
// and the line prints no key, which can hold an upstream name. A guessed key
// still matches its digest.
func keyDigest(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:8])
}

// Close ends every fetch in flight, including one every caller has left,
// and waits for their goroutines to return, or for ctx's end, whose error it
// returns. A caller still waiting gets what its ended fetch returned.
func (c *Cache[T]) Close(ctx context.Context) error {
	c.mu.Lock()
	c.closed = true
	for _, f := range c.flights {
		f.cancel()
	}
	if c.running == 0 {
		c.mu.Unlock()
		return nil
	}
	if c.idle == nil {
		c.idle = make(chan struct{})
	}
	idle := c.idle
	c.mu.Unlock()
	select {
	case <-idle:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// leave drops a waiter that stopped waiting; the last one ends the fetch and
// unlists it, so no later caller joins a cancelled fetch. It reports instead
// that the fetch already ended, whose result the caller then takes: under
// c.mu, fetch's finish either counts this waiter or has closed done, so a
// panic always reaches a caller or the log.
func (c *Cache[T]) leave(key string, f *flight[T]) (ended bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-f.done:
		return true
	default:
	}
	f.waiters--
	if f.waiters > 0 {
		return false
	}
	f.cancel()
	if c.flights[key] == f {
		delete(c.flights, key)
	}
	return false
}

// live returns key's unexpired value; the caller holds c.mu.
func (c *Cache[T]) live(key string) (T, bool) {
	e, ok := c.entries[key]
	if !ok || !time.Now().Before(e.expires) {
		var zero T
		return zero, false
	}
	c.used++
	e.used = c.used
	return e.value, true
}

// setLocked keeps value for the hit or the empty TTL counted from now, the
// time fn returned, first dropping every expired entry and then the least
// recently used ones while a new key would pass maxEntries; the caller holds
// c.mu.
func (c *Cache[T]) setLocked(key string, value T, hit bool, now time.Time) {
	ttl := emptyTTL
	if hit {
		ttl = hitTTL
	}
	if _, ok := c.entries[key]; !ok && len(c.entries) >= maxEntries {
		for k, e := range c.entries {
			if !now.Before(e.expires) {
				delete(c.entries, k)
			}
		}
		for len(c.entries) >= maxEntries {
			c.dropOldest()
		}
	}
	c.used++
	c.entries[key] = &entry[T]{value: value, expires: now.Add(ttl), used: c.used}
}

func (c *Cache[T]) dropOldest() {
	var oldest string
	least := ^uint64(0)
	for k, e := range c.entries {
		if e.used < least {
			oldest, least = k, e.used
		}
	}
	delete(c.entries, oldest)
}
