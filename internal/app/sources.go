package app

import (
	"context"
	"log/slog"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"sync/atomic"
	"time"

	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediarefresh"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/radarr"
	"github.com/cplieger/subflux/internal/mediasource/sonarr"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/obs"
	"github.com/cplieger/subflux/internal/provider/providers"
	"github.com/cplieger/subflux/internal/scan"
	"github.com/cplieger/subflux/internal/seriesorder"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/skyhook"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// sourceKinds are the media source adapters the binary registers.
var sourceKinds = []mediasource.AdapterKind{sonarr.Kind, radarr.Kind}

// registries are what settings parses each section with: the adapter kinds,
// the process's provider table, whose entries every engine shares, and the
// directory of the store at storePath.
func registries(t *providers.Table, storePath string) settings.Registries {
	return settings.Registries{StoreDir: filepath.Dir(storePath), Sources: sourceKinds, Providers: t.Entries}
}

// sourceHTTPTimeout bounds a request on the client every source and SkyHook
// share; it sits above the longest per-request budget, Root's 60 s, so that
// budget's own error is the one a slow arr reports.
const sourceHTTPTimeout = 90 * time.Second

// sourceDeps are the one client and logger every source and SkyHook share.
func sourceDeps(log *slog.Logger) mediasource.Deps {
	return mediasource.Deps{HTTP: &http.Client{Timeout: sourceHTTPTimeout}, Logger: log}
}

// saveCheck is Save's check: media sources refuse added or reconnected
// entries that do not answer (mediasource.CheckSaved owns which), then
// methods, the method guard's advisory pre-check, refuses a sign-in change
// that would strand a user.
func saveCheck(deps mediasource.Deps, methods func(context.Context, accounts.Config) []formschema.FieldError) settings.SaveCheck {
	return func(ctx context.Context, prev, next settings.Active) []formschema.FieldError {
		errs := mediasource.CheckSaved(ctx, sourceKinds, deps, prev.Sources, next.Sources)
		return append(errs, methods(ctx, next.Auth)...)
	}
}

// sourceIDs are a's source ids, in its order.
func sourceIDs(a *settings.Active) []media.SourceID {
	ids := make([]media.SourceID, len(a.Sources))
	for i := range a.Sources {
		ids[i] = a.Sources[i].ID
	}
	return ids
}

// retainSources keeps the source and overlap alerts of ids and clears the
// rest, so a removed source's alert never outlives it.
func retainSources(st *status.Store, ids []media.SourceID) {
	srcs := make([]status.AlertSource, len(ids))
	overlaps := make([]status.AlertSource, len(ids))
	for i, id := range ids {
		srcs[i], overlaps[i] = status.SourceAlert(string(id)), status.SourceOverlapAlert(string(id))
	}
	st.RetainAlerts(status.SourceAlerts, srcs)
	st.RetainAlerts(status.SourceOverlapAlerts, overlaps)
}

// liveSources is the source Set in force, from boot: the writer's media
// roots and the refresher's sources. A build or rebuild publishes a Set
// whole, so a reader holding the old one keeps a consistent view until its
// next load. Before the first Active it holds none and lists no root.
type liveSources struct {
	refresh *mediarefresh.Refresher
	writer  *mediawrite.Writer
	store   *statedb.Store
	log     *slog.Logger
	set     atomic.Pointer[mediasource.Set]
}

// newLiveSources holds no Set yet and builds the writer over d with itself
// as Roots.
func newLiveSources(refresh *mediarefresh.Refresher, d mediawrite.Deps) *liveSources {
	log := d.Logger
	if log == nil {
		log = slog.Default()
	}
	l := &liveSources{refresh: refresh, store: d.Store, log: log}
	d.Roots = l
	l.writer = mediawrite.New(d)
	return l
}

// publish hands set to the refresher, whose sinks of removed sources and
// of restart have returned before set goes live, then makes set live and
// has the writer probe its roots. The feed position is read first, so a
// new sink rescans every root its source writes; a failed read starts new
// sinks at the head, losing only rescans the source's next scan recovers.
func (l *liveSources) publish(ctx context.Context, set *mediasource.Set, restart []media.SourceID) {
	var at mediarefresh.Position
	if d, err := l.store.Since(ctx, [16]byte{}, 0); err == nil {
		at = mediarefresh.Position{Epoch: d.Epoch, Rev: d.Rev}
	} else if ctx.Err() == nil {
		l.log.Warn("media sources: cannot read the change feed position; new sources' rescans start from the next write", "err", err)
	}
	l.refresh.ReloadSources(set, at, restart)
	l.set.Store(set)
	l.writer.RootsChanged()
}

func (l *liveSources) load() *mediasource.Set { return l.set.Load() }

// MediaRoots is the live Set's media roots; none before the first Set. A
// read the Set's replacement overtook is read again from the replacement:
// closing the replaced Set cuts its root-folder fills, so its answer may
// lack a root the writer would then take for unconfigured.
func (l *liveSources) MediaRoots(ctx context.Context) []string {
	for {
		set := l.load()
		if set == nil {
			return nil
		}
		roots := set.MediaRoots(ctx)
		if l.load() == set || ctx.Err() != nil {
			return roots
		}
	}
}

// scopes is the store half of a source's scope: the fingerprint key and
// the reconcile of an entry's fingerprints.
type scopes interface {
	FingerprintKey(context.Context) ([]byte, error)
	ReconcileScope(context.Context, media.SourceID, mediasource.Fingerprints) (statedb.ScopeChange, error)
}

var _ scopes = (*statedb.Store)(nil)

// mediaSources builds and rebuilds the Set it publishes to live, and runs
// the Scanner over it.
type mediaSources struct {
	orders mediasource.OrderJoin
	scopes scopes
	scan   *scan.Scanner
	log    *slog.Logger
	live   *liveSources
	deps   mediasource.Deps
	kinds  []mediasource.AdapterKind
	key    []byte
}

// newMediaSources builds the Set over a's sources, reconciles every
// source's scope in sc, publishes the Set to live and builds the Scanner
// over it with a's schedule; d's Schedule is ignored. The Scanner is not
// running. Reconciling at boot sees an edit made while subflux was stopped,
// or saved before a crash cut its reload short.
func newMediaSources(ctx context.Context, a *settings.Active, kinds []mediasource.AdapterKind, deps mediasource.Deps, orders mediasource.OrderJoin, sc scopes, d scan.Deps, live *liveSources) (*mediaSources, error) {
	set, err := mediasource.NewSet(kinds, a.Sources, deps, orders)
	if err != nil {
		return nil, err
	}
	log := deps.Logger
	if log == nil {
		log = slog.Default()
	}
	key, err := sc.FingerprintKey(ctx)
	if err != nil {
		set.Close()
		return nil, err
	}
	d.Schedule = a.Scan
	m := &mediaSources{orders: orders, scopes: sc, log: log, live: live, deps: deps, kinds: kinds, key: key}
	for i := range a.Sources {
		if _, err := m.reconcileScope(ctx, &a.Sources[i]); err != nil {
			set.Close()
			return nil, err
		}
	}
	m.scan = scan.New(d, set)
	live.publish(ctx, set, nil)
	return m, nil
}

// reconcileScope has the store judge cfg's scope by its fingerprints and
// reports whether it bumped.
func (m *mediaSources) reconcileScope(ctx context.Context, cfg *mediasource.Config) (bool, error) {
	change, err := m.scopes.ReconcileScope(ctx, cfg.ID, mediasource.EntryFingerprints(m.kinds, cfg, m.key))
	return change == statedb.ScopeBumped, err
}

// reloadSources publishes a Set rebuilt from cur's sources when they differ
// from old's. The Scanner stops the loops of removed, changed and rekeyed
// sources, and publish the sinks of removed and bumped ones, so no call of
// an old entry lands after the replacement is published. Each changed or
// rekeyed source's scope is reconciled first and every entry inherits the
// caches CompareEntry allows unless its scope bumped; the loops restart
// after, a bumped rekeyed one as changed. A NewSet refusal, which a parsed
// configuration cannot reach, keeps the old Set and logs ERROR.
func (m *mediaSources) reloadSources(ctx context.Context, old, cur *settings.Active) {
	if reflect.DeepEqual(old.Sources, cur.Sources) {
		return
	}
	set, err := mediasource.NewSet(m.kinds, cur.Sources, m.deps, m.orders)
	if err != nil {
		m.log.Error("media sources: the rebuilt set was refused; the previous one stays live", "err", err)
		return
	}
	prev := m.live.load()
	changed, rekeyed := changedSources(m.kinds, old.Sources, cur.Sources)
	m.scan.Reload(set, changed, rekeyed, func() []media.SourceID {
		bumped := m.reconcileEdited(ctx, cur.Sources, changed, rekeyed)
		set.Inherit(prev, bumped)
		m.live.publish(ctx, set, bumped)
		return bumped
	})
	if m.live.load() != set {
		set.Close()
		return
	}
	prev.Close()
}

// reconcileEdited reconciles the scope of each source of cfgs that changed
// or rekeyed names and answers the ones bumped. A failed reconcile counts
// as a bump and logs ERROR: the stored fingerprints stay, so the next boot
// judges the edit again.
func (m *mediaSources) reconcileEdited(ctx context.Context, cfgs []mediasource.Config, changed, rekeyed []media.SourceID) []media.SourceID {
	var bumped []media.SourceID
	for i := range cfgs {
		cfg := &cfgs[i]
		if !slices.Contains(rekeyed, cfg.ID) && !slices.Contains(changed, cfg.ID) {
			continue
		}
		b, err := m.reconcileScope(ctx, cfg)
		if err != nil && ctx.Err() == nil {
			m.log.Error("media sources: cannot record the source's scope; its state is read again", "source", cfg.ID, "err", err)
		}
		if b || err != nil {
			bumped = append(bumped, cfg.ID)
		}
	}
	return bumped
}

// reloadSchedule hands a changed scan section to the Scanner, which
// re-arms every loop and restarts none.
func (m *mediaSources) reloadSchedule(old, cur *settings.Active) {
	if cur.Scan != old.Scan {
		m.scan.SetSchedule(cur.Scan)
	}
}

// changedSources sorts cur's entries by their edit from old's entry with
// the same ID, in cur's order: changed holds the new and EntryChanged ones,
// rekeyed the EntryRekeyed ones. A removed or display-only edited entry is
// in neither, since Reload reads removals from the Set and a display-only
// edit reaches nothing the loop reads.
func changedSources(kinds []mediasource.AdapterKind, old, cur []mediasource.Config) (changed, rekeyed []media.SourceID) {
	for i := range cur {
		c := &cur[i]
		j := slices.IndexFunc(old, func(o mediasource.Config) bool { return o.ID == c.ID })
		if j < 0 {
			changed = append(changed, c.ID)
			continue
		}
		switch mediasource.CompareEntry(kinds, &old[j], c) {
		case mediasource.EntryChanged:
			changed = append(changed, c.ID)
		case mediasource.EntryRekeyed:
			rekeyed = append(rekeyed, c.ID)
		case mediasource.EntrySame, mediasource.EntryCosmetic:
		}
	}
	return changed, rekeyed
}

// sourcesLoop owns the media sources from the first Active snapshot on: it
// builds them then, runs their Scanner, and applies each later Active to
// them. Settings may first become Active after boot, from setup or a failed
// file, so the build waits for it.
type sourcesLoop struct {
	snapshot func() settings.Snapshot
	build    func(context.Context, *settings.Active) (*mediaSources, error)
	// wake is signalled after each settings commit; wakes coalesce, since
	// apply reads the latest snapshot.
	wake        chan struct{}
	beforeApply func(context.Context)
	cur         *mediaSources
	prev        settings.Active
}

// airedOrders is the Set's aired order join: SkyHook's orders over deps'
// client, with store serving the evidence and the policy in force.
func airedOrders(deps mediasource.Deps, store *statedb.Store) *seriesorder.Service {
	return seriesorder.New(skyhook.New(deps.HTTP, deps.Logger), store, deps.Logger)
}

// sourcesWiring is what the sources loop builds over and feeds. built, when
// set, is handed each Scanner the loop builds; beforeApply, when set, runs
// before each apply of a wake.
type sourcesWiring struct {
	orders      mediasource.OrderJoin
	snapshot    func() settings.Snapshot
	store       *statedb.Store
	status      *status.Store
	metrics     *obs.Metrics
	live        *liveSources
	built       func(*scan.Scanner)
	beforeApply func(context.Context)
	deps        mediasource.Deps
}

// newSourcesLoop wires the loop's builds: the Set over w's deps and orders
// published to w.live, the Scanner over w's store and status with its
// series registered in w's metrics.
func newSourcesLoop(w *sourcesWiring) *sourcesLoop {
	return &sourcesLoop{
		snapshot:    w.snapshot,
		wake:        make(chan struct{}, 1),
		beforeApply: w.beforeApply,
		build: func(ctx context.Context, a *settings.Active) (*mediaSources, error) {
			ms, err := newMediaSources(ctx, a, sourceKinds, w.deps, w.orders, w.store, scan.Deps{Store: w.store, Status: w.status, Logger: w.deps.Logger}, w.live)
			if err != nil {
				return nil, err
			}
			if err := w.metrics.Register(ms.scan.Collectors()...); err != nil {
				return nil, err
			}
			if w.built != nil {
				w.built(ms.scan)
			}
			return ms, nil
		},
	}
}

// signal is the change loop's applied: it never blocks.
func (l *sourcesLoop) signal() {
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// apply builds the sources on the first Active snapshot and reloads them
// from each later one; a snapshot that is not Active changes nothing. Only
// a build fails: at a programming fault or a store that cannot record the
// sources' scopes.
func (l *sourcesLoop) apply(ctx context.Context) error {
	a, ok := l.snapshot().Active()
	if !ok {
		return nil
	}
	if l.cur == nil {
		ms, err := l.build(ctx, &a)
		if err != nil {
			return err
		}
		l.cur = ms
	} else {
		l.cur.reloadSources(ctx, &l.prev, &a)
		l.cur.reloadSchedule(&l.prev, &a)
	}
	l.prev = a
	return nil
}

// run runs the Scanner once the sources are built and applies each wake
// until ctx ends, then waits for the Scanner's return and closes the live
// Set.
func (l *sourcesLoop) run(ctx context.Context) error {
	defer l.closeSet()
	scanned := make(chan error, 1)
	running := false
	for {
		if !running && l.cur != nil {
			running = true
			go func() { scanned <- l.cur.scan.Run(ctx) }()
		}
		select {
		case <-ctx.Done():
			if running {
				return <-scanned
			}
			return nil
		case err := <-scanned:
			return err
		case <-l.wake:
			if l.beforeApply != nil {
				l.beforeApply(ctx)
			}
			if err := l.apply(ctx); err != nil {
				return err
			}
		}
	}
}

func (l *sourcesLoop) closeSet() {
	if l.cur != nil {
		l.cur.live.load().Close()
	}
}
