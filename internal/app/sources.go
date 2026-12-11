package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/errtext"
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
	"github.com/cplieger/subflux/internal/tmdbcatalogue"
)

// sourceKinds are the media source adapters the binary registers.
var sourceKinds = []mediasource.AdapterKind{sonarr.Kind, radarr.Kind}

// registries are what settings parses each section with: the adapter kinds,
// the process's provider table, whose entries every engine shares, and the
// directory of the store at storePath.
func registries(t *providers.Table, storePath string) settings.Registries {
	return settings.Registries{StoreDir: filepath.Dir(storePath), Sources: sourceKinds, Providers: t.Entries}
}

// catalogueTimeout bounds a request on a catalogue's client; it sits above
// the longest per-request budget, Root's 60 s, so that budget's own error is
// the one a slow catalogue reports.
const catalogueTimeout = 90 * time.Second

// sourceDeps are the proxy and logger every source shares, and the store's
// directory at storePath, which no source folder may hold.
func sourceDeps(log *slog.Logger, storePath string, proxy proxyFunc) mediasource.Deps {
	return mediasource.Deps{Proxy: proxy, Logger: log, StateDir: filepath.Dir(storePath)}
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
	store   feedHead
	log     *slog.Logger
	set     atomic.Pointer[mediasource.Set]
	// mu orders publish and rescope, so a rescope never hands the
	// refresher a Set a publish replaced.
	mu sync.Mutex
}

// feedHead reads the change feed's position.
type feedHead interface {
	Since(ctx context.Context, epoch [16]byte, after uint64) (statedb.Delta, error)
}

// The feed position read's retries: a sink started from the zero Position
// skips every root written before its first read.
const (
	positionTries = 4
	positionWait  = time.Second
)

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
// has the writer probe its roots, then and whenever set's roots change.
// The feed position is read first, so a new sink rescans every root its
// source writes.
func (l *liveSources) publish(ctx context.Context, set *mediasource.Set, restart []media.SourceID) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.refresh.ReloadSources(set, l.position(ctx), restart)
	set.OnRootsChanged(l.writer.RootsChanged)
	l.set.Store(set)
	l.writer.RootsChanged()
}

// rescope restarts id's refresh sink from the feed position now, dropping
// the roots it held, after its scope bumped under the live Set.
func (l *liveSources) rescope(ctx context.Context, id media.SourceID) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if set := l.load(); set != nil {
		l.refresh.ReloadSources(set, l.position(ctx), []media.SourceID{id})
	}
}

// position is the feed position now, read up to positionTries times; past
// them it is the zero Position, whose sinks start at the head their first
// read finds, losing only rescans the sources' next scans recover.
func (l *liveSources) position(ctx context.Context) mediarefresh.Position {
	var err error
	for try := range positionTries {
		if try > 0 && !sleepCtx(ctx, positionWait) {
			break
		}
		var d statedb.Delta
		if d, err = l.store.Since(ctx, [16]byte{}, 0); err == nil {
			return mediarefresh.Position{Epoch: d.Epoch, Rev: d.Rev}
		}
	}
	if ctx.Err() == nil {
		l.log.Warn("could not read the change feed position for the media sources; new sources' rescans start from the next write", "err", errtext.Line(err), "error_type", errtext.Type(err))
	}
	return mediarefresh.Position{}
}

// sleepCtx waits d; false once ctx ends first.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (l *liveSources) load() *mediasource.Set { return l.set.Load() }

// RootOrigins is the live Set's origins of path; none before the first Set.
func (l *liveSources) RootOrigins(path string) []string {
	if set := l.load(); set != nil {
		return set.RootOrigins(path)
	}
	return nil
}

// MediaRoots is the live Set's media roots; none and incomplete before
// the first Set, whose sources are not known yet. A read the Set's
// replacement overtook is read again from the replacement: closing the
// replaced Set cuts its folder fills, so its answer may lack a root.
func (l *liveSources) MediaRoots(ctx context.Context) ([]string, bool) {
	for {
		set := l.load()
		if set == nil {
			return nil, false
		}
		roots, unknown := set.MediaRoots(ctx)
		if l.load() == set || ctx.Err() != nil {
			return roots, len(unknown) == 0
		}
	}
}

// scopes is the store half of a source's scope: the fingerprint key, the
// reconcile of an entry's fingerprints, and the roots of the current scope
// a catalogue change reads otherwise.
type scopes interface {
	FingerprintKey(context.Context) ([]byte, error)
	ReconcileScope(context.Context, media.SourceID, mediasource.Fingerprints) (statedb.ScopeChange, error)
	RereadRoots(context.Context, media.SourceID, media.Scheme) ([]mediasource.NativeRef, error)
}

