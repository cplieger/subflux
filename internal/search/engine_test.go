package search_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/providers"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/timing"
)

// reporting is an entry whose Data keeps each report it is given.
type reporting struct {
	reports []func(failing bool, refreshed time.Time)
	mu      sync.Mutex
}

func (r *reporting) entry(id provider.ProviderID) provider.Entry {
	e := testEntry(id)
	e.Data = func(report func(bool, time.Time)) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.reports = append(r.reports, report)
	}
	return e
}

func (r *reporting) registered() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.reports)
}

func (r *reporting) latest() func(bool, time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reports[len(r.reports)-1]
}

func TestEntrySummaryBounds(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, summary string
		ok            bool
	}{
		{"empty", "", false},
		{"121 bytes", strings.Repeat("s", 121), false},
		{"two lines", "Subtitles\nfor films.", false},
		{"120 bytes", strings.Repeat("s", 120), true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var r reporting
			e := r.entry("only")
			e.Summary = c.summary
			err := newEngine(t, newDeps(t), []provider.Entry{e}, []provider.Config{enabled("only")})
			if (err == nil) != c.ok {
				t.Errorf("New with a %d-byte Summary = %v, want ok %v", len(c.summary), err, c.ok)
			}
			if want := map[bool]int{true: 1, false: 0}[c.ok]; r.registered() != want {
				t.Errorf("Data registered %d times, want %d", r.registered(), want)
			}
		})
	}
	t.Run("an unconfigured entry's Summary is checked too", func(t *testing.T) {
		bad := testEntry("bad")
		bad.Summary = ""
		if err := newEngine(t, newDeps(t), []provider.Entry{testEntry("good"), bad}, []provider.Config{enabled("good")}); err == nil {
			t.Error("New accepted a registry holding an empty Summary")
		}
	})
}

func TestEntryCreditRule(t *testing.T) {
	t.Parallel()
	const site = "https://subs.example.test/about"
	cases := []struct {
		name   string
		credit provider.Credit
		ok     bool
	}{
		{"zero", provider.Credit{}, true},
		{"120 bytes", provider.Credit{Text: strings.Repeat("c", 120), URL: site}, true},
		{"empty text", provider.Credit{URL: site}, false},
		{"121 bytes", provider.Credit{Text: strings.Repeat("c", 121), URL: site}, false},
		{"line break", provider.Credit{Text: "Results from\nSubs", URL: site}, false},
		{"carriage return", provider.Credit{Text: "Results from\rSubs", URL: site}, false},
		{"vertical tab", provider.Credit{Text: "Results from\vSubs", URL: site}, false},
		{"form feed", provider.Credit{Text: "Results from\fSubs", URL: site}, false},
		{"next line", provider.Credit{Text: "Results from\u0085Subs", URL: site}, false},
		{"line separator", provider.Credit{Text: "Results from\u2028Subs", URL: site}, false},
		{"paragraph separator", provider.Credit{Text: "Results from\u2029Subs", URL: site}, false},
		{"no url", provider.Credit{Text: "Results from Subs"}, false},
		{"http", provider.Credit{Text: "Results from Subs", URL: "http://subs.example.test"}, false},
		{"relative", provider.Credit{Text: "Results from Subs", URL: "/about"}, false},
		{"no host", provider.Credit{Text: "Results from Subs", URL: "https:///about"}, false},
		{"port only", provider.Credit{Text: "Results from Subs", URL: "https://:443/about"}, false},
		{"unparsable", provider.Credit{Text: "Results from Subs", URL: "https://subs.example.test/%zz"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := testEntry("only")
			e.Credit = c.credit
			if err := newEngine(t, newDeps(t), []provider.Entry{e}, []provider.Config{enabled("only")}); (err == nil) != c.ok {
				t.Errorf("New with Credit %+v = %v, want ok %v", c.credit, err, c.ok)
			}
		})
	}
	t.Run("an unconfigured entry's Credit is checked too", func(t *testing.T) {
		bad := testEntry("bad")
		bad.Credit = provider.Credit{URL: site}
		if err := newEngine(t, newDeps(t), []provider.Entry{testEntry("good"), bad}, []provider.Config{enabled("good")}); err == nil {
			t.Error("New accepted a registry holding a Credit with no text")
		}
	})
}

