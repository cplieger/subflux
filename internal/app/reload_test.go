package app

import (
	"context"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/slogx/capture"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediarefresh"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
	"github.com/cplieger/subflux/internal/statedb"
)

var errStoreDown = fmt.Errorf("%w: disk full", statedb.ErrCommit)

// flakyScopes fails its first fails reconciles.
type flakyScopes struct {
	scopes
	fails atomic.Int32
}

func (f *flakyScopes) ReconcileScope(ctx context.Context, id media.SourceID, fp mediasource.Fingerprints) (statedb.ScopeChange, error) {
	if f.fails.Add(-1) >= 0 {
		return statedb.ScopeKept, errStoreDown
	}
	return f.scopes.ReconcileScope(ctx, id, fp)
}

// A reload whose scope write fails is held, the old Set live, until the
// store records it; then the edited source restarts under its new scope.
func TestReloadWaitsForScopeWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := runningRig(t, nil)
		flaky := &flakyScopes{scopes: r.db}
		flaky.fails.Store(2)
		r.m.scopes = flaky
		before := r.series(t)[lastComplete]
		time.Sleep(10 * time.Second)
		r.apply(t, r.edit(t, "[{id: a, type: fake, url: 'http://a', token: t1}, {id: b, type: fake, url: 'http://b', token: t9}]", rigSchedule))
		waits := slices.DeleteFunc(r.logs.Records(), func(rec slog.Record) bool {
			return rec.Message != "media sources: cannot record the source's scope; the edit waits for the store"
		})
		if len(waits) != 2 {
			t.Errorf("%d ERRORs naming the held edit, want 2", len(waits))
		}
		if got := r.series(t)[lastComplete]; got["b"] <= before["b"] {
			t.Errorf("b's series %v, want a restart after %v once the store recorded its scope", got["b"], before["b"])
		}
	})
}

// A source removed and added back before the sources loop's wake restarts
// afresh under the same entry: the removal already deleted its rows.
func TestRetiredSourceRestarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := runningRig(t, nil)
		set, before := r.m.live.load(), r.series(t)[lastComplete]
		time.Sleep(10 * time.Second)
		r.m.reloadSources(t.Context(), &r.a, &r.a, []media.SourceID{"b"})
		synctest.Wait()
		if r.m.live.load() == set {
			t.Fatal("a retired source's return kept the old Set")
		}
		got := r.series(t)[lastComplete]
		if got["b"] <= before["b"] || got["a"] != before["a"] {
			t.Errorf("series %v after b's return, want b restarted and a kept from %v", got, before)
		}
	})
}

func TestRetirements(t *testing.T) {
	var r retirements
	r.activated([]media.SourceID{"a", "b"})
	r.activated([]media.SourceID{"a"})
	r.activated([]media.SourceID{"a", "b"})
	if got := r.take(); !slices.Equal(got, []media.SourceID{"b"}) {
		t.Errorf("take = %v, want b, removed then added back", got)
	}
	if got := r.take(); got != nil {
		t.Errorf("a second take = %v, want none", got)
	}
	r.restore([]media.SourceID{"b"})
	if got := r.take(); !slices.Equal(got, []media.SourceID{"b"}) {
		t.Errorf("take after restore = %v, want b again", got)
	}
	var none *retirements
	none.activated([]media.SourceID{"a"})
	if got := none.take(); got != nil {
		t.Errorf("a nil retirements took %v", got)
	}
}

// probeCounting is the rig's fake counting probes.
type probeCounting struct {
	*sourcetest.Fake
	n atomic.Int32
}

func (p *probeCounting) Probe(ctx context.Context) (mediasource.Probe, error) {
	p.n.Add(1)
	return p.Fake.Probe(ctx)
}