var _ scopes = (*statedb.Store)(nil)

// forgetter is a catalogue's per-source memo, which a scope bump clears;
// *seriesorder.Service implements it.
type forgetter interface{ Forget(media.SourceID) }

var _ forgetter = (*seriesorder.Service)(nil)

// orderCatalogues answers the Set's order catalogues for a metadata
// section.
type orderCatalogues func(tmdbcatalogue.Config) []mediasource.OrderCatalogue

// mediaSources builds and rebuilds the Set it publishes to live, and runs
// the Scanner over it; orders are the catalogues the live Set joins with.
type mediaSources struct {
	catalogues orderCatalogues
	orders     atomic.Pointer[[]mediasource.OrderCatalogue]
	scopes     scopes
	scan       *scan.Scanner
	log        *slog.Logger
	live       *liveSources
	deps       mediasource.Deps
	kinds      []mediasource.AdapterKind
	key        []byte
}

// newMediaSources builds the Set over a's sources and the catalogues of a's
// metadata section, reconciles every source's scope in sc, publishes the Set
// to live and builds the Scanner over it with a's schedule; d's Schedule and
// Bumped are set here.
// The Scanner is not running. Reconciling at boot sees an edit made while
// subflux was stopped, or saved before a crash cut its reload short, and
// such a source walks at its first good probe.
func newMediaSources(ctx context.Context, a *settings.Active, kinds []mediasource.AdapterKind, deps mediasource.Deps, cats orderCatalogues, sc scopes, d scan.Deps, live *liveSources) (*mediaSources, error) {
	orders := cats(a.Metadata)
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
	m := &mediaSources{catalogues: cats, scopes: sc, log: log, live: live, deps: deps, kinds: kinds, key: key}
	m.orders.Store(&orders)
	d.Schedule, d.Bumped = a.Scan, m.confirmBumped
	var due []media.SourceID
	for i := range a.Sources {
		bumped, err := m.reconcileScope(ctx, &a.Sources[i])
		if err != nil {
			set.Close()
			return nil, err
		}
		if bumped {
			due = append(due, a.Sources[i].ID)
		}
	}
	m.scan = scan.New(d, set)
	m.scan.Rewalk(due)
	live.publish(ctx, set, nil)
	return m, nil
}

// confirmBumped is the Scanner's Bumped: a scope ConfirmScope bumped drops
// the source's order memos and restarts its refresh sink.
func (m *mediaSources) confirmBumped(ctx context.Context, id media.SourceID) {
	m.forget([]media.SourceID{id})
	m.live.rescope(ctx, id)
}

func (m *mediaSources) forget(ids []media.SourceID) {
	for _, c := range *m.orders.Load() {
		if f, ok := c.(forgetter); ok {
			for _, id := range ids {
				f.Forget(id)
			}
		}
	}
}

// reconcileScope has the store judge cfg's scope by its fingerprints and
// reports whether it bumped.
func (m *mediaSources) reconcileScope(ctx context.Context, cfg *mediasource.Config) (bool, error) {
	change, err := m.scopes.ReconcileScope(ctx, cfg.ID, mediasource.EntryFingerprints(m.kinds, cfg, m.key))
	return change == statedb.ScopeBumped, err
}

// reloadSources publishes a Set rebuilt from cur's sources and catalogues
// when either differs from old's or retired names a source, which restarts,
// its rows gone; else it re-probes the live Set. Loops and sinks of removed,
// edited and bumped sources stop before the Set goes live; each edited scope
// is reconciled first, inheritance follows CompareEntry, and a display-only
// edit walks again. A metadata edit has each source reread the roots TMDB's
// catalogue reads otherwise. A NewSet refusal keeps the old Set and logs
// ERROR. It reports whether cur is in force, false after a refusal or ctx's end.
func (m *mediaSources) reloadSources(ctx context.Context, old, cur *settings.Active, retired []media.SourceID) bool {
	before := slices.DeleteFunc(slices.Clone(old.Sources), func(c mediasource.Config) bool { return slices.Contains(retired, c.ID) })
	recatalogued := old.Metadata != cur.Metadata
	if len(before) == len(old.Sources) && reflect.DeepEqual(old.Sources, cur.Sources) && !recatalogued {
		m.live.load().Renew()
		return true
	}
	kept := m.orders.Load()
	if recatalogued {
		orders := m.catalogues(cur.Metadata)
		m.orders.Store(&orders)
	}
	set, err := mediasource.NewSet(m.kinds, cur.Sources, m.deps, *m.orders.Load())
	if err != nil {
		m.orders.Store(kept)
		m.log.Error("the rebuilt media source set was refused; the previous one stays live", "err", errtext.Line(err), "error_type", errtext.Type(err))
		return false
	}
	prev := m.live.load()
	e := changedSources(m.kinds, before, cur.Sources)
	m.scan.Reload(set, e.changed, e.rekeyed, func() []media.SourceID {
		bumped, err := m.reconcileEdited(ctx, cur.Sources, e.changed, e.rekeyed)
		if err != nil {
			return nil
		}
		for _, id := range retired {
			if slices.Contains(e.changed, id) && !slices.Contains(bumped, id) {
				bumped = append(bumped, id)
			}
		}
		m.forget(bumped)
		set.Inherit(prev, bumped)
		m.live.publish(ctx, set, bumped)
		return bumped
	})
	if m.live.load() != set {
		m.orders.Store(kept)
		set.Close()
		return false
	}
	prev.Close()
	m.scan.Rewalk(e.cosmetic)
	if recatalogued {
		m.reread(ctx, cur.Sources, media.TMDB)
	}
	return true
}

