package app

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/core/slogx/capture"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/measure/v3"
	"github.com/cplieger/go/sqlitestore"
	sections "github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/subflux/internal/keygate"
	"github.com/cplieger/subflux/internal/keygate/keygatetest"
	"github.com/cplieger/subflux/internal/language/languagetest"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediarefresh"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/arr/arrtest"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/statedb/statedbtest"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
)

// tvdbOnly answers for every token the catalogue placing each TVDB episode at
// its own place.
func tvdbOnly(masked.Secret) []mediasource.OrderCatalogue { return sourcetest.TVDBPlaces() }

// addSource stores a source that is on, with the key arrtest.Key.
func addSource(t *testing.T, db *statedb.Store, id media.SourceID, kind, url string) {
	t.Helper()
	if err := db.Change(t.Context(), "add a source of a test", func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, err := db.AddSource(ctx, tx, &mediasource.Config{ID: id, Type: kind, URL: url, APIKey: masked.NewSecret(arrtest.Key), Enabled: true})
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// saveSource saves id with edit's change.
func saveSource(t *testing.T, db *statedb.Store, id media.SourceID, edit func(*mediasource.Config)) {
	t.Helper()
	all, err := db.Sources(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(all, func(r statedb.SourceRow) bool { return r.ID == id })
	c := all[i].Config
	edit(&c)
	if err := db.Change(t.Context(), "save a source of a test", func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, _, err := db.SaveSource(ctx, tx, statedb.Seen{Tag: all[i].Tag}, &c, nil)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func newKey(c *mediasource.Config) { c.APIKey = masked.NewSecret("another key") }

// storedSources are db's sources beside v.
func storedSources(t *testing.T, db *statedb.Store, v settings.Values) *stored {
	t.Helper()
	all, err := db.Sources(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return &stored{library: v, sources: all}
}

func TestEditsOf(t *testing.T) {
	row := func(id string, number int64, tag string, edit ...func(*statedb.SourceRow)) statedb.SourceRow {
		r := statedb.SourceRow{
			ID: media.SourceID(id), Type: "sonarr", URL: "http://" + id, APIKey: masked.NewSecret("k"), Number: number, Enabled: true,
			Tag: tag, Key: sections.Usable,
		}
		for _, e := range edit {
			e(&r)
		}
		return r
	}
	pending := func(r *statedb.SourceRow) { r.Pending, r.APIKey = true, masked.NewSecret("k2") }
	was := []statedb.SourceRow{row("tv", 1, "a"), row("films", 2, "b")}
	for _, c := range []struct {
		name string
		cur  []statedb.SourceRow
		want edits
		none bool
	}{
		{"unchanged", was, edits{}, true},
		{"added", append(slices.Clone(was), row("anime", 3, "c")), edits{anew: []media.SourceID{"anime"}}, false},
		{"removed", was[:1], edits{}, false},
		{"saved as it was", []statedb.SourceRow{row("tv", 1, "z"), was[1]}, edits{saved: true}, true},
		{"another key of an install that tells which one it is", []statedb.SourceRow{row("tv", 4, "z", pending), was[1]}, edits{doubted: []media.SourceID{"tv"}}, false},
		{"another key of one that does not", []statedb.SourceRow{row("tv", 4, "z", pending, func(r *statedb.SourceRow) { r.Pending = false }), was[1]}, edits{anew: []media.SourceID{"tv"}}, false},
		{"other paths beside another key", []statedb.SourceRow{row("tv", 4, "z", pending, func(r *statedb.SourceRow) {
			r.PathMappings = []mediasource.PathMapping{{From: "/a", To: "/b"}}
		}), was[1]}, edits{anew: []media.SourceID{"tv"}}, false},
		{"another public address", []statedb.SourceRow{row("tv", 1, "z", func(r *statedb.SourceRow) { r.PublicURL = "https://tv.example" }), was[1]}, edits{linked: []media.SourceID{"tv"}}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := editsOf(was, c.cur)
			if !slices.Equal(e.anew, c.want.anew) || !slices.Equal(e.doubted, c.want.doubted) || !slices.Equal(e.linked, c.want.linked) || e.saved != c.want.saved {
				t.Errorf("editsOf = %+v; want %+v", e, c.want)
			}
			if got := e.none(was, c.cur); got != c.none {
				t.Errorf("none = %v; want %v", got, c.none)
			}
		})
	}
}

// sourcesRig is a mediaSources over the stored fake sources a and b, which share
// one library whose one root folder is /media.
type sourcesRig struct {
	m    *mediaSources
	db   *statedb.Store
	fake *sourcetest.Fake
	lib  *sourcetest.Library
	logs *capture.Recorder
	jobs *status.Store
	reg  *measure.Registry
	// refuse makes every new adapter fail, which no check of a save sees.
	refuse atomic.Bool
	sched  mediasource.Schedule
}

var rigSchedule = mediasource.Schedule{Change: time.Minute, Whole: 24 * time.Hour}

// newIdleSourcesRig is the rig with its Scanner not running; wrap, when
// set, is the adapter each source gets in place of the fake it is handed.
func newIdleSourcesRig(t *testing.T, wrap func(*sourcetest.Fake) mediasource.Adapter) *sourcesRig {
	t.Helper()
	r := &sourcesRig{lib: &sourcetest.Library{}, db: statedbtest.Open(t), sched: rigSchedule}
	r.lib.SetFolders([]string{"/media"})
	r.fake = sourcetest.NewFake(r.lib, mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Movie: {Changes: true}}, Folders: true})
	var ad mediasource.Adapter = r.fake
	if wrap != nil {
		ad = wrap(r.fake)
	}
	kind := sourcetest.FakeKind("fake", r.fake)
	kind.New = func(_ mediasource.Config, d mediasource.Deps) (mediasource.Adapter, error) {
		if r.refuse.Load() && d.Logger != nil {
			return nil, errors.New("no adapter")
		}
		return ad, nil
	}
	shorten(t, &sourceKinds, []mediasource.AdapterKind{kind})
	if err := r.db.Activate(t.Context(), statedb.Activation{Languages: languagetest.Policy(t, "en")}); err != nil {
		t.Fatal(err)
	}
	addSource(t, r.db, "a", "fake", "http://a")
	addSource(t, r.db, "b", "fake", "http://b")
	var err error
	if r.jobs, err = status.New(t.Context(), statustest.NewMemPersister()); err != nil {
		t.Fatal(err)
	}
	r.m = r.boot(t)
	return r
}

// boot builds a mediaSources over the rig's store, as a process start does.
func (r *sourcesRig) boot(t *testing.T) *mediaSources {
	t.Helper()
	log, logs := capture.New()
	live := newLiveSources(mediarefresh.New(mediarefresh.Deps{Store: r.db, Logger: log}), mediawrite.Deps{Store: r.db, Alerts: r.jobs, Policy: r.db.Policy, Logger: log})
	m, err := newMediaSources(&mediaSources{catalogues: tvdbOnly, store: r.db, log: log, live: live, alerts: r.jobs, deps: mediasource.Deps{Logger: log, Keys: keygate.New(&keygatetest.Store{}, log)}}, r.now(t))
	if err != nil {
		t.Fatal(err)
	}
	r.logs, r.reg = logs, measure.NewRegistry("subflux")
	r.reg.MustRegister(m.scan.Collectors()...)
	return m
}

// now is what is stored.
func (r *sourcesRig) now(t *testing.T) *stored {
	t.Helper()
	return storedSources(t, r.db, settings.Values{Schedule: r.sched})
}

// run runs r's Scanner until the test ends.
func (r *sourcesRig) run(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- r.m.scan.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run = %v", err)
		}
	})
	synctest.Wait()
}

