package app

import (
	"context"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediarefresh"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/radarr"
	"github.com/cplieger/subflux/internal/mediasource/sonarr"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/scan"
	"github.com/cplieger/subflux/internal/seriesorder"
	"github.com/cplieger/subflux/internal/skyhook"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/tmdbcatalogue"
)

// sourceKinds are the media source adapters the binary registers.
var sourceKinds = []mediasource.AdapterKind{sonarr.Kind, radarr.Kind}

// catalogueTimeout bounds a request on a catalogue's client; it sits above
// the longest per-request budget, Root's 60 s, so that budget's own error is
// the one a slow catalogue reports.
const catalogueTimeout = 90 * time.Second

// sourceDeps are the proxy and logger every source shares, and the store's
// directory at storePath, which no source folder may hold.
func sourceDeps(log *slog.Logger, storePath string, proxy proxyFunc) mediasource.Deps {
	return mediasource.Deps{Proxy: proxy, Logger: log, StateDir: filepath.Dir(storePath)}
}

// retainSources configures ids as the source subject, so a removed
// source's conditions never outlive it.
func retainSources(st *status.Store, ids []media.SourceID) {
	s := make([]string, len(ids))
	for i, id := range ids {
		s[i] = string(id)
	}
	st.Configure(status.SubjectSource, s)
}

// liveSources is the source Set in force, from boot: the writer's media
// roots and the refresher's sources. A build or rebuild publishes a Set
// whole, so a reader holding the old one keeps a consistent view until its
// next load. Before the first Active it holds none and lists no root.
type liveSources struct {
	refresh *mediarefresh.Refresher
	writer  *mediawrite.Writer
	set     atomic.Pointer[mediasource.Set]
	// keyless says that a source that is on is not in the Set, since its key does not open.
	keyless atomic.Bool
	// mu orders publish and rescope, so a rescope never hands the
	// refresher a Set a publish replaced.
	mu sync.Mutex
}

// newLiveSources holds no Set yet and builds the writer over d with itself
// as Roots.
func newLiveSources(refresh *mediarefresh.Refresher, d mediawrite.Deps) *liveSources {
	l := &liveSources{refresh: refresh}
	d.Roots = l
	l.writer = mediawrite.New(d)
	return l
}

// publish hands set to the refresher, whose sinks of removed sources and
// of restart have returned before set goes live, then makes set live and
// has the writer probe its roots, then and whenever set's roots change.
// So a new sink hears of every root its source writes.
func (l *liveSources) publish(set *mediasource.Set, restart []media.SourceID) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.refresh.ReloadSources(set, restart)
	set.OnRootsChanged(l.writer.RootsChanged)
	l.set.Store(set)
	l.writer.RootsChanged()
}

// rescope restarts id's refresh sink, dropping the roots it held, after its
// scope bumped under the live Set.
func (l *liveSources) rescope(id media.SourceID) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if set := l.load(); set != nil {
		l.refresh.ReloadSources(set, []media.SourceID{id})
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

// reachable is MediaRoots with the sources whose folders are not known.
func (l *liveSources) reachable(ctx context.Context) ([]string, []media.SourceID) {
	return l.load().MediaRoots(ctx)
}

// MediaRoots is the live Set's media roots, incomplete while a source has no key that
// opens; none and incomplete before the first Set, whose sources are not known yet. A read the Set's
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
			return roots, len(unknown) == 0 && !l.keyless.Load()
		}
	}
}

// forgetter is a catalogue's per-source memo, which another install clears;
// *seriesorder.Service implements it.
type forgetter interface{ Forget(media.SourceID) }

var _ forgetter = (*seriesorder.Service)(nil)

// catalogues answers the Set's order catalogues: tvdb, built once, and TMDB's
// with token, none without one.
func catalogues(tvdb *seriesorder.Service, deps mediasource.Deps, store *statedb.Store) func(masked.Secret) []mediasource.OrderCatalogue {
	return func(token masked.Secret) []mediasource.OrderCatalogue {
		if token.IsZero() {
			return []mediasource.OrderCatalogue{tvdb}
		}
		return []mediasource.OrderCatalogue{tvdb, seriesorder.New(tmdb(deps, token), store, deps.Logger)}
	}
}

