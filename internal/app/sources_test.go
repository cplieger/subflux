package app

import (
	"context"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/measure/v3"
	"github.com/cplieger/go/slogx/capture"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediarefresh"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/arr/arrtest"
	"github.com/cplieger/subflux/internal/mediasource/radarr"
	"github.com/cplieger/subflux/internal/mediasource/sonarr"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/obs"
	"github.com/cplieger/subflux/internal/scan"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
	"github.com/cplieger/subflux/internal/tmdbcatalogue"
	"go.yaml.in/yaml/v4"
)

// parseNode parses text, one YAML document, into its root node.
func parseNode(t *testing.T, text string) *yaml.Node {
	t.Helper()
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Content[0]
}

// tvdbOnly answers every metadata section the catalogue placing each TVDB
// episode at its own place.
func tvdbOnly(tmdbcatalogue.Config) []mediasource.OrderCatalogue { return sourcetest.TVDBPlaces() }

// sourcesOf parses text, a sources section, with kinds.
func sourcesOf(t *testing.T, kinds []mediasource.AdapterKind, text string) []mediasource.Config {
	t.Helper()
	cfgs, errs := mediasource.ParseConfigs(parseNode(t, text), kinds)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	return cfgs
}

func TestChangedSources(t *testing.T) {
	kinds := []mediasource.AdapterKind{sonarr.Kind, radarr.Kind}
	const old = "[{id: tv, type: sonarr, url: 'http://sonarr:8989', api_key: k1}, {id: films, type: radarr, url: 'http://radarr:7878', api_key: k2}]"
	ids := func(s ...media.SourceID) []media.SourceID { return s }
	cases := []struct {
		name, cur                  string
		changed, rekeyed, cosmetic []media.SourceID
	}{
		{"unchanged", old, nil, nil, nil},
		{"moved", "[{id: films, type: radarr, url: 'http://radarr:7878', api_key: k2}, {id: tv, type: sonarr, url: 'http://sonarr:8989', api_key: k1}]", nil, nil, nil},
		{"added", old[:len(old)-1] + ", {id: anime, type: sonarr, url: 'http://anime:8989', api_key: k3}]", ids("anime"), nil, nil},
		{"removed", "[{id: tv, type: sonarr, url: 'http://sonarr:8989', api_key: k1}]", nil, nil, nil},
		{"secret only", "[{id: tv, type: sonarr, url: 'http://sonarr:8989', api_key: k9}, {id: films, type: radarr, url: 'http://radarr:7878', api_key: k2}]", nil, ids("tv"), nil},
		{"url", "[{id: tv, type: sonarr, url: 'http://sonarr:8989', api_key: k1}, {id: films, type: radarr, url: 'http://radarr2:7878', api_key: k2}]", nil, ids("films"), nil},
		{"a secret and the url together", "[{id: tv, type: sonarr, url: 'http://nas:8989', api_key: k9}, {id: films, type: radarr, url: 'http://radarr:7878', api_key: k8}]", nil, ids("tv", "films"), nil},
		{"public_url only", "[{id: tv, type: sonarr, url: 'http://sonarr:8989', api_key: k1, public_url: 'https://tv.example'}, {id: films, type: radarr, url: 'http://radarr:7878', api_key: k2}]", nil, nil, ids("tv")},
	}
	prev := sourcesOf(t, kinds, old)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := changedSources(kinds, prev, sourcesOf(t, kinds, c.cur))
			if !slices.Equal(e.changed, c.changed) || !slices.Equal(e.rekeyed, c.rekeyed) || !slices.Equal(e.cosmetic, c.cosmetic) {
				t.Errorf("changedSources = %+v; want %v, %v, %v", e, c.changed, c.rekeyed, c.cosmetic)
			}
		})
	}
}

