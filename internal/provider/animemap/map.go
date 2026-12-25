// Package animemap is what the anime adapters share: animap's anime map,
// read through mapread and refreshed on demand once per process, the landing lookups over it, and the one reader of what an anime
// release's file name claims.
package animemap

import (
	"context"
	"sync"
	"time"

	"github.com/cplieger/animap/mapread"
	"github.com/cplieger/subflux/internal/provider"
)

// Map holds one process's anime map: the index, its tag and its refresh
// state, shared by every adapter an engine builds and kept across engine
// swaps.
type Map struct {
	good      time.Time // the last good refresh: the held tag confirmed or a new one indexed
	holdUntil time.Time
	index     *mapread.Index
	flight    chan struct{} // closed when the refresh in flight ends
	held      mapread.Held  // index's tag and the latest refused one
	mu        sync.Mutex
	streak    bool // a failed refresh's WARN was logged since the last good one
}

// New is an empty Map, which downloads nothing until an adapter asks for its
// index.
func New() *Map {
	return &Map{}
}

// Hosts are the hosts a refresh reaches: GitHub's release pages, its REST API
// for the release record, and its two release-asset hosts, which mapread's
// redirect policy allows.
func Hosts() []string {
	return []string{"github.com", "api.github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com"}
}

// Index is the newest index, or nil when none was ever read. When the held
// one is missing or 6 hours old and no failed refresh holds refreshes off, it
// starts one refresh over c, the calling adapter's Client, or joins the one
// in flight, and waits for the earliest of its end, 10 seconds and ctx's
// end. The refresh runs on its own 2-minute timeout whatever happens to ctx,
// its requests not the calling Search's; a failed one keeps the held index.
func (m *Map) Index(ctx context.Context, c provider.Client) *mapread.Index {
	m.mu.Lock()
	now := time.Now()
	if m.index != nil && now.Sub(m.good) < maxAge || now.Before(m.holdUntil) {
		defer m.mu.Unlock()
		return m.index
	}
	if m.flight == nil {
		m.flight = make(chan struct{})
		go m.refresh(provider.Detached(ctx), c)
	}
	done := m.flight
	m.mu.Unlock()

	wait := time.NewTimer(callerWait)
	defer wait.Stop()
	select {
	case <-done:
	case <-wait.C:
	case <-ctx.Done():
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.index
}