// newSourcesRig is newIdleSourcesRig over the plain fake with its Scanner
// running until the test ends.
func newSourcesRig(t *testing.T) *sourcesRig {
	t.Helper()
	r := newIdleSourcesRig(t, nil)
	r.run(t)
	return r
}

// runningRig is newIdleSourcesRig over wrap with its Scanner running until
// the test ends, past both sources' boot walks.
func runningRig(t *testing.T, wrap func(*sourcetest.Fake) mediasource.Adapter) *sourcesRig {
	t.Helper()
	r := newIdleSourcesRig(t, wrap)
	r.run(t)
	time.Sleep(time.Minute)
	synctest.Wait()
	return r
}

func (r *sourcesRig) save(t *testing.T, id media.SourceID, edit func(*mediasource.Config)) {
	t.Helper()
	saveSource(t, r.db, id, edit)
}

// apply puts what is stored in force.
func (r *sourcesRig) apply(t *testing.T) {
	t.Helper()
	if err := r.m.apply(t.Context(), r.now(t)); err != nil {
		t.Fatal(err)
	}
	synctest.Wait()
}

// series answers the scan families' samples by name and source label, the
// interval's under "".
func (r *sourcesRig) series(t *testing.T) map[string]map[string]float64 {
	t.Helper()
	fams, err := r.reg.Gather(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]float64{}
	for _, f := range fams {
		out[f.Name] = map[string]float64{}
		for _, s := range f.Samples {
			label := ""
			if len(s.Labels) > 0 {
				label = s.Labels[0].Value
			}
			out[f.Name][label] = s.Value
		}
	}
	return out
}