// reread queues for each of cfgs' next change batch the roots a change to
// scheme's catalogue reads otherwise; a source whose roots the store cannot
// list reads them at its next whole pass.
func (m *mediaSources) reread(ctx context.Context, cfgs []mediasource.Config, scheme media.Scheme) {
	for i := range cfgs {
		id := cfgs[i].ID
		refs, err := m.scopes.RereadRoots(ctx, id, scheme)
		if err != nil {
			if ctx.Err() == nil {
				m.log.Warn("could not list the series a catalogue change reads again; the source's next full scan reads them", "source", id, "err", errtext.Line(err), "error_type", errtext.Type(err))
			}
			continue
		}
		m.scan.Reread(id, refs)
	}
}

// The reconcile retry: a store that cannot write holds the reload, the
// edited sources unpublished, until it can or the process stops.
const (
	reconcileRetryFloor = time.Second
	reconcileRetryMax   = 30 * time.Second
)

// reconcileEdited reconciles the scope of each source of cfgs that changed
// or rekeyed names and answers the ones bumped. A reconcile the store fails
// to commit logs ERROR and is retried on a doubling wait, so no entry is
// published over rows of the entry it replaced; the error is ctx's once it
// ends.
func (m *mediaSources) reconcileEdited(ctx context.Context, cfgs []mediasource.Config, changed, rekeyed []media.SourceID) ([]media.SourceID, error) {
	var bumped []media.SourceID
	for i := range cfgs {
		cfg := &cfgs[i]
		if !slices.Contains(rekeyed, cfg.ID) && !slices.Contains(changed, cfg.ID) {
			continue
		}
		b, err := m.reconcileRetrying(ctx, cfg)
		if err != nil {
			return nil, err
		}
		if b {
			bumped = append(bumped, cfg.ID)
		}
	}
	return bumped, nil
}

// reconcileRetrying is reconcileScope retried while the store fails to
// commit. Any other error counts as a bump and ends it, so the reload
// finishes: ErrSourceInactive means a later activation removed the source
// and its rows, which the next wake applies, and a damaged scope row is
// not repaired by waiting.
func (m *mediaSources) reconcileRetrying(ctx context.Context, cfg *mediasource.Config) (bool, error) {
	for wait := reconcileRetryFloor; ; wait = min(2*wait, reconcileRetryMax) {
		b, err := m.reconcileScope(ctx, cfg)
		switch {
		case err == nil:
			return b, nil
		case ctx.Err() != nil:
			return false, ctx.Err()
		case !errors.Is(err, statedb.ErrCommit):
			m.log.Error("could not judge the media source's scope; it restarts under a new one", "source", cfg.ID, "err", errtext.Line(err), "error_type", errtext.Type(err))
			return true, nil
		}
		m.log.Error("could not record the media source's scope; the edit waits for the store", "source", cfg.ID, "retry_in", wait, "err", errtext.Line(err), "error_type", errtext.Type(err))
		if !sleepCtx(ctx, wait) {
			return false, ctx.Err()
		}
	}
}

// reloadSchedule hands a changed scan section to the Scanner, which
// re-arms every loop and restarts none.
func (m *mediaSources) reloadSchedule(old, cur *settings.Active) {
	if cur.Scan != old.Scan {
		m.scan.SetSchedule(cur.Scan)
	}
}

// edits are cur's entries sorted by their edit from old's entry with the
// same ID, in cur's order: changed holds the new and EntryChanged ones,
// rekeyed the EntryRekeyed ones and cosmetic the EntryCosmetic ones. A
// removed entry is in none, since Reload reads removals from the Set; a
// display-only edit reaches nothing the loop reads, only stored links.
type edits struct{ changed, rekeyed, cosmetic []media.SourceID }

