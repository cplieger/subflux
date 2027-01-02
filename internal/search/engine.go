package search

import (
	"cmp"
	"context"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cplieger/go/core/keylock"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/subflux/internal/embedded"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/archive"
	"github.com/cplieger/subflux/internal/providercalls"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/timing"
	"github.com/cplieger/subflux/internal/turn"
	"golang.org/x/sync/errgroup"
)

// Deps are the engine's collaborators; every field but Logger is required.
type Deps struct {
	Store    *statedb.Store
	Funnel   *providercalls.Funnel
	Writer   *mediawrite.Writer
	Prober   *embedded.Prober
	Aligner  Aligner
	Evidence Evidence
	Status   *status.Store
	// Logger, nil for slog.Default().
	Logger *slog.Logger
	// Moved is told whenever Searching has another answer, nil for nobody.
	Moved func()
}

// maxLine bounds an Entry's Summary and its Credit's Text, one line each.
const maxLine = 120

// Engine is one configuration's search engine.
type Engine struct {
	deps  Deps
	items errgroup.Group
	scans errgroup.Group
	// run, next, begin, deliverTo and openArchive are one row's run, the
	// drainer's store read, the status store's Begin, the writer's Deliver and
	// archive.Open; tests wrap them.
	run         func(ctx context.Context, w statedb.Work) (runReport, error)
	openArchive func(ctx context.Context, data []byte) (pack, error)
	begin       func(ctx context.Context, job status.Job, stop func()) (status.Job, error)
	deliverTo   func(ctx context.Context, d mediawrite.Delivery) (statedb.FileRecord, error)
	log         *slog.Logger
	gate        *keylock.Set[statedb.InstanceID]
	// done coalesces the wakes of runs that returned.
	done chan struct{}
	// slots bounds the Item group: Item rows and manual downloads.
	slots chan struct{}
	// The drainer's state, under mu: the instances running since when, those whose
	// run ended since the current poll's read, those waiting out a
	// failure, and each manual job's cancel.
	inFlight  map[statedb.InstanceID]time.Time // since the run's last step
	searches  map[statedb.InstanceID]*Searching
	leftSince map[statedb.InstanceID]bool
	retries   map[statedb.InstanceID]*retry
	jobs      map[status.JobID]context.CancelFunc
	// waiters are the SearchNow jobs no run has taken yet, by instance;
	// running the Item runs that took some.
	waiters map[statedb.InstanceID][]*waiter
	running map[statedb.InstanceID]*itemRun
	// withdrawn are the instances whose last SearchNow job was cancelled before a run
	// took it.
	withdrawn map[statedb.InstanceID]bool
	handles   handleStore
	kept      keptPayloads
	next      func(ctx context.Context, limit int) ([]statedb.Work, error)
	// paused lets only those searches run that a person waits for.
	paused bool
	policy language.Policy
	// providers are the enabled ones, by priority then id.
	providers []bound
	cfg       Config
	mu        sync.Mutex
	timing    timing.Config
	drained   bool
	draining  bool
	// turn is the drainer's.
	turn turn.Loop
}

// bound is one provider a search asks: its entry and config, its built adapter
// and its binding to the funnel.
type bound struct {
	adapter provider.Adapter
	binding *providercalls.Binding
	entry   provider.Entry
	config  provider.Config
}

// takes reports whether b is asked for target at all.
func (b *bound) takes(target language.Tag) bool {
	return len(b.config.Languages) == 0 || slices.Contains(b.config.Languages, target)
}

// Allowance is what the site id still gives today, the zero value while nobody knows.
func (e *Engine) Allowance(id provider.ProviderID) provider.Allowance {
	for i := range e.providers {
		if r, ok := e.providers[i].adapter.(provider.Rationed); ok && e.providers[i].entry.ID == id {
			return r.Allowance()
		}
	}
	return provider.Allowance{}
}

// errRegistry is every New refusal: a fault in the provider registry, never a
// user's value.
var errRegistry = errtext.New("the table of the sites has a fault")

// New checks every entry's Summary, Credit and declarations, then binds each
// enabled provider that has the login it needs to deps.Funnel, its Automatic
// calls spaced by cfg's scan delay (an Exception entry's by at least 10 s), and
// registers its Data with a report of the provider_data condition of that
// provider. A refusal binds and registers nothing.
func New(deps Deps, entries []provider.Entry, cfgs []provider.Config, p language.Policy, cfg Config, tc timing.Config) (*Engine, error) {
	if err := checkDeps(&deps); err != nil {
		return nil, err
	}
	enabled, err := build(entries, cfgs, deps.Funnel)
	if err != nil {
		return nil, err
	}
	e := &Engine{
		deps: deps, log: deps.Logger, policy: p, cfg: cfg, timing: tc, next: deps.Store.NextWork,
		gate: keylock.New(cmp.Compare[statedb.InstanceID]), done: make(chan struct{}, 1),
		inFlight: map[statedb.InstanceID]time.Time{}, searches: map[statedb.InstanceID]*Searching{}, leftSince: map[statedb.InstanceID]bool{}, retries: map[statedb.InstanceID]*retry{},
		jobs: map[status.JobID]context.CancelFunc{}, slots: make(chan struct{}, itemRunsInFlight),
		waiters: map[statedb.InstanceID][]*waiter{}, running: map[statedb.InstanceID]*itemRun{}, withdrawn: map[statedb.InstanceID]bool{},
		handles: newHandleStore(), kept: newKeptPayloads(), begin: deps.Status.Begin, deliverTo: deps.Writer.Deliver, openArchive: func(ctx context.Context, data []byte) (pack, error) { return archive.Open(ctx, data) },
	}
	e.run = e.work
	e.scans.SetLimit(runsInFlight)
	if e.log == nil {
		e.log = slog.Default()
	}
	for i := range enabled {
		b := &enabled[i]
		b.binding = deps.Funnel.Bind(b.entry.ID, provider.Credential(&b.entry, &b.config.Account), interval(&b.entry, cfg.scanDelay()))
		registerData(deps.Status, &b.entry)
	}
	e.providers = enabled
	return e, nil
}