// sourcesRig is a mediaSources over two fake sources a and b sharing one
// library whose one root folder is /media, its Scanner running.
type sourcesRig struct {
	m *mediaSources
	// boot builds a mediaSources over the rig's store, as a process start
	// over the same store would.
	boot  func(*settings.Active) (*mediaSources, error)
	db    *statedb.Store
	fake  *sourcetest.Fake
	lib   *sourcetest.Library
	logs  *capture.Recorder
	kinds []mediasource.AdapterKind
	a     settings.Active
	reg   *measure.Registry
}

var rigSchedule = mediasource.Schedule{Change: time.Minute, Whole: 24 * time.Hour}

// newSourcesRig is newIdleSourcesRig over the plain fake with its Scanner
// running until the test ends.
func newSourcesRig(t *testing.T) *sourcesRig {
	t.Helper()
	r := newIdleSourcesRig(t, nil)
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
	return r
}

// newIdleSourcesRig is the rig with its Scanner not running; wrap, when
// set, is the adapter each entry gets in place of the fake it is handed.
func newIdleSourcesRig(t *testing.T, wrap func(*sourcetest.Fake) mediasource.Adapter) *sourcesRig {
	t.Helper()
	lib := &sourcetest.Library{}
	lib.SetFolders([]string{"/media"})
	f := sourcetest.NewFake(lib, mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Movie: {Changes: true}}, Folders: true})
	kinds := []mediasource.AdapterKind{sourcetest.FakeKind("fake", f)}
	if wrap != nil {
		ad := wrap(f)
		kinds[0].New = func(mediasource.Config, mediasource.Deps) (mediasource.Adapter, error) { return ad, nil }
	}
	db, err := statedb.Open(filepath.Join(t.TempDir(), "subflux.bolt"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	p, errs := language.ParsePolicy(parseNode(t, "default: [{tag: en}]"))
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	if err := db.Activate(t.Context(), statedb.Activation{Sources: []media.SourceID{"a", "b"}, Languages: p}); err != nil {
		t.Fatal(err)
	}
	jobs, err := status.New(t.Context(), statustest.NewMemPersister())
	if err != nil {
		t.Fatal(err)
	}
	r := &sourcesRig{fake: f, lib: lib, kinds: kinds, reg: measure.NewRegistry("subflux"), db: db}
	r.a = settings.Active{Sources: sourcesOf(t, kinds, "[{id: a, type: fake, url: 'http://a', token: t1}, {id: b, type: fake, url: 'http://b', token: t2}]"), Scan: rigSchedule}
	var log *slog.Logger
	log, r.logs = capture.New()
	r.boot = func(a *settings.Active) (*mediaSources, error) {
		live := newLiveSources(mediarefresh.New(mediarefresh.Deps{Store: db, Logger: log}), mediawrite.Deps{Store: db, Alerts: jobs, Policy: db.Policy, Logger: log})
		return newMediaSources(t.Context(), a, kinds, mediasource.Deps{Logger: log}, tvdbOnly, db, scan.Deps{Store: db, Status: jobs, Logger: log}, live)
	}
	if r.m, err = r.boot(&r.a); err != nil {
		t.Fatal(err)
	}
	r.reg.MustRegister(r.m.scan.Collectors()...)
	return r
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

// edit answers r's Active with sources replaced by text when it is not
// empty and the scan section by sched.
func (r *sourcesRig) edit(t *testing.T, text string, sched mediasource.Schedule) settings.Active {
	t.Helper()
	next := r.a
	if text != "" {
		next.Sources = sourcesOf(t, r.kinds, text)
	}
	next.Scan = sched
	return next
}

// apply runs both reload steps the change loop runs for a commit.
func (r *sourcesRig) apply(t *testing.T, next settings.Active) {
	t.Helper()
	r.m.reloadSources(t.Context(), &r.a, &next, nil)
	r.m.reloadSchedule(&r.a, &next)
	r.a = next
	synctest.Wait()
}

const (
	lastComplete  = "subflux_scan_last_complete_timestamp_seconds"
	wholeInterval = "subflux_scan_whole_interval_seconds"
)

func TestScanChangeCallsSetScheduleOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newSourcesRig(t)
		set, before := r.m.live.load(), r.series(t)[lastComplete]
		time.Sleep(10 * time.Second)
		r.apply(t, r.edit(t, "", mediasource.Schedule{Change: 2 * time.Minute, Whole: 12 * time.Hour}))
		got := r.series(t)
		if r.m.live.load() != set {
			t.Error("a scan-only edit published a new Set")
		}
		if !maps.Equal(got[lastComplete], before) {
			t.Errorf("last complete %v, want the loops' start seeds %v kept", got[lastComplete], before)
		}
		if got[wholeInterval][""] != (12 * time.Hour).Seconds() {
			t.Errorf("whole interval %v, want 12h", got[wholeInterval][""])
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

// runningRig is newIdleSourcesRig over wrap with its Scanner running until
// the test ends, past both sources' boot walks.
func runningRig(t *testing.T, wrap func(*sourcetest.Fake) mediasource.Adapter) *sourcesRig {
	t.Helper()
	r := newIdleSourcesRig(t, wrap)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- r.m.scan.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run = %v", err)
		}
	})
	time.Sleep(time.Minute)
	synctest.Wait()
	return r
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

// A library edit restarts its source's loop; an address edit the probe
// proves reaches the same instance keeps the loop, the cursor and the
// scope.
func TestReloadSourcesRestartsChangedOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := runningRig(t, answeringAs("i1"))
		set, before := r.m.live.load(), r.series(t)[lastComplete]
		if !r.cursorOf(t, "b") {
			t.Fatal("b's boot walk stored no cursor")
		}
		time.Sleep(10 * time.Second)
		r.apply(t, r.edit(t, "[{id: a, type: fake, url: 'http://a', token: t1, library: other}, {id: b, type: fake, url: 'http://b2', token: t2}]", rigSchedule))
		got := r.series(t)
		if r.m.live.load() == set {
			t.Error("a sources edit kept the old Set")
		}
		if got[lastComplete]["a"] <= before["a"] {
			t.Errorf("a's series %v, want a restart after %v", got[lastComplete]["a"], before["a"])
		}
		if got[lastComplete]["b"] != before["b"] {
			t.Errorf("b's series %v, want the kept loop's %v", got[lastComplete]["b"], before["b"])
		}
		if !r.cursorOf(t, "b") {
			t.Error("an address edit to the same instance dropped b's cursor")
		}
		if got[wholeInterval][""] != rigSchedule.Whole.Seconds() {
			t.Errorf("whole interval %v, want the unchanged %v", got[wholeInterval][""], rigSchedule.Whole)
		}
	})
}