// scanDeadline counts from the last complete scan of a source or its loop's start.
const scanDeadline = "subflux_scan_deadline_timestamp_seconds"

func TestScanChangeCallsSetScheduleOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newSourcesRig(t)
		set, before := r.m.live.load(), r.series(t)[scanDeadline]
		time.Sleep(10 * time.Second)
		r.sched = mediasource.Schedule{Change: 2 * time.Minute, Whole: 12 * time.Hour}
		r.apply(t)
		got := r.series(t)
		if r.m.live.load() != set {
			t.Error("a scan-only edit published a new Set")
		}
		for src := range before {
			before[src] -= 2 * (rigSchedule.Whole - 12*time.Hour).Seconds()
		}
		if !maps.Equal(got[scanDeadline], before) {
			t.Errorf("the deadlines are %v, want %v, by 12h from the same starts", got[scanDeadline], before)
		}
	})
}

// answeringAs makes the rig's fake probe answer instance, before the Set's
// first probe.
func answeringAs(instance string) func(*sourcetest.Fake) mediasource.Adapter {
	return func(f *sourcetest.Fake) mediasource.Adapter {
		f.SetProbe(mediasource.Probe{Version: "fake", Instance: instance, Capabilities: mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Movie: {Changes: true}}, Folders: true}})
		return f
	}
}

// cursorOf answers whether the store holds a cursor for id.
func (r *sourcesRig) cursorOf(t *testing.T, id media.SourceID) bool {
	t.Helper()
	_, ok, err := r.db.SourceCursor(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

// Other paths restart their source's loop; another address the probe proves
// reaches the same install keeps the loop, the cursor and the titles.
func TestApplyRestartsChangedOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := runningRig(t, answeringAs("i1"))
		set, before := r.m.live.load(), r.series(t)[scanDeadline]
		if !r.cursorOf(t, "b") {
			t.Fatal("b's boot walk stored no cursor")
		}
		time.Sleep(10 * time.Second)
		r.save(t, "a", func(c *mediasource.Config) {
			c.PathMappings = []mediasource.PathMapping{{From: "/films", To: "/media"}}
		})
		r.save(t, "b", func(c *mediasource.Config) { c.URL = "http://b2" })
		r.apply(t)
		got := r.series(t)
		if r.m.live.load() == set {
			t.Error("a sources edit kept the old Set")
		}
		if got[scanDeadline]["a"] <= before["a"] {
			t.Errorf("a's series %v, want a restart after %v", got[scanDeadline]["a"], before["a"])
		}
		if got[scanDeadline]["b"] != before["b"] {
			t.Errorf("b's series %v, want the kept loop's %v", got[scanDeadline]["b"], before["b"])
		}
		if !r.cursorOf(t, "b") {
			t.Error("an address edit to the same instance dropped b's cursor")
		}
	})
}

// Under another address or key nothing proves that a source which tells no
// install reaches the same data, so its loop restarts and walks.
func TestRekeyWithoutInstanceRestarts(t *testing.T) {
	for name, edit := range map[string]func(*mediasource.Config){
		"address": func(c *mediasource.Config) { c.URL = "http://b2" },
		"key":     newKey,
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := runningRig(t, nil)
				before := r.series(t)[scanDeadline]
				time.Sleep(10 * time.Second)
				r.save(t, "b", edit)
				r.apply(t)
				got := r.series(t)[scanDeadline]
				if got["b"] <= before["b"] {
					t.Errorf("b's series %v, want a restart after %v", got["b"], before["b"])
				}
				if got["a"] != before["a"] {
					t.Errorf("a's series %v, want the untouched %v", got["a"], before["a"])
				}
			})
		})
	}
}