// Pause keeps e from every search that no person has started. It comes before Drain.
func (e *Engine) Pause() { e.paused = true }

// exceptionInterval is the least spacing of an Exception entry's Automatic
// calls, whatever scan_delay says.
const exceptionInterval = 10 * time.Second

func interval(e *provider.Entry, scanDelay time.Duration) time.Duration {
	if e.Exception {
		return max(scanDelay, exceptionInterval)
	}
	return scanDelay
}

func checkDeps(d *Deps) error {
	if d.Store == nil || d.Funnel == nil || d.Writer == nil || d.Prober == nil || d.Aligner == nil || d.Evidence == nil || d.Status == nil {
		return errtext.Errorf("%w: Deps lacks a required field", errRegistry)
	}
	return nil
}

// build checks each entry and each config's provider, then builds every one
// to ask over f's robots.txt state and proxy, by priority then id.
func build(entries []provider.Entry, cfgs []provider.Config, f *providercalls.Funnel) ([]bound, error) {
	for i := range entries {
		if err := checkEntry(&entries[i]); err != nil {
			return nil, err
		}
	}
	var out []bound
	seen := map[provider.ProviderID]bool{}
	for _, c := range cfgs {
		j := slices.IndexFunc(entries, func(e provider.Entry) bool { return e.ID == c.ID })
		switch {
		case j < 0:
			return nil, errtext.Errorf("%w: no entry for site %q", errRegistry, errtext.Own(string(c.ID)))
		case seen[c.ID]:
			return nil, errtext.Errorf("%w: site %q configured twice", errRegistry, errtext.Own(string(c.ID)))
		}
		seen[c.ID] = true
		if !c.Enabled || !entries[j].Complete(&c.Account) {
			continue
		}
		a, err := provider.Build(entries[j], c, f.Robots(), f.Proxy())
		if err != nil {
			return nil, errtext.Errorf("%w: %w", errRegistry, err)
		}
		out = append(out, bound{entry: entries[j], config: c, adapter: a})
	}
	slices.SortFunc(out, func(a, b bound) int {
		if a.config.Priority != b.config.Priority {
			return a.config.Priority - b.config.Priority
		}
		return strings.Compare(string(a.entry.ID), string(b.entry.ID))
	})
	return out, nil
}

// checkEntry refuses an entry whose Summary or Credit breaks its rule or
// that declares an empty Kinds or Schemes.
func checkEntry(e *provider.Entry) error {
	switch {
	case !oneLine(e.Summary):
		return errtext.Errorf("%w: %s's Summary is not one line of 1 to %d bytes", errRegistry, errtext.Own(string(e.ID)), maxLine)
	case !validCredit(e.Credit):
		return errtext.Errorf("%w: %s's Credit is not one line of 1 to %d bytes with an absolute https URL", errRegistry, errtext.Own(string(e.ID)), maxLine)
	case e.Kinds != nil && len(e.Kinds) == 0, e.Schemes != nil && len(e.Schemes) == 0:
		return errtext.Errorf("%w: %s declares an empty Kinds or Schemes", errRegistry, errtext.Own(string(e.ID)))
	}
	return nil
}

// oneLine reports whether s is 1 to maxLine bytes with no character a
// renderer breaks a line at (Unicode UAX #14's mandatory breaks).
func oneLine(s string) bool {
	return s != "" && len(s) <= maxLine && !strings.ContainsAny(s, "\r\n\v\f\u0085\u2028\u2029")
}

// validCredit reports whether c is the zero Credit or one line of text with
// an absolute https URL.
func validCredit(c provider.Credit) bool {
	if c == (provider.Credit{}) {
		return true
	}
	u, err := url.Parse(c.URL)
	return oneLine(c.Text) && err == nil && u.Scheme == "https" && u.Hostname() != ""
}

// registerData registers e's Data, when set, with a report raising and
// clearing the provider_data condition of e's provider; a later registration,
// as at an engine swap, replaces it.
func registerData(st *status.Store, e *provider.Entry) {
	if e.Data == nil {
		return
	}
	id := string(e.ID)
	e.Data(func(failing bool, refreshed time.Time) {
		var facts health.Facts
		if !refreshed.IsZero() {
			facts.SetInstant(status.FactRefreshedAt, refreshed)
		}
		st.Report(status.CodeProviderData, id, failing, facts)
	})
}
