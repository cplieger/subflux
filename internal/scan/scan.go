// Package scan runs one loop per configured source: the whole passes and
// change batches that bring a source's library into statedb. It is the one
// owner of the source condition, so no other reader can disagree about a
// source's health.
package scan

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// sources is scan's subset of *mediasource.Set.
type sources interface {
	Sources() []media.SourceID
	Snapshot(media.SourceID) (mediasource.Snapshot, error)
	Subscribe() (<-chan media.SourceID, func())
	Items(context.Context, media.SourceID, []media.Kind, func(mediasource.Root, []mediasource.Item) error, mediasource.Unread) error
	Changes(context.Context, media.SourceID, mediasource.Cursor) ([]mediasource.Change, mediasource.Cursor, error)
	Watch(context.Context, media.SourceID, func(), func(mediasource.Hint)) error
	Root(context.Context, media.SourceID, mediasource.NativeRef) (mediasource.Root, []mediasource.Item, bool, error)
	Confirm(context.Context, media.SourceID, []mediasource.NativeRef, int, func(mediasource.Root, []mediasource.Item) error, func(mediasource.NativeRef, *mediasource.SourceError) error) error
	Probe(context.Context, media.SourceID) (mediasource.Snapshot, error)
	Unserved(media.SourceID) *mediasource.SourceError
	Number(media.SourceID) int64
}

// store is scan's subset of *statedb.Store.
type store interface {
	SourceCursor(context.Context, media.SourceID) (statedb.Cursor, bool, error)
	ReadWhole(context.Context, media.SourceID) (time.Time, error)
	DropCursor(context.Context, media.SourceID) error
	ConfirmScope(ctx context.Context, src media.SourceID, number int64, instance string) (bool, error)
	BeginRead(media.SourceID, statedb.Scope) Read
	SourceConditions(context.Context, media.SourceID) (statedb.StoredConditions, error)
}

// Read is one read of a source in the store; [statedb.Read] documents it.
type Read interface {
	Report(context.Context, *mediasource.Root, []mediasource.Item) (changed bool, err error)
	Unseen(context.Context, []media.Kind) ([]mediasource.NativeRef, error)
	End(context.Context, statedb.End) error
}

// Library is the store as a Scanner takes it.
type Library struct{ *statedb.Store }

// BeginRead is the store's.
func (l Library) BeginRead(src media.SourceID, sc statedb.Scope) Read {
	return l.Store.BeginRead(src, sc)
}

// jobs is scan's subset of *status.Store.
type jobs interface {
	Begin(context.Context, status.Job, func()) (status.Job, error)
	Update(status.JobID, func(*status.Job))
	Report(status.ConditionCode, string, bool, health.Facts)
}

var (
	_ sources = (*mediasource.Set)(nil)
	_ store   = Library{}
	_ jobs    = (*status.Store)(nil)
)

// Deps is what a Scanner runs over. Logger nil is slog.Default(). Bumped,
// when set, is called with a source once its loop's ConfirmScope bumped
// its scope, before the loop reads under the new one.
type Deps struct {
	Store    store
	Status   jobs
	Logger   *slog.Logger
	Bumped   func(context.Context, media.SourceID)
	Schedule mediasource.Schedule
}

// The fixed parts of the schedule; the change and whole intervals are the
// scan section's.
const (
	startupDelay   = 30 * time.Second
	retryFloor     = time.Minute
	retryMax       = 30 * time.Minute
	finishTimeout  = 5 * time.Second
	changesTimeout = 30 * time.Second
	probeTimeout   = 10 * time.Second
	// turnLease is how long a loop may take from one title to the next: each request
	// ends far sooner, so a longer one hangs.
	turnLease = 30 * time.Minute
)