// Another public address walks its source again, so stored links follow it, and
// keeps its cursor, its titles and its folders.
func TestPublicAddressRewalks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := runningRig(t, nil)
		before := r.series(t)[scanDeadline]
		if got := rootsOnly(r.m.live.load().MediaRoots(t.Context())); !slices.Equal(got, []string{"/media"}) {
			t.Fatalf("MediaRoots = %v, want [/media]", got)
		}
		time.Sleep(10 * time.Second)
		r.fake.Fail("Folders", &mediasource.SourceError{Cause: mediasource.Unreachable})
		r.save(t, "b", func(c *mediasource.Config) { c.PublicURL = "https://b.example" })
		r.apply(t)
		got := r.series(t)[scanDeadline]
		if got["b"] <= before["b"] || got["a"] != before["a"] {
			t.Errorf("series %v after b's public address edit, want b walked and a kept from %v", got, before)
		}
		if !r.cursorOf(t, "b") {
			t.Error("a public address edit dropped b's cursor")
		}
		if roots := rootsOnly(r.m.live.load().MediaRoots(t.Context())); !slices.Equal(roots, []string{"/media"}) {
			t.Errorf("MediaRoots after a public address edit with the source down = %v, want the cached [/media]", roots)
		}
	})
}

// A start is no edit: what is stored is in force from the first, so the first
// apply replaces nothing and no source is read before its time.
func TestStartIsNoEdit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newIdleSourcesRig(t, nil)
		set := r.m.live.load()
		r.apply(t)
		if r.m.live.load() != set {
			t.Error("the first apply after a start replaced the Set")
		}
		r.run(t)
		time.Sleep(time.Second)
		synctest.Wait()
		if r.cursorOf(t, "a") || r.cursorOf(t, "b") {
			t.Error("a start read its sources in the first second")
		}
	})
}

func TestApplyInheritsRoots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newSourcesRig(t)
		if got := rootsOnly(r.m.live.load().MediaRoots(t.Context())); !slices.Equal(got, []string{"/media"}) {
			t.Fatalf("MediaRoots = %v, want [/media]", got)
		}
		r.fake.Fail("Folders", &mediasource.SourceError{Cause: mediasource.Unreachable})
		r.save(t, "b", newKey)
		r.apply(t)
		if got := rootsOnly(r.m.live.load().MediaRoots(t.Context())); !slices.Equal(got, []string{"/media"}) {
			t.Errorf("MediaRoots after a key-only edit with the source down = %v, want the cached [/media]", got)
		}
	})
}

func TestReloadProbesNewRoots(t *testing.T) {
	dir := t.TempDir()
	show := filepath.Join(dir, "show")
	if err := os.Mkdir(show, 0o750); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		r := newSourcesRig(t)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- r.m.live.writer.Run(ctx) }()
		t.Cleanup(func() {
			cancel()
			if err := <-done; err != nil {
				t.Errorf("Writer.Run = %v", err)
			}
		})
		synctest.Wait()
		state := func() string {
			b, err := r.m.live.writer.FolderState(t.Context(), show).MarshalText()
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
		if got := state(); got != "outside" {
			t.Fatalf("before the edit %s is %s, want outside every root", show, got)
		}
		r.save(t, "a", func(c *mediasource.Config) { c.PathMappings = []mediasource.PathMapping{{From: "/media", To: dir}} })
		r.apply(t)
		if got := state(); got != "found" {
			t.Errorf("after an edit mapping a to %s, %s is %s; want its root probed at once, not at the next interval", dir, show, got)
		}
	})
}

// A probe's folder refresh adding a root reaches the writer at once, not
// at its next interval.
func TestRefreshedFoldersReachWriter(t *testing.T) {
	dir := t.TempDir()
	show := filepath.Join(dir, "show")
	if err := os.Mkdir(show, 0o750); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		r := newSourcesRig(t)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- r.m.live.writer.Run(ctx) }()
		t.Cleanup(func() {
			cancel()
			if err := <-done; err != nil {
				t.Errorf("Writer.Run = %v", err)
			}
		})
		synctest.Wait()
		state := func() string {
			b, err := r.m.live.writer.FolderState(t.Context(), show).MarshalText()
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
		if got := state(); got != "outside" {
			t.Fatalf("before the refresh %s is %s, want outside every root", show, got)
		}
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		r.lib.SetFolders([]string{"/media", dir})
		if _, err := r.m.live.load().Probe(t.Context(), "a"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if got := state(); got != "found" {
			t.Errorf("after a refresh listing %s, %s is %s; want its root probed at once", dir, show, got)
		}
	})
}