func TestEntryDeclarationRule(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		set  func(*provider.Entry)
		ok   bool
	}{
		{"nil", func(*provider.Entry) {}, true},
		{"declared", func(e *provider.Entry) { e.Kinds, e.Schemes = []media.Kind{media.Episode}, []media.Scheme{media.TVDB} }, true},
		{"no kinds", func(e *provider.Entry) { e.Kinds = []media.Kind{} }, false},
		{"no schemes", func(e *provider.Entry) { e.Schemes = []media.Scheme{} }, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := testEntry("only")
			c.set(&e)
			if err := newEngine(t, newDeps(t), []provider.Entry{e}, []provider.Config{enabled("only")}); (err == nil) != c.ok {
				t.Errorf("New with Kinds %v and Schemes %v = %v, want ok %v", e.Kinds, e.Schemes, err, c.ok)
			}
		})
	}
}

// TestRegistryBuilds builds every production entry, enabled with its
// Required values set, so a registry fault fails here and not at a user's
// activation.
func TestRegistryBuilds(t *testing.T) {
	t.Parallel()
	entries := providers.New().Entries
	var text strings.Builder
	for _, e := range entries {
		fmt.Fprintf(&text, "%s:\n  settings: {", e.ID)
		for _, f := range e.Schema.Fields {
			if f.Required {
				fmt.Fprintf(&text, "%s: test-value, ", f.Key)
			}
		}
		text.WriteString("}\n")
	}
	cfgs, errs := provider.ParseConfigs(yamlNode(t, text.String()), entries)
	if errs != nil || len(cfgs) != len(entries) {
		t.Fatalf("ParseConfigs = %d configs, %v; want one per entry", len(cfgs), errs)
	}
	if err := newEngine(t, newDeps(t), entries, cfgs); err != nil {
		t.Fatalf("New over every production entry = %v", err)
	}
}

func TestNewRepeatsTheParsersChecks(t *testing.T) {
	t.Parallel()
	en, _ := language.Parse("en")
	fr, _ := language.Parse("fr")
	keyed := testEntry("keyed")
	keyed.Schema = formschema.Schema{Fields: []formschema.Field{{Key: "api_key", Kind: formschema.Secret, Required: true}}}
	cases := []struct {
		edit func(*search.Deps, *search.Config, *[]provider.Config)
		name string
	}{
		{func(d *search.Deps, _ *search.Config, _ *[]provider.Config) { d.Writer = nil }, "a Deps field missing"},
		{func(_ *search.Deps, c *search.Config, _ *[]provider.Config) { c.MinFit = rank.Conflict }, "conflict as the minimum"},
		{func(_ *search.Deps, c *search.Config, _ *[]provider.Config) { c.MinFit = 0 }, "no minimum"},
		{func(_ *search.Deps, c *search.Config, _ *[]provider.Config) {
			c.TargetMinFit = map[language.Tag]rank.Fit{en: rank.Conflict}
		}, "conflict for a target"},
		{func(_ *search.Deps, c *search.Config, _ *[]provider.Config) {
			c.TargetMinFit = map[language.Tag]rank.Fit{fr: rank.Exact}
		}, "a fit for a tag no target names"},
		{func(_ *search.Deps, c *search.Config, _ *[]provider.Config) { c.UpgradeWindowDays = 366 }, "an upgrade window over a year"},
		{func(_ *search.Deps, c *search.Config, _ *[]provider.Config) { c.ScanDelay = time.Second }, "a scan delay under 5 s"},
		{func(_ *search.Deps, c *search.Config, _ *[]provider.Config) { c.ScanDelay = 11 * time.Minute }, "a scan delay over 10 minutes"},
		{func(_ *search.Deps, _ *search.Config, p *[]provider.Config) { *p = append(*p, enabled("bogus")) }, "an unknown provider"},
		{func(_ *search.Deps, _ *search.Config, p *[]provider.Config) { *p = append(*p, enabled("data")) }, "a provider twice"},
		{func(_ *search.Deps, _ *search.Config, p *[]provider.Config) {
			(*p)[0].Priority = provider.MaxPriority + 1
		}, "a priority over its bound"},
		{func(_ *search.Deps, _ *search.Config, p *[]provider.Config) { *p = append(*p, enabled("keyed")) }, "an enabled config Build refuses"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var r reporting
			deps, cfg, cfgs := newDeps(t), defaults(t), []provider.Config{enabled("data")}
			c.edit(&deps, &cfg, &cfgs)
			if _, err := search.New(deps, []provider.Entry{r.entry("data"), keyed}, cfgs, policy(t), cfg, timing.Config{}); err == nil {
				t.Error("New accepted it")
			}
			if r.registered() != 0 {
				t.Errorf("a refused New registered Data %d times", r.registered())
			}
		})
	}
}