// An address or key edit of a source that answers no Instance bumps its
// scope: nothing proves the new entry reaches the same data, so its loop
// restarts and walks.
func TestRekeyWithoutInstanceRestarts(t *testing.T) {
	for _, tc := range []struct{ name, b string }{
		{"address", "{id: b, type: fake, url: 'http://b2', token: t2}"},
		{"key", "{id: b, type: fake, url: 'http://b', token: t9}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := runningRig(t, nil)
				before := r.series(t)[lastComplete]
				time.Sleep(10 * time.Second)
				r.apply(t, r.edit(t, "[{id: a, type: fake, url: 'http://a', token: t1}, "+tc.b+"]", rigSchedule))
				got := r.series(t)[lastComplete]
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

// A display-only edit touches no loop, cursor or cache.
func TestCosmeticEditKeepsSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := runningRig(t, nil)
		before := r.series(t)[lastComplete]
		if got := rootsOnly(r.m.live.load().MediaRoots(t.Context())); !slices.Equal(got, []string{"/media"}) {
			t.Fatalf("MediaRoots = %v, want [/media]", got)
		}
		r.fake.Fail("Folders", &mediasource.SourceError{Cause: mediasource.Unreachable})
		r.apply(t, r.edit(t, "[{id: a, type: fake, url: 'http://a', token: t1}, {id: b, type: fake, url: 'http://b', token: t2, public_url: 'https://b.example'}]", rigSchedule))
		if got := r.series(t)[lastComplete]; got["a"] != before["a"] {
			t.Errorf("a's series %v after b's public_url edit, want the untouched %v", got["a"], before["a"])
		}
		if !r.cursorOf(t, "b") {
			t.Error("a public_url edit dropped b's cursor")
		}
		if got := rootsOnly(r.m.live.load().MediaRoots(t.Context())); !slices.Equal(got, []string{"/media"}) {
			t.Errorf("MediaRoots after a public_url edit with the source down = %v, want the cached [/media]", got)
		}
	})
}