// An edit that cannot be put in force leaves the Set before it live, and the
// next try puts it in force.
func TestApplyKeepsSetOnRefusal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := runningRig(t, nil)
		set, before := r.m.live.load(), r.series(t)[scanDeadline]
		time.Sleep(10 * time.Second)
		r.save(t, "b", newKey)
		r.refuse.Store(true)
		if err := r.m.apply(t.Context(), r.now(t)); err == nil {
			t.Error("a Set that could not be built is no error")
		}
		if r.m.live.load() != set {
			t.Fatal("a refused rebuild replaced the live Set")
		}
		r.refuse.Store(false)
		r.apply(t)
		if got := r.series(t)[scanDeadline]; got["b"] <= before["b"] {
			t.Errorf("b's series %v, want the edit to restart it after %v at the next try", got["b"], before["b"])
		}
	})
}

// A source that cannot be read is left out, says why, and comes back when it is
// repaired.
func TestApplyLeavesOutTheUnusable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newSourcesRig(t)
		cause := func(id media.SourceID) string {
			f, _ := conditionFacts(r.jobs, status.CodeSource, string(id))
			c, _ := f.Text(status.FactCause)
			return c
		}
		try := func(edit func(*statedb.SourceRow)) []media.SourceID {
			t.Helper()
			now := r.now(t)
			edit(&now.sources[1])
			if err := r.m.apply(t.Context(), now); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			return r.m.live.load().Sources()
		}
		only := []media.SourceID{"a"}
		if got := try(func(b *statedb.SourceRow) { b.Key, b.APIKey = sections.Again, masked.Secret{} }); !slices.Equal(got, only) || cause("b") != status.CauseKeyAgain {
			t.Errorf("without its key b is read: %v, cause %q", got, cause("b"))
		}
		if got := try(func(b *statedb.SourceRow) { b.Type = "unknown" }); !slices.Equal(got, only) || cause("b") != status.CauseSetting {
			t.Errorf("of a kind nobody knows b is read: %v, cause %q", got, cause("b"))
		}
		if got := try(func(b *statedb.SourceRow) { b.Enabled = false }); !slices.Equal(got, only) || cause("b") != "" {
			t.Errorf("turned off b is read: %v, cause %q", got, cause("b"))
		}
		if got := try(func(*statedb.SourceRow) {}); !slices.Equal(got, []media.SourceID{"a", "b"}) || cause("b") != "" {
			t.Errorf("repaired: %v, cause %q", got, cause("b"))
		}
	})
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

// A save that changes nothing keeps the Set and asks every source again: a person
// saves it when they have repaired something.
func TestIdenticalSaveRenews(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &probeCounting{}
		r := runningRig(t, func(f *sourcetest.Fake) mediasource.Adapter { p.Fake = f; return p })
		set, before := r.m.live.load(), p.n.Load()
		r.apply(t)
		if got := p.n.Load(); got != before {
			t.Errorf("%d probes without a save, want none", got-before)
		}
		r.save(t, "a", func(*mediasource.Config) {})
		r.apply(t)
		if r.m.live.load() != set {
			t.Error("an identical save replaced the Set")
		}
		if got := p.n.Load(); got != before+2 {
			t.Errorf("%d probes after an identical save, want one per source", got-before)
		}
	})
}

// TestRefusedKeyRests: a source that refuses its key is asked once and then not for five
// minutes, its condition says until when, and a save of it asks at once. Another source
// goes on waiting.
func TestRefusedKeyRests(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &probeCounting{}
		r := runningRig(t, func(f *sourcetest.Fake) mediasource.Adapter { p.Fake = f; return p })
		for _, op := range []string{"Changes", "Probe"} {
			r.fake.Fail(op, &mediasource.SourceError{Cause: mediasource.Unauthorized, Err: errors.New("401")})
		}
		time.Sleep(90 * time.Second)
		synctest.Wait()
		for _, op := range []string{"Changes", "Probe"} {
			r.fake.Fail(op, nil)
		}
		until := func(id string) (time.Time, bool) {
			facts, raised := conditionFacts(r.jobs, status.CodeSource, id)
			at, _ := facts.Instant(status.FactRetryAt)
			return at, raised
		}
		before := p.n.Load()
		for _, id := range []string{"a", "b"} {
			if at, raised := until(id); !raised || time.Until(at) <= 3*time.Minute || time.Until(at) > 5*time.Minute {
				t.Errorf("the condition of %s: raised %v, again at %v", id, raised, at)
			}
		}
		time.Sleep(2*time.Minute + time.Second)
		synctest.Wait()
		if got := p.n.Load(); got != before {
			t.Errorf("%d probes while the key waits", got-before)
		}
		r.save(t, "a", func(*mediasource.Config) {})
		r.apply(t)
		time.Sleep(time.Minute)
		synctest.Wait()
		_, a := until("a")
		_, b := until("b")
		if a || !b {
			t.Errorf("after the save of a: raised %v and %v, want b's alone", a, b)
		}
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		if _, b := until("b"); b {
			t.Error("b was not asked again after its wait")
		}
	})
}