func TestEntryDataReconciled(t *testing.T) {
	t.Parallel()
	var data, off reporting
	plain := testEntry("plain")
	entries := []provider.Entry{data.entry("data"), plain, off.entry("off")}
	cfgs := []provider.Config{enabled("data"), enabled("plain"), {ID: "off", Values: formschema.Values{}}}
	deps := newDeps(t)
	if err := newEngine(t, deps, entries, cfgs); err != nil {
		t.Fatal(err)
	}
	data.latest()(true, time.Time{})
	if c, ok := providerData(deps.Status, "data"); !ok || len(c.Facts) != 0 {
		t.Errorf("after a failing report with no good refresh, condition %+v raised %v; want it with no facts", c, ok)
	}
	data.latest()(false, time.Time{})
	if _, ok := providerData(deps.Status, "data"); ok {
		t.Error("a passing report left the condition raised")
	}
	if err := newEngine(t, deps, entries, cfgs); err != nil {
		t.Fatal(err)
	}
	if data.registered() != 2 {
		t.Fatalf("Data registered %d times over two engines, want 2", data.registered())
	}
	monday := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	data.latest()(true, monday)
	if c, ok := providerData(deps.Status, "data"); !ok {
		t.Error("the second engine's report raised nothing")
	} else if at, _ := c.Facts.Instant(status.FactRefreshedAt); !at.Equal(monday) {
		t.Errorf("the second engine's report refreshed_at %v, want %v", at, monday)
	}
	if off.registered() != 0 {
		t.Errorf("a disabled entry's Data registered %d times", off.registered())
	}
	snap, _ := deps.Status.Snapshot()
	if len(snap.Conditions) != 1 {
		t.Errorf("conditions %v, want only data's", snap.Conditions)
	}
}

// TestExceptionSpacing pins New's interval: an Exception entry's Automatic
// calls start at least 10 s apart whatever scan_delay says (5.1).
func TestExceptionSpacing(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name      string
		exception bool
		want      time.Duration
	}{
		{"an exception waits 10 s", true, 10 * time.Second},
		{"any other entry waits scan_delay", false, 5 * time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
				r.cfg.ScanDelay = 5 * time.Second
				var mu sync.Mutex
				var starts []time.Time
				stamp := func(context.Context) error {
					mu.Lock()
					defer mu.Unlock()
					starts = append(starts, time.Now())
					return nil
				}
				s := r.provider("p", "en").answer(nil, movieCand("en"))
				s.onSearch, s.onFetch = stamp, stamp
				r.entries[0].Exception = c.exception
				inst := r.seed(film, nil, movie())[0]
				for range 2 {
					if err := search.RunFor(t.Context(), r.engine(), statedb.Work{Inst: inst, Gen: 1, Cause: statedb.Item}); err != nil {
						t.Fatal(err)
					}
				}
				mu.Lock()
				defer mu.Unlock()
				if len(starts) != 3 {
					t.Fatalf("calls started at %v, want a search, a fetch, then the next engine's search", starts)
				}
				for i, what := range []string{"the fetch", "the next engine's search"} {
					if got := starts[i+1].Sub(starts[i]); got != c.want {
						t.Errorf("%s started %v after the call before it, want %v", what, got, c.want)
					}
				}
			})
		})
	}
}

func TestRemovedProviderDropsRobots(t *testing.T) {
	t.Parallel()
	inRig(t, "default: [{tag: en}]", func(t *testing.T, r *rig) {
		ctx, robots, _ := robotsDown(t)
		p, inst := heldByFetch(t, ctx, r)
		listed := r.cfgs
		r.cfgs = nil
		r.engine()
		r.cfgs = listed
		searchThrough(p)
		time.Sleep(time.Minute)
		if err := search.RunFor(ctx, r.engine(), statedb.Work{Inst: inst, Gen: 1, Cause: statedb.Scan}); err != nil {
			t.Fatal(err)
		}
		if n := robots.Load(); n != 2 {
			t.Errorf("%d robots.txt GETs, want the re-added provider to ask again", n)
		}
	})
}