// A boot reconciles every source's scope before publishing it, so a
// credential edited while subflux was stopped, or saved just before a crash
// cut its reload short, hides the rows the old entry read.
func TestBootReconcilesStoppedEdit(t *testing.T) {
	for _, tc := range []struct {
		name, b string
		listed  int
	}{
		{"an unchanged entry keeps its rows", "{id: b, type: fake, url: 'http://b', token: t2}", 1},
		{"a credential edited while stopped", "{id: b, type: fake, url: 'http://b', token: t9}", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newIdleSourcesRig(t, nil)
				ctx := t.Context()
				p, err := r.db.BeginPass(ctx, "b", statedb.PassScope{})
				if err != nil {
					t.Fatal(err)
				}
				root := mediasource.Root{Native: mediasource.NativeRef{ID: "1", Kind: media.Movie}, Title: "Movie 1", External: media.ExternalIDs{TMDB: 1}, Scheme: media.TMDB}
				if err := r.db.ObserveItems(ctx, "b", p, root, []mediasource.Item{{Native: "1", VideoPath: "/media/1.mkv", External: media.ExternalIDs{TMDB: 1}}}); err != nil {
					t.Fatal(err)
				}
				if _, err := r.db.FinishPass(ctx, "b", p, true, statedb.PassEnd{}); err != nil {
					t.Fatal(err)
				}
				r.m.live.load().Close()
				next := r.edit(t, "[{id: a, type: fake, url: 'http://a', token: t1}, "+tc.b+"]", rigSchedule)
				m, err := r.boot(&next)
				if err != nil {
					t.Fatal(err)
				}
				defer m.live.load().Close()
				rows, _, err := r.db.Roots(ctx, "", 10)
				if err != nil {
					t.Fatal(err)
				}
				if len(rows) != tc.listed {
					t.Errorf("listed %d roots after the boot, want %d", len(rows), tc.listed)
				}
				rctx, cancel := context.WithCancel(ctx)
				done := make(chan error, 1)
				go func() { done <- m.scan.Run(rctx) }()
				time.Sleep(time.Second)
				synctest.Wait()
				walked := r.cursorOf(t, "b")
				cancel()
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				if bumped := tc.listed == 0; walked != bumped {
					t.Errorf("b walked in its first second: %v, want %v: a boot bump walks at once", walked, bumped)
				}
			})
		})
	}
}

func TestReloadSourcesInheritsRoots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newSourcesRig(t)
		if got := rootsOnly(r.m.live.load().MediaRoots(t.Context())); !slices.Equal(got, []string{"/media"}) {
			t.Fatalf("MediaRoots = %v, want [/media]", got)
		}
		r.fake.Fail("Folders", &mediasource.SourceError{Cause: mediasource.Unreachable})
		r.apply(t, r.edit(t, "[{id: a, type: fake, url: 'http://a', token: t1}, {id: b, type: fake, url: 'http://b', token: t9}]", rigSchedule))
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
		r.apply(t, r.edit(t, "[{id: a, type: fake, url: 'http://a', token: t1, path_mappings: [{from: /media, to: '"+dir+"'}]}, {id: b, type: fake, url: 'http://b', token: t2}]", rigSchedule))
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