// A save of unchanged sources keeps the Set and probes every source again.
func TestIdenticalSaveRenews(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var p *probeCounting
		r := runningRig(t, func(f *sourcetest.Fake) mediasource.Adapter {
			if p == nil {
				p = &probeCounting{Fake: f}
			}
			return p
		})
		set, before := r.m.live.load(), p.n.Load()
		r.apply(t, r.a)
		if r.m.live.load() != set {
			t.Error("an identical save replaced the Set")
		}
		if got := p.n.Load(); got != before+2 {
			t.Errorf("%d probes after an identical save, want %d: one per source", got, before+2)
		}
	})
}

// A display-only edit walks its source again, so stored links follow the
// new public_url, and keeps its cursor and scope.
func TestDisplayEditRewalks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := runningRig(t, nil)
		before := r.series(t)[lastComplete]
		time.Sleep(10 * time.Second)
		r.apply(t, r.edit(t, "[{id: a, type: fake, url: 'http://a', token: t1}, {id: b, type: fake, url: 'http://b', token: t2, public_url: 'https://b.example'}]", rigSchedule))
		got := r.series(t)[lastComplete]
		if got["b"] <= before["b"] || got["a"] != before["a"] {
			t.Errorf("series %v after b's public_url edit, want b walked and a kept from %v", got, before)
		}
		if !r.cursorOf(t, "b") {
			t.Error("a public_url edit dropped b's cursor")
		}
	})
}

// forgetting is a TVDB catalogue recording each Forget.
type forgetting struct {
	sourcetest.OwnPlaces
	mu  sync.Mutex
	got []media.SourceID
}

func (f *forgetting) Forget(id media.SourceID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, id)
}

// A scope bump, at reload or found by the scan loop's ConfirmScope, drops
// that source's order memos and no other's.
func TestBumpForgetsOrderMemos(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := runningRig(t, nil)
		f := &forgetting{Of: media.TVDB}
		r.m.orders = []mediasource.OrderCatalogue{f}
		r.apply(t, r.edit(t, "[{id: a, type: fake, url: 'http://a', token: t1}, {id: b, type: fake, url: 'http://b', token: t9}]", rigSchedule))
		r.m.confirmBumped(t.Context(), "a")
		f.mu.Lock()
		defer f.mu.Unlock()
		if !slices.Equal(f.got, []media.SourceID{"b", "a"}) {
			t.Errorf("Forget called with %v, want b at its key edit then a at its confirmed bump", f.got)
		}
	})
}

// flakyFeed fails its first fails position reads.
type flakyFeed struct {
	fails atomic.Int32
}

func (f *flakyFeed) Since(context.Context, [16]byte, uint64) (statedb.Delta, error) {
	if f.fails.Add(-1) >= 0 {
		return statedb.Delta{}, errStoreDown
	}
	return statedb.Delta{Epoch: [16]byte{7}, Rev: 9}, nil
}

// The feed position a publish starts new sinks at is read again after a
// failure; only past every retry do they start at the head.
func TestPositionRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log, rec := capture.New()
		feed := &flakyFeed{}
		feed.fails.Store(positionTries - 1)
		l := &liveSources{store: feed, log: log}
		if got := l.position(t.Context()); got != (mediarefresh.Position{Epoch: [16]byte{7}, Rev: 9}) {
			t.Errorf("position after %d failures = %+v, want the feed's", positionTries-1, got)
		}
		feed.fails.Store(positionTries)
		if got := l.position(t.Context()); got != (mediarefresh.Position{}) || len(rec.Messages()) != 1 {
			t.Errorf("position after every try failed = %+v with logs %v, want the zero Position and one WARN", got, rec.Messages())
		}
	})
}

// removingScopes commits an activation without b before b's first
// reconcile, as a second save removing b does inside a reload's window.
type removingScopes struct {
	scopes
	activate func()
	once     sync.Once
}

func (s *removingScopes) ReconcileScope(ctx context.Context, id media.SourceID, fp mediasource.Fingerprints) (statedb.ScopeChange, error) {
	if id == "b" {
		s.once.Do(s.activate)
	}
	return s.scopes.ReconcileScope(ctx, id, fp)
}