func changedSources(kinds []mediasource.AdapterKind, old, cur []mediasource.Config) edits {
	var e edits
	for i := range cur {
		c := &cur[i]
		j := slices.IndexFunc(old, func(o mediasource.Config) bool { return o.ID == c.ID })
		if j < 0 {
			e.changed = append(e.changed, c.ID)
			continue
		}
		switch mediasource.CompareEntry(kinds, &old[j], c) {
		case mediasource.EntryChanged:
			e.changed = append(e.changed, c.ID)
		case mediasource.EntryRekeyed:
			e.rekeyed = append(e.rekeyed, c.ID)
		case mediasource.EntryCosmetic:
			e.cosmetic = append(e.cosmetic, c.ID)
		case mediasource.EntrySame:
		}
	}
	return e
}

// retirements are the sources each activation removed, until the sources
// loop takes them: its wakes coalesce, so a removal and re-addition both
// committed before one wake look like an edit of a source whose rows the
// removal already deleted.
type retirements struct {
	last    []media.SourceID
	ids     []media.SourceID
	mu      sync.Mutex
	started bool
}

// activated records an activation of ids; nil r records nothing.
func (r *retirements) activated(ids []media.SourceID) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range r.last {
		if r.started && !slices.Contains(ids, id) && !slices.Contains(r.ids, id) {
			r.ids = append(r.ids, id)
		}
	}
	r.last, r.started = slices.Clone(ids), true
}

// take answers and clears the sources removed since the last take.
func (r *retirements) take() []media.SourceID {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	ids := r.ids
	r.ids = nil
	return ids
}

// restore puts back ids a take answered, for a reload that did not apply.
func (r *retirements) restore(ids []media.SourceID) {
	if r == nil || len(ids) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range ids {
		if !slices.Contains(r.ids, id) {
			r.ids = append(r.ids, id)
		}
	}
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
	retired     *retirements
	cur         *mediaSources
	prev        settings.Active
}

// catalogues answers the Set's order catalogues: TVDB's over SkyHook, built
// once, and TMDB's with the metadata section's token, none without one;
// store serves the evidence and the policy in force.
func catalogues(deps mediasource.Deps, store *statedb.Store) orderCatalogues {
	tvdb := seriesorder.New(seriesorder.SkyHook(skyhook.New(&http.Client{Timeout: catalogueTimeout}, deps.Proxy, deps.Logger)), store, deps.Logger)
	return func(md tmdbcatalogue.Config) []mediasource.OrderCatalogue {
		if md.Token() == "" {
			return []mediasource.OrderCatalogue{tvdb}
		}
		tmdb := tmdbcatalogue.New(&http.Client{Timeout: catalogueTimeout}, deps.Proxy, md.Token(), deps.Logger)
		return []mediasource.OrderCatalogue{tvdb, seriesorder.New(tmdb, store, deps.Logger)}
	}
}

// sourcesWiring is what the sources loop builds over and feeds. built, when
// set, is handed each Scanner the loop builds; beforeApply, when set, runs
// before each apply of a wake.
type sourcesWiring struct {
	snapshot    func() settings.Snapshot
	store       *statedb.Store
	status      *status.Store
	metrics     *obs.Metrics
	live        *liveSources
	built       func(*scan.Scanner)
	beforeApply func(context.Context)
	retired     *retirements
	orders      orderCatalogues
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
		retired:     w.retired,
		build: func(ctx context.Context, a *settings.Active) (*mediaSources, error) {
			ms, err := newMediaSources(ctx, a, sourceKinds, w.deps, w.orders, w.store, scan.Deps{Store: w.store, Status: w.status, Logger: w.deps.Logger}, w.live)
			if err != nil {
				return nil, err
			}
			if err := w.metrics.Register(ms.scan.Collectors()...); err != nil {
				ms.live.load().Close()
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
// sources' scopes. A reload that does not apply leaves prev and the taken
// retirements, so the next snapshot's diff still holds its edits.
func (l *sourcesLoop) apply(ctx context.Context) error {
	a, ok := l.snapshot().Active()
	if !ok {
		return nil
	}
	return l.applyActive(ctx, &a)
}

func (l *sourcesLoop) applyActive(ctx context.Context, a *settings.Active) error {
	retired := l.retired.take()
	if l.cur == nil {
		ms, err := l.build(ctx, a)
		if err != nil {
			return err
		}
		l.cur = ms
	} else {
		if !l.cur.reloadSources(ctx, &l.prev, a, retired) {
			l.retired.restore(retired)
			return nil
		}
		l.cur.reloadSchedule(&l.prev, a)
	}
	l.prev = *a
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