// forgetting is a TVDB catalogue recording each Forget.
type forgetting struct {
	sourcetest.OwnPlaces
	got []media.SourceID
	mu  sync.Mutex
}

func (f *forgetting) Forget(id media.SourceID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, id)
}

// A source that is or may be another install, by its save or by what its scan
// found, loses its order memos, and no other does.
func TestAnotherInstallForgetsOrderMemos(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := runningRig(t, nil)
		f := &forgetting{Of: media.TVDB}
		r.m.orders.Store(&[]mediasource.OrderCatalogue{f})
		r.save(t, "b", newKey)
		r.apply(t)
		r.m.moved(t.Context(), "a")
		f.mu.Lock()
		defer f.mu.Unlock()
		if !slices.Equal(f.got, []media.SourceID{"b", "a"}) {
			t.Errorf("Forget called with %v, want b at its key edit then a at what its scan found", f.got)
		}
	})
}

// gathered reads g's samples of family name by their first label's value.
func gathered(t *testing.T, g func(context.Context) ([]measure.Family, error), name string) map[string]float64 {
	t.Helper()
	fams, err := g(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]float64{}
	for _, f := range fams {
		if f.Name != name {
			continue
		}
		for _, s := range f.Samples {
			label := ""
			if len(s.Labels) > 0 {
				label = s.Labels[0].Value
			}
			out[label] = s.Value
		}
	}
	return out
}

// sourcesBoot boots Run over before with TVDB's own places as the one catalogue.
func sourcesBoot(t *testing.T, before func(*stores)) *booted {
	t.Helper()
	return boot(t, before, func(c *Config) { c.Orders = tvdbOnly })
}

// TestRetainsSourceConditions: no condition stands for a source that is not
// there, or no longer.
func TestRetainsSourceConditions(t *testing.T) {
	b := sourcesBoot(t, func(s *stores) {
		addSource(t, s.library, "tv", "sonarr", "http://sonarr.invalid")
		addSource(t, s.library, "films", "radarr", "http://radarr.invalid")
	})
	b.Status.Report(status.CodeSource, "gone", true, nil)
	if hasCondition(b.Status, status.CodeSource, "gone") {
		t.Error("a source nobody configured has a condition")
	}
	b.Status.Report(status.CodeSource, "films", true, nil)
	statedbtest.RemoveSource(t, b.Store, "films")
	if !eventually(func() bool { return !hasCondition(b.Status, status.CodeSource, "films") }) {
		t.Error("a removed source keeps its condition")
	}
}

func TestSavedScheduleReachesScanner(t *testing.T) {
	b := sourcesBoot(t, func(s *stores) { addSource(t, s.library, "tv", "sonarr", "http://sonarr.invalid") })
	at := func() float64 { return gathered(t, b.Gather, scanDeadline)["tv"] }
	whole := func(d time.Duration, good func() bool) {
		t.Helper()
		put(t, b.stores.library.DB(), b.Settings.Scan, func(s *mediasource.ScheduleSettings) { s.WholeMs = mediasource.WholeInterval(d.Milliseconds()) })
		if !eventually(good) {
			t.Fatalf("after a save of %v the deadline is %v", d, at())
		}
	}
	if !eventually(func() bool { return at() != 0 }) {
		t.Fatal("the source has no deadline")
	}
	first := at()
	whole(2*time.Hour, func() bool { return at() != first })
	second := at()
	whole(3*time.Hour, func() bool { return at()-second == (2 * time.Hour).Seconds() })
}