func TestReloadSourcesKeepsSetOnRefusal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newSourcesRig(t)
		set := r.m.live.load()
		next := r.a
		next.Sources = append(slices.Clone(next.Sources), mediasource.Config{ID: "c", Type: "unregistered"})
		r.apply(t, next)
		if r.m.live.load() != set {
			t.Fatal("a refused rebuild replaced the live Set")
		}
		if got := r.m.live.load().Sources(); !slices.Equal(got, []media.SourceID{"a", "b"}) {
			t.Errorf("live sources %v, want [a b]", got)
		}
		recs := slices.DeleteFunc(r.logs.Records(), func(rec slog.Record) bool {
			return rec.Message != "the rebuilt media source set was refused; the previous one stays live"
		})
		if len(recs) != 1 || recs[0].Level != slog.LevelError {
			t.Errorf("logs %v, want one refusal at ERROR", r.logs.Messages())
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

// sourcesBoot boots Run on text, handing back the Gather and counting the
// Scanners built.
func sourcesBoot(t *testing.T, text string) (*booted, func(context.Context) ([]measure.Family, error), *atomic.Int32) {
	t.Helper()
	var gather func(context.Context) ([]measure.Family, error)
	built := &atomic.Int32{}
	b := boot(t, text, func(c *Config) {
		c.Gather = func(g func(context.Context) ([]measure.Family, error)) { gather = g }
		c.Scanner = func(*scan.Scanner) { built.Add(1) }
		c.Orders = tvdbOnly
	})
	return b, gather, built
}

// TestRetainsSourceConditions raises source_overlap, which a loop reports
// only after a whole pass it finished: each loop's start reports source from
// the store, so a source condition raised here races it, while neither
// source's host resolves, so no pass finishes.
func TestRetainsSourceConditions(t *testing.T) {
	cfg := validLanguages + "sources:\n  - {id: tv, type: sonarr, url: 'http://sonarr.invalid', api_key: k1}\n  - {id: films, type: radarr, url: 'http://radarr.invalid', api_key: k2}\n"
	b := boot(t, cfg, func(c *Config) { c.Orders = tvdbOnly })
	for _, id := range []string{"tv", "films", "gone"} {
		b.status.Report(status.CodeSourceOverlap, id, true, nil)
	}
	for id, want := range map[string]bool{"tv": true, "films": true, "gone": false} {
		if got := hasCondition(b.status, status.CodeSourceOverlap, id); got != want {
			t.Errorf("after boot, source_overlap %s raised = %v, want %v", id, got, want)
		}
	}
	saveText(t, b.svc, validLanguages+"sources:\n  - {id: tv, type: sonarr, url: 'http://sonarr.invalid', api_key: k1}\n")
	for id, want := range map[string]bool{"tv": true, "films": false} {
		if got := hasCondition(b.status, status.CodeSourceOverlap, id); got != want {
			t.Errorf("after films' removal, source_overlap %s raised = %v, want %v", id, got, want)
		}
	}
}

func TestSourcesBuiltOnFirstActive(t *testing.T) {
	b, gather, built := sourcesBoot(t, "")
	if n := built.Load(); n != 0 {
		t.Fatalf("an unconfigured boot built %d Scanners, want none", n)
	}
	saveText(t, b.svc, validLanguages+"scan:\n  whole_interval: 2h\n")
	if !eventually(func() bool { return gathered(t, gather, wholeInterval)[""] == 7200 }) {
		t.Fatalf("after the first Active save %s = %v, want 7200", wholeInterval, gathered(t, gather, wholeInterval))
	}
	saveText(t, b.svc, validLanguages+"scan:\n  whole_interval: 3h\n")
	if !eventually(func() bool { return gathered(t, gather, wholeInterval)[""] == 10800 }) {
		t.Errorf("after a scan edit %s = %v, want 10800", wholeInterval, gathered(t, gather, wholeInterval))
	}
	if n := built.Load(); n != 1 {
		t.Errorf("two saves built %d Scanners, want 1", n)
	}
}

func TestSourceEditsReachScanner(t *testing.T) {
	srv := arrtest.Load(t, filepath.Join("..", "mediasource", "sonarr", "testdata", "v5-api-v5"))
	url := srv.Start(t)
	b, gather, _ := sourcesBoot(t, validLanguages)
	if got := gathered(t, gather, lastComplete); len(got) != 0 {
		t.Fatalf("a boot with no sources exports %s %v", lastComplete, got)
	}
	saveText(t, b.svc, validLanguages+"sources:\n  - {id: tv, type: sonarr, url: '"+url+"', api_key: "+arrtest.Key+"}\n")
	if !eventually(func() bool { _, ok := gathered(t, gather, lastComplete)["tv"]; return ok }) {
		t.Fatalf("an added source started no loop: %s %v", lastComplete, gathered(t, gather, lastComplete))
	}
	saveText(t, b.svc, validLanguages)
	if !eventually(func() bool { return len(gathered(t, gather, lastComplete)) == 0 }) {
		t.Errorf("a removed source kept its series: %s %v", lastComplete, gathered(t, gather, lastComplete))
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
// Set's first fill when a reload replaces and closes it gets the new Set's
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
		r.apply(t, r.edit(t, "[{id: a, type: fake, url: 'http://a', token: t1}, {id: b, type: fake, url: 'http://b', token: t9}]", rigSchedule))
		if roots := <-got; !slices.Equal(roots, []string{"/media"}) {
			t.Errorf("MediaRoots across the reload = %v, want the new Set's [/media]", roots)
		}
		r.m.live.load().Close()
	})
}