// Scanner owns one loop per source of its Set.
type Scanner struct {
	store  store
	status jobs
	log    *slog.Logger
	bumped func(context.Context, media.SourceID)

	set     sources
	metrics *metrics
	loops   map[media.SourceID]*loop
	// reloads hands Run a Reload while it runs; exited is closed once Run
	// stops taking them.
	reloads chan reload
	exited  chan struct{}
	wg      sync.WaitGroup
	mu      sync.Mutex
	sched   mediasource.Schedule
	running bool
}

// New builds a Scanner over set; Run starts its loops. A nil Store, Status
// or set, or a schedule interval that is not positive, is a wiring error and
// panics.
func New(d Deps, set sources) *Scanner {
	if d.Store == nil || d.Status == nil || set == nil {
		panic("scan: New needs a Store, a Status and a Set")
	}
	if d.Schedule.Change <= 0 || d.Schedule.Whole <= 0 {
		panic("scan: New needs positive schedule intervals")
	}
	log := d.Logger
	if log == nil {
		log = slog.Default()
	}
	s := &Scanner{
		store: d.Store, status: d.Status, log: log, bumped: d.Bumped, set: set, sched: d.Schedule,
		loops: map[media.SourceID]*loop{}, reloads: make(chan reload), exited: make(chan struct{}),
		metrics: newMetrics(),
	}
	s.metrics.interval(d.Schedule)
	for _, id := range set.Sources() {
		s.loops[id] = newLoop(s, id, startupDelay)
	}
	return s
}

// Run owns one loop per source until ctx ends, then waits for each loop's
// pass to finish and returns nil. A second call is an error.
func (s *Scanner) Run(ctx context.Context) error {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return errtext.New("the scanner started twice")
	}
	s.running = true
	changed, unsub := s.set.Subscribe()
	for _, l := range s.loops {
		s.start(ctx, l)
	}
	s.mu.Unlock()
	defer func() { unsub() }() //nolint:gocritic // unsub is reassigned on each Reload
	for {
		select {
		case <-ctx.Done():
			close(s.exited)
			s.wg.Wait()
			return nil
		case r := <-s.reloads:
			unsub()
			changed, unsub = r.set.Subscribe()
			s.apply(ctx, &r)
			close(r.done)
		case id, ok := <-changed:
			if !ok {
				changed = nil
				continue
			}
			s.mu.Lock()
			if l := s.loops[id]; l != nil {
				signal(l.probed)
				signal(l.watchProbed)
			}
			s.mu.Unlock()
		}
	}
}

// start runs l and its stream under one context of their own, so Reload
// can stop the source alone; done closes once both have returned.
func (s *Scanner) start(ctx context.Context, l *loop) {
	lctx, cancel := context.WithCancel(ctx)
	l.cancel, l.done = cancel, make(chan struct{})
	s.wg.Go(func() {
		defer close(l.done)
		var watching sync.WaitGroup
		watching.Go(func() { l.watch(lctx) })
		l.run(lctx)
		watching.Wait()
	})
}

// Late reports whether the reading of a source hangs.
func (s *Scanner) Late() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range s.loops {
		if l.turn.Late() {
			return true
		}
	}
	return false
}

// Reread queues refs of src for a one-root pass each at the source's next
// change batch, retried as a failed read is until one ends; it queues
// nothing for a source the Scanner does not hold.
func (s *Scanner) Reread(src media.SourceID, refs []mediasource.NativeRef) {
	s.mu.Lock()
	l := s.loops[src]
	s.mu.Unlock()
	if l != nil && len(refs) > 0 {
		l.hints.reread(refs)
	}
}

func (s *Scanner) current() (sources, mediasource.Schedule) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.set, s.sched
}

// source answers id's loop and snapshot; false when the Set in force does
// not hold it.
func (s *Scanner) source(id media.SourceID) (*loop, mediasource.Snapshot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.loops[id]
	if !ok {
		return nil, mediasource.Snapshot{}, false
	}
	snap, err := s.set.Snapshot(id)
	return l, snap, err == nil
}