// TestSavedHourReachesWhatWaits: a new download that waits for the hour does so no longer
// once that is switched off.
func TestSavedHourReachesWhatWaits(t *testing.T) {
	b := sourcesBoot(t, func(s *stores) { addSource(t, s.library, "films", "radarr", "http://radarr.invalid") })
	db := b.stores.library
	at := func() float64 { return gathered(t, b.Gather, scanDeadline)["films"] }
	if !eventually(func() bool { return at() != 0 }) {
		t.Fatal("the source has no deadline")
	}
	first := at()
	put(t, db.DB(), b.Settings.Scan, func(s *mediasource.ScheduleSettings) {
		s.Hour, s.NewAtHour = httpwire.Null[mediasource.Hour]{V: 3, Valid: true}, true
	})
	if !eventually(func() bool { return at() != first }) {
		t.Fatal("the hour is not in force")
	}
	root := mediasource.Root{Native: mediasource.NativeRef{ID: "9", Kind: media.Movie}, Title: "Dune", Scheme: media.TMDB, External: media.ExternalIDs{TMDB: 438631}}
	if _, err := db.BeginRead("films", statedb.Scope{Titles: []mediasource.NativeRef{root.Native}, NotBefore: time.Now().Add(20 * time.Hour)}).Report(t.Context(), &root, []mediasource.Item{{Native: "1", Title: "Dune", VideoPath: "/media/Dune.mkv"}}); err != nil {
		t.Fatal(err)
	}
	due := func() bool {
		works, err := db.NextWork(t.Context(), 10)
		if err != nil {
			t.Fatal(err)
		}
		return len(works) > 0
	}
	if due() {
		t.Fatal("it does not wait")
	}
	put(t, db.DB(), b.Settings.Scan, func(s *mediasource.ScheduleSettings) { s.NewAtHour = false })
	if !eventually(due) {
		t.Error("it still waits for the hour after that was switched off")
	}
}

func TestSourceEditsReachScanner(t *testing.T) {
	srv := arrtest.Load(t, filepath.Join("..", "mediasource", "sonarr", "testdata", "v5-api-v5"))
	b := sourcesBoot(t, nil)
	if got := gathered(t, b.Gather, scanDeadline); len(got) != 0 {
		t.Fatalf("a boot with no sources exports %s %v", scanDeadline, got)
	}
	addSource(t, b.Store, "tv", "sonarr", srv.URL())
	if !eventually(func() bool { _, ok := gathered(t, b.Gather, scanDeadline)["tv"]; return ok }) {
		t.Fatalf("an added source started no loop: %s %v", scanDeadline, gathered(t, b.Gather, scanDeadline))
	}
	statedbtest.RemoveSource(t, b.Store, "tv")
	if !eventually(func() bool { return len(gathered(t, b.Gather, scanDeadline)) == 0 }) {
		t.Errorf("a removed source kept its series: %s %v", scanDeadline, gathered(t, b.Gather, scanDeadline))
	}
}

// heldFolders is a fake whose Folders calls wait for their context's
// end while hold is set, and answer the fake's otherwise, counting the
// calls made and those returned.
type heldFolders struct {
	*sourcetest.Fake
	calls, returned atomic.Int32
	hold            atomic.Bool
}

func (h *heldFolders) Folders(ctx context.Context) ([]string, error) {
	h.calls.Add(1)
	defer h.returned.Add(1)
	if !h.hold.Load() {
		return h.Fake.Folders(ctx)
	}
	<-ctx.Done()
	return nil, &mediasource.SourceError{Cause: mediasource.Unreachable, Err: ctx.Err()}
}

// TestMediaRootsRereadsAReplacedSet: a writer probe waiting on the live
// Set's first fill when an edit replaces and closes it gets the new Set's
// roots, not the closed Set's cut answer with the source rootless.
func TestMediaRootsRereadsAReplacedSet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		held := &heldFolders{}
		held.hold.Store(true)
		r := newIdleSourcesRig(t, func(f *sourcetest.Fake) mediasource.Adapter { held.Fake = f; return held })
		got := make(chan []string, 1)
		go func() { got <- rootsOnly(r.m.live.MediaRoots(t.Context())) }()
		synctest.Wait()
		held.hold.Store(false)
		r.save(t, "b", newKey)
		r.apply(t)
		if roots := <-got; !slices.Equal(roots, []string{"/media"}) {
			t.Errorf("MediaRoots across the edit = %v, want the new Set's [/media]", roots)
		}
		r.m.live.load().Close()
	})
}