// An edit whose source a later save removed mid-reload ends its scope
// write at ErrSourceInactive, so the reload finishes and the removal
// applies at the next wake.
func TestRemovedMidReloadFinishes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := runningRig(t, nil)
		p, errs := language.ParsePolicy(parseNode(t, "default: [{tag: en}]"))
		if len(errs) > 0 {
			t.Fatal(errs)
		}
		r.m.scopes = &removingScopes{scopes: r.db, activate: func() {
			if err := r.db.Activate(t.Context(), statedb.Activation{Sources: []media.SourceID{"a"}, Languages: p}); err != nil {
				t.Error(err)
			}
		}}
		r.apply(t, r.edit(t, "[{id: a, type: fake, url: 'http://a', token: t1}, {id: b, type: fake, url: 'http://b', token: t9}]", rigSchedule))
		r.apply(t, r.edit(t, "[{id: a, type: fake, url: 'http://a', token: t1}]", rigSchedule))
		if got := r.m.live.load().Sources(); !slices.Equal(got, []media.SourceID{"a"}) {
			t.Errorf("live sources %v after the removal, want [a]", got)
		}
		if _, ok := r.series(t)[lastComplete]["b"]; ok {
			t.Error("the removed source kept its loop")
		}
	})
}

// failingScopes refuses every reconcile of b with err.
type failingScopes struct {
	scopes
	err error
}

func (s *failingScopes) ReconcileScope(ctx context.Context, id media.SourceID, fp mediasource.Fingerprints) (statedb.ScopeChange, error) {
	if id == "b" {
		return statedb.ScopeKept, s.err
	}
	return s.scopes.ReconcileScope(ctx, id, fp)
}

// A scope row that does not decode is not retried: the edited source
// restarts as bumped and the error is logged once.
func TestDamagedScopeRowRestarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := runningRig(t, nil)
		r.m.scopes = &failingScopes{scopes: r.db, err: fmt.Errorf("%w: scope row", statedb.ErrCorrupt)}
		before := r.series(t)[lastComplete]
		time.Sleep(10 * time.Second)
		r.apply(t, r.edit(t, "[{id: a, type: fake, url: 'http://a', token: t1}, {id: b, type: fake, url: 'http://b', token: t9}]", rigSchedule))
		if got := r.series(t)[lastComplete]; got["b"] <= before["b"] {
			t.Errorf("b's series %v, want a restart after %v", got["b"], before["b"])
		}
		errs := slices.DeleteFunc(r.logs.Records(), func(rec slog.Record) bool { return rec.Level != slog.LevelError })
		if len(errs) != 1 {
			t.Errorf("%d ERRORs, want the one naming the damaged scope: %v", len(errs), r.logs.Messages())
		}
	})
}

// A snapshot whose Set was refused leaves the loop's previous snapshot, so
// the next one's diff still holds the edits it carried.
func TestRefusedSnapshotKeepsPrevious(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := runningRig(t, nil)
		l := &sourcesLoop{cur: r.m, prev: r.a}
		next := r.edit(t, "[{id: a, type: fake, url: 'http://a', token: t1}, {id: b, type: fake, url: 'http://b', token: t9}]", rigSchedule)
		refused := next
		refused.Sources = append(slices.Clone(next.Sources), mediasource.Config{ID: "c", Type: "unregistered"})
		before := r.series(t)[lastComplete]
		time.Sleep(10 * time.Second)
		l.applyActive(t.Context(), &refused)
		synctest.Wait()
		if !reflect.DeepEqual(l.prev, r.a) {
			t.Error("a refused snapshot became the loop's previous one")
		}
		l.applyActive(t.Context(), &next)
		synctest.Wait()
		if got := r.series(t)[lastComplete]; got["b"] <= before["b"] {
			t.Errorf("b's series %v, want the refused snapshot's key edit to restart it after %v", got["b"], before["b"])
		}
	})
}