func tmdb(deps mediasource.Deps, token masked.Secret) *tmdbcatalogue.Reader {
	return tmdbcatalogue.New(&http.Client{Timeout: catalogueTimeout}, deps.Proxy, token.Reveal(), deps.Logger)
}

// newTVDB is TVDB's catalogue, over SkyHook.
func newTVDB(deps mediasource.Deps, store *statedb.Store) *seriesorder.Service {
	return seriesorder.New(seriesorder.SkyHook(skyhook.New(&http.Client{Timeout: catalogueTimeout}, deps.Proxy, deps.Logger)), store, deps.Logger)
}

// usable are the sources of rows that can be read: on, with a key, and with
// nothing this version refuses.
func usable(rows []statedb.SourceRow) []statedb.SourceRow {
	return slices.DeleteFunc(slices.Clone(rows), func(r statedb.SourceRow) bool { return !r.Enabled || unusable(&r) != "" })
}

func keyless(rows []statedb.SourceRow) bool {
	return slices.ContainsFunc(rows, func(r statedb.SourceRow) bool { return r.Enabled && r.Key != settings.Usable })
}

// unusable is why a source that is on cannot be read, "" when it can.
func unusable(r *statedb.SourceRow) health.Text {
	switch {
	case r.Key != settings.Usable:
		return status.CauseKeyAgain
	case len(r.Check(sourceKinds)) > 0:
		return status.CauseSetting
	}
	return ""
}

// mediaSources is the live Set of the sources and the Scanner over it.
type mediaSources struct {
	catalogues func(masked.Secret) []mediasource.OrderCatalogue
	orders     atomic.Pointer[[]mediasource.OrderCatalogue]
	store      *statedb.Store
	scan       *scan.Scanner
	log        *slog.Logger
	live       *liveSources
	alerts     *status.Store
	deps       mediasource.Deps
	// rows, token and schedule are the ones in force.
	rows     []statedb.SourceRow
	token    masked.Secret
	schedule mediasource.Schedule
}

// newMediaSources publishes the Set of first's sources to live, and builds the
// Scanner over it.
func newMediaSources(d *mediaSources, first *stored) (*mediaSources, error) {
	d.rows, d.token, d.schedule = usable(first.sources), first.library.TMDBToken, first.library.Schedule
	d.live.keyless.Store(keyless(first.sources))
	orders := d.catalogues(d.token)
	d.orders.Store(&orders)
	set, err := d.build(d.rows)
	if err != nil {
		return nil, err
	}
	d.scan = scan.New(scan.Deps{Store: scan.Library{Store: d.store}, Status: d.alerts, Logger: d.log, Schedule: d.schedule, Bumped: d.moved}, set)
	d.live.publish(set, nil)
	return d, nil
}

// build is a Set of rows, all of them usable.
func (m *mediaSources) build(rows []statedb.SourceRow) (*mediasource.Set, error) {
	configs := make([]mediasource.Config, len(rows))
	for i := range rows {
		configs[i] = rows[i].Config
	}
	return mediasource.NewSet(sourceKinds, configs, m.deps, *m.orders.Load())
}