func TestApplyClosesReplacedSet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		held := &heldFolders{}
		held.hold.Store(true)
		r := newIdleSourcesRig(t, func(f *sourcetest.Fake) mediasource.Adapter { held.Fake = f; return held })
		old := r.m.live.load()
		go old.MediaRoots(t.Context())
		synctest.Wait()
		if n := held.calls.Load(); n != 2 {
			t.Fatalf("%d root-folder fills running, want one per source", n)
		}
		r.save(t, "b", newKey)
		r.apply(t)
		if r.m.live.load() == old {
			t.Fatal("the edit published no new Set")
		}
		if n := held.returned.Load(); n != 2 {
			t.Errorf("%d of the replaced Set's 2 fills returned after the edit, want both: the replaced Set was not closed", n)
		}
		r.m.live.load().Close()
	})
}

func TestScanClosesSetAtExit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		held := &heldFolders{}
		held.hold.Store(true)
		r := newIdleSourcesRig(t, func(f *sourcetest.Fake) mediasource.Adapter { held.Fake = f; return held })
		w := &work{live: r.m.live, sources: r.m}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- w.scan(ctx) }()
		go r.m.live.load().MediaRoots(t.Context())
		synctest.Wait()
		if n := held.calls.Load(); n < 2 {
			t.Fatalf("%d root-folder calls running, want at least the two fills", n)
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatalf("scan = %v", err)
		}
		if calls, returned := held.calls.Load(), held.returned.Load(); returned != calls {
			t.Errorf("%d of %d root-folder calls returned when scan did, want all: the live Set was not closed at exit", returned, calls)
		}
	})
}

// TestLiveSourcesCompleteFromUnknown: the writer's view of the live Set is
// incomplete while any source's folders are unknown, whatever the others
// answered, and complete once every source answers, even with no folders.
func TestLiveSourcesCompleteFromUnknown(t *testing.T) {
	t.Run("every source", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newIdleSourcesRig(t, nil)
			set := r.m.live.load()
			t.Cleanup(set.Close)
			r.fake.Fail("Folders", &mediasource.SourceError{Cause: mediasource.Unreachable})
			if roots, complete := r.m.live.MediaRoots(t.Context()); len(roots) != 0 || complete {
				t.Errorf("roots %v, complete %v while the folder reads fail, want none and incomplete", roots, complete)
			}
			r.fake.Fail("Folders", nil)
			reprobe := func() {
				t.Helper()
				time.Sleep(5 * time.Minute)
				for _, id := range set.Sources() {
					if _, err := set.Probe(t.Context(), id); err != nil {
						t.Fatal(err)
					}
				}
				synctest.Wait()
			}
			r.lib.SetFolders(nil)
			reprobe()
			if roots, complete := r.m.live.MediaRoots(t.Context()); len(roots) != 0 || !complete {
				t.Errorf("roots %v, complete %v once the sources answer no folders, want none and complete", roots, complete)
			}
			r.lib.SetFolders([]string{"/media"})
			reprobe()
			if roots, complete := r.m.live.MediaRoots(t.Context()); !slices.Equal(roots, []string{"/media"}) || !complete {
				t.Errorf("roots %v, complete %v once the sources answer, want [/media] and complete", roots, complete)
			}
		})
	})
	t.Run("one of two answered", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			first := &firstFolders{}
			r := newIdleSourcesRig(t, func(f *sourcetest.Fake) mediasource.Adapter { first.Fake = f; return first })
			t.Cleanup(r.m.live.load().Close)
			if roots, complete := r.m.live.MediaRoots(t.Context()); !slices.Equal(roots, []string{"/media"}) || complete {
				t.Errorf("roots %v, complete %v with one source unread, want [/media] and incomplete", roots, complete)
			}
		})
	})
}

// firstFolders answers the library's folders to the first Folders call and
// Unreachable to every later one.
type firstFolders struct {
	*sourcetest.Fake
	calls atomic.Int32
}

func (f *firstFolders) Folders(ctx context.Context) ([]string, error) {
	if f.calls.Add(1) > 1 {
		return nil, &mediasource.SourceError{Cause: mediasource.Unreachable}
	}
	return f.Fake.Folders(ctx)
}

// rootsOnly is a MediaRoots answer's roots.
func rootsOnly[T any](roots []string, _ T) []string { return roots }
