// Package mediawrite is the one writer of subtitle files beside videos. Each
// media root is its own os.Root keyed by its path; every change is staged
// behind a storage intent and published without replacing a file subflux
// cannot account for, so a crash or an outside writer never costs a file or
// its record.
package mediawrite

import (
	"context"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/keylock"
	"github.com/cplieger/go/measure/v3"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

const (
	// probeInterval is the read-only probe's period: long enough for an idle
	// NAS to spin down between probes.
	probeInterval = 5 * time.Minute
	// rootProbeTimeout: an overdue probe marks its root unavailable, since a
	// hung hard mount blocks the syscall and Go cannot cancel it.
	rootProbeTimeout = 10 * time.Second
	// staleTempAge is the write probe's sweep age, well past the probe's
	// deadline, so it never removes a live probe's temp.
	staleTempAge = 10 * time.Minute
)

// Roots lists the configured media roots, absolute paths as subflux sees
// them. complete is false when a root may be missing because the list
// behind it is not known yet, so an intent under no listed root may still
// be under a configured one. RootOrigins names, in the owner's own
// configuration words, what makes path a root: a log line names the root
// by them, never by its path.
type Roots interface {
	MediaRoots(ctx context.Context) (roots []string, complete bool)
	RootOrigins(path string) []string
}

// Alerts is declared here, its caller; status.Store implements it.
type Alerts interface {
	Report(code status.ConditionCode, id string, active bool, facts health.Facts)
	Configure(subject status.Subject, ids []string)
}

var _ Alerts = (*status.Store)(nil)

// Deps is what New needs; every field but Logger is required. Policy reads
// the language policy in force, which judges which supersedes are safe.
type Deps struct {
	Store  *statedb.Store
	Roots  Roots
	Alerts Alerts
	Policy func() language.Policy
	Logger *slog.Logger
}

// Writer serializes every write to the files beside each video and keeps
// each root's availability. Construct it with New and run Run; every call
// made before Run's first probe of the call's root waits for it.
type Writer struct {
	fs         fsOps
	roots      Roots
	alerts     Alerts
	leases     *keylock.Set[leaseKey]
	policy     func() language.Policy
	log        *slog.Logger
	store      *statedb.Store
	hashes     *hashCache
	unwritable *unwritableDirs
	cfg        atomic.Pointer[Config]
	started    chan struct{}               // closed once Run has read the root set
	kick       chan struct{}               // a pending request for a probe pass
	recoverReq chan struct{}               // a pending request to start recovery attempts
	paths      map[string]*rootState       // by configured path; guarded by mu
	outlived   map[statedb.Intent]struct{} // intents a pass left pending, until a count finds them settled; guarded by mu
	busy       map[string]int              // by root path, its probes, folder checks and recoveries running; guarded by mu
	saved      *measure.Counter
	modes      publishModes
	recoveries sync.WaitGroup
	rootCalls  sync.WaitGroup // every probe and folder check; Add only under mu while !closed
	countMu    sync.Mutex     // serializes countPending
	mu         sync.Mutex
	orphaning  bool // an orphan pass is running; guarded by mu
	closed     bool // Run has ended, so no probe or check starts; guarded by mu
}

// New returns a Writer over d, whose post_processing section is the zero
// Config until SetConfig. It panics on a missing required dependency.
func New(d Deps) *Writer {
	if d.Store == nil || d.Roots == nil || d.Alerts == nil || d.Policy == nil {
		panic("mediawrite: New needs Store, Roots, Alerts and Policy")
	}
	log := d.Logger
	if log == nil {
		log = slog.Default()
	}
	w := &Writer{
		store:      d.Store,
		roots:      d.Roots,
		alerts:     d.Alerts,
		log:        log,
		policy:     d.Policy,
		fs:         productionFS(d.Store),
		leases:     newLeases(),
		hashes:     newHashCache(),
		unwritable: newUnwritableDirs(),
		started:    make(chan struct{}),
		kick:       make(chan struct{}, 1),
		recoverReq: make(chan struct{}, 1),
		paths:      map[string]*rootState{},
		outlived:   map[statedb.Intent]struct{}{},
		busy:       map[string]int{},
		saved:      measure.NewCounter("subtitles_saved_total", "Downloaded subtitles saved beside a video.", measure.UnitCount),
	}
	w.cfg.Store(&Config{})
	return w
}

// Collectors are the writer's series, for app to register through obs.
func (w *Writer) Collectors() []measure.Metric { return []measure.Metric{w.saved} }

// Run reads the root set and probes every root at once, then every 5
// minutes and after each RootsChanged, until ctx ends; it returns nil
// once every probe, folder check and recovery attempt has returned, a
// probe stuck in a hung mount's syscall included, and none starts after.
// Each probe runs in its own goroutine, one outstanding per root. After
// each probe the root's pending writes are recovered, and a call under a
// root that returned waits for or fails during that recovery.
func (w *Writer) Run(ctx context.Context) error {
	defer w.recoveries.Wait()
	w.probePass(ctx)
	close(w.started)
	tick := time.NewTicker(probeInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			w.mu.Lock()
			w.closed = true
			w.mu.Unlock()
			w.rootCalls.Wait()
			return nil
		case <-w.recoverReq:
			w.startRecoveries(ctx)
		case <-tick.C:
			w.probePass(ctx)
		case <-w.kick:
			w.probePass(ctx)
		}
	}
}

// RootsChanged asks Run for a probe pass now, which re-reads Roots; the
// caller changing what MediaRoots answers calls it after each change.
// Requests made while one is pending coalesce.
func (w *Writer) RootsChanged() {
	select {
	case w.kick <- struct{}{}:
	default:
	}
}

// Outstanding returns, sorted, the roots with a probe, folder check or
// recovery still running: what Run's end is waiting for.
func (w *Writer) Outstanding() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Sorted(maps.Keys(w.busy))
}

// goRootLocked runs f in wg under the root at path, counted in Outstanding
// until it returns.
func (w *Writer) goRootLocked(wg *sync.WaitGroup, path string, f func()) {
	w.busy[path]++
	wg.Go(func() {
		defer w.leaveRoot(path)
		f()
	})
}

func (w *Writer) leaveRoot(path string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.busy[path]--
	if w.busy[path] == 0 {
		delete(w.busy, path)
	}
}

// probePass applies the configured root set, settles the intents no
// configured root holds any more, and starts a probe of every root that
// has none outstanding. An incomplete set removes no root and settles no
// intent, since the missing roots may be configured ones. A pass whose
// ctx ended while it read the set applies nothing, so a stop starts no
// probe of a root it just learnt.
func (w *Writer) probePass(ctx context.Context) {
	paths, complete := w.roots.MediaRoots(ctx)
	if ctx.Err() != nil {
		return
	}
	origins := make(map[string][]string, len(paths))
	for _, p := range paths {
		origins[filepath.Clean(p)] = w.roots.RootOrigins(p)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !complete {
		paths = slices.AppendSeq(paths, maps.Keys(w.paths))
	}
	w.applyRootsLocked(paths, origins)
	if complete {
		w.startOrphansLocked(ctx)
	}
	for _, rs := range w.paths {
		if rs.probe == nil {
			w.startProbeLocked(ctx, rs, rs.cur == nil)
		}
	}
}