// moved is the Scanner's Bumped: a source that turned out to be another install
// drops its order memos and restarts its refresh sink.
func (m *mediaSources) moved(_ context.Context, id media.SourceID) {
	m.forget([]media.SourceID{id})
	m.live.rescope(id)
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

// edits sorts the sources of cur by what happened to them since old: anew are
// those there were not or that are read anew, doubted those that may be another
// install, and linked those with another public address alone.
type edits struct {
	anew, doubted, linked []media.SourceID
	// saved says that some were saved as they were, which asks them again.
	saved bool
}

func editsOf(old, cur []statedb.SourceRow) (e edits) {
	for i := range cur {
		c := &cur[i]
		j := slices.IndexFunc(old, func(o statedb.SourceRow) bool { return o.ID == c.ID })
		switch {
		case j < 0:
			e.anew = append(e.anew, c.ID)
		case old[j].Number != c.Number && c.Pending && mediasource.Compare(&old[j].Config, &c.Config) == mediasource.EditConnection:
			e.doubted = append(e.doubted, c.ID)
		case old[j].Number != c.Number:
			e.anew = append(e.anew, c.ID)
		case old[j].PublicURL != c.PublicURL:
			e.linked = append(e.linked, c.ID)
		default:
			e.saved = e.saved || old[j].Tag != c.Tag
		}
	}
	return e
}

func (e *edits) none(old, cur []statedb.SourceRow) bool {
	return len(e.anew)+len(e.doubted)+len(e.linked) == 0 && len(old) == len(cur)
}

// apply puts next's sources, their schedule and the TMDB token in force. The
// loops of removed and changed sources have stopped before the new Set goes
// live. On an error the Set before stays.
func (m *mediaSources) apply(ctx context.Context, next *stored) error {
	if !next.library.Schedule.Equal(m.schedule) {
		m.scan.SetSchedule(next.library.Schedule) // first, so that nothing new waits for the old hour
		if err := m.store.MoveWaiting(ctx, next.library.Schedule.Later(time.Now())); err != nil {
			return err
		}
		m.schedule = next.library.Schedule
	}
	rows := usable(next.sources)
	e, recatalogued := editsOf(m.rows, rows), !m.token.Equal(next.library.TMDBToken)
	m.report(next.sources)
	m.live.keyless.Store(keyless(next.sources))
	for i := range rows {
		if c := &rows[i]; !slices.ContainsFunc(m.rows, func(o statedb.SourceRow) bool { return o.ID == c.ID && o.Tag == c.Tag }) {
			sendAgain(ctx, m.deps.Keys, mediasource.KeyKind, string(c.ID), c.APIKey)
		}
	}
	if e.none(m.rows, rows) && !recatalogued {
		m.rows = rows
		if e.saved {
			m.live.load().Renew()
		}
		return nil
	}
	kept := m.orders.Load()
	if recatalogued {
		orders := m.catalogues(next.library.TMDBToken)
		m.orders.Store(&orders)
	}
	set, err := m.build(rows)
	if err != nil {
		m.orders.Store(kept)
		return err
	}
	prev := m.live.load()
	m.scan.Reload(set, e.anew, e.doubted, func() []media.SourceID {
		m.forget(e.anew)
		set.Inherit(prev, e.anew)
		m.live.publish(set, e.anew)
		return nil
	})
	if m.live.load() != set {
		m.orders.Store(kept)
		set.Close()
		return errtext.New("the scanner has stopped")
	}
	prev.Close()
	m.rows, m.token = rows, next.library.TMDBToken
	m.scan.Rewalk(e.linked)
	if recatalogued {
		m.reread(ctx, media.TMDB)
	}
	return nil
}

// report raises the condition of each source of rows that is on and cannot be
// read; the Scanner reports the others'.
func (m *mediaSources) report(rows []statedb.SourceRow) {
	var ids []media.SourceID
	for i := range rows {
		if rows[i].Enabled {
			ids = append(ids, rows[i].ID)
		}
	}
	retainSources(m.alerts, ids)
	for i := range rows {
		if r := &rows[i]; r.Enabled {
			if why := unusable(r); why != "" {
				var facts health.Facts
				facts.SetText(status.FactCause, why)
				facts.SetNumber(status.FactOtherCount, 0)
				m.alerts.Report(status.CodeSource, string(r.ID), true, facts)
			}
		}
	}
}

// reread queues for each source's next change batch the roots a change to
// scheme's catalogue reads otherwise; a source whose roots the store cannot
// list reads them at its next whole pass.
func (m *mediaSources) reread(ctx context.Context, scheme media.Scheme) {
	for i := range m.rows {
		id := m.rows[i].ID
		refs, err := m.store.RereadRoots(ctx, id, scheme)
		if err != nil {
			if ctx.Err() == nil {
				m.log.Warn("source.series.unlisted", "detail", "could not list the series a catalogue change reads again; the source's next full scan reads them", "source_id", id, "error", errtext.Line(err), "", errtext.Detail(err))
			}
			continue
		}
		m.scan.Reread(id, refs)
	}
}