func TestReloadClosesReplacedSet(t *testing.T) {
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
		r.apply(t, r.edit(t, "[{id: a, type: fake, url: 'http://a', token: t1}, {id: b, type: fake, url: 'http://b', token: t9}]", rigSchedule))
		if r.m.live.load() == old {
			t.Fatal("the edit published no new Set")
		}
		if n := held.returned.Load(); n != 2 {
			t.Errorf("%d of the replaced Set's 2 fills returned after the reload, want both: the replaced Set was not closed", n)
		}
		r.m.live.load().Close()
	})
}

func TestSourcesLoopClosesSetAtExit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		held := &heldFolders{}
		held.hold.Store(true)
		r := newIdleSourcesRig(t, func(f *sourcetest.Fake) mediasource.Adapter { held.Fake = f; return held })
		l := &sourcesLoop{wake: make(chan struct{}, 1), cur: r.m}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- l.run(ctx) }()
		go r.m.live.load().MediaRoots(t.Context())
		synctest.Wait()
		if n := held.calls.Load(); n < 2 {
			t.Fatalf("%d root-folder calls running, want at least the two fills", n)
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatalf("run = %v", err)
		}
		if calls, returned := held.calls.Load(), held.returned.Load(); returned != calls {
			t.Errorf("%d of %d root-folder calls returned when run did, want all: the live Set was not closed at exit", returned, calls)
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

// A build whose series the metrics registry refuses closes the Set it
// published, so its probes do not outlive the failed build.
func TestSourcesBuildClosesARefusedSet(t *testing.T) {
	db, err := statedb.Open(filepath.Join(t.TempDir(), "subflux.bolt"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	jobs, err := status.New(t.Context(), statustest.NewMemPersister())
	if err != nil {
		t.Fatal(err)
	}
	log, _ := capture.New()
	live := newLiveSources(mediarefresh.New(mediarefresh.Deps{Store: db, Logger: log}), mediawrite.Deps{Store: db, Alerts: jobs, Policy: db.Policy, Logger: log})
	l := newSourcesLoop(&sourcesWiring{store: db, status: jobs, metrics: obs.New(), live: live, deps: mediasource.Deps{Logger: log}, orders: tvdbOnly})
	a := settings.Active{Scan: rigSchedule}
	first, err := l.build(t.Context(), &a)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(first.live.load().Close)
	if _, err := l.build(t.Context(), &a); err == nil {
		t.Fatal("a second build registering the same series succeeded")
	}
	changed, cancel := live.load().Subscribe()
	defer cancel()
	select {
	case _, open := <-changed:
		if open {
			t.Error("the refused build's Set sent a change")
		}
	default:
		t.Error("the refused build's Set is still open")
	}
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
