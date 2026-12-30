package scan_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/language/languagetest"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
	"github.com/cplieger/subflux/internal/scan"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/statedb/statedbtest"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
)

// src is the rig's source; other is a second one the activation holds.
const (
	src   media.SourceID = "src"
	other media.SourceID = "other"
)

// daily is the default scan section.
var daily = mediasource.Schedule{Change: 30 * time.Second, Whole: 24 * time.Hour}

type yieldFunc = func(mediasource.Root, []mediasource.Item) error

// call is one adapter call the rig saw: its op, when it started, and the
// cursor bytes it read from (Changes), the root it read (Root) or the kinds
// it walked (Items).
type call struct {
	at     time.Time
	op     string
	cursor []byte
	kinds  []media.Kind
	root   mediasource.NativeRef
}

// adapter wraps the rig's Fake, recording every call; items, when set,
// replaces the walk.
type adapter struct {
	*sourcetest.Fake
	items func(context.Context, func(mediasource.Root, []mediasource.Item) error, mediasource.Unread) error
	// onRoot, when set, runs at each Root call before the read; onChanges
	// at each Changes call.
	onRoot    func(mediasource.NativeRef)
	onChanges func()
	// folders, when set, replaces the Folders answer; probe, when set,
	// runs before each Probe and fails it with a non-nil error.
	folders func(context.Context) ([]string, error)
	probe   func(context.Context) error
	calls   []call
	mu      sync.Mutex
	// active counts the walks and root reads in flight; most is its peak.
	active, most int
}

func (a *adapter) enter() func() {
	a.mu.Lock()
	a.active++
	a.most = max(a.most, a.active)
	a.mu.Unlock()
	return func() {
		a.mu.Lock()
		a.active--
		a.mu.Unlock()
	}
}

func (a *adapter) peak() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.most
}

func (a *adapter) record(c call) {
	a.mu.Lock()
	defer a.mu.Unlock()
	c.at = time.Now()
	a.calls = append(a.calls, c)
}

// bothKinds is every kind a test's Fake may hold.
var bothKinds = []media.Kind{media.Episode, media.Movie}

// Items hands the walk to the items hook, which sees no kinds, else to the
// Fake.
func (a *adapter) Items(ctx context.Context, kinds []media.Kind, y func(mediasource.Root, []mediasource.Item) error, u mediasource.Unread) error {
	a.record(call{op: "Items", kinds: slices.Clone(kinds)})
	defer a.enter()()
	a.mu.Lock()
	f := a.items
	a.mu.Unlock()
	if f != nil {
		return f(ctx, y, u)
	}
	return a.Fake.Items(ctx, kinds, y, u)
}

func (a *adapter) Root(ctx context.Context, ref mediasource.NativeRef) (mediasource.Root, []mediasource.Item, bool, error) {
	a.record(call{op: "Root", root: ref})
	defer a.enter()()
	a.mu.Lock()
	hook := a.onRoot
	a.mu.Unlock()
	if hook != nil {
		hook(ref)
	}
	return a.Fake.Root(ctx, ref)
}

func (a *adapter) Changes(ctx context.Context, cur mediasource.Cursor) ([]mediasource.Change, mediasource.Cursor, error) {
	b, _ := cur.MarshalBinary()
	a.record(call{op: "Changes", cursor: b})
	a.mu.Lock()
	hook := a.onChanges
	a.mu.Unlock()
	if hook != nil {
		hook()
	}
	return a.Fake.Changes(ctx, cur)
}

func (a *adapter) Watch(ctx context.Context, ready func(), emit func(mediasource.Hint)) error {
	a.record(call{op: "Watch"})
	return a.Fake.Watch(ctx, ready, emit)
}

func (a *adapter) Probe(ctx context.Context) (mediasource.Probe, error) {
	a.record(call{op: "Probe"})
	a.mu.Lock()
	f := a.probe
	a.mu.Unlock()
	if f != nil {
		if err := f(ctx); err != nil {
			return mediasource.Probe{}, err
		}
	}
	return a.Fake.Probe(ctx)
}

func (a *adapter) setProbe(f func(context.Context) error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.probe = f
}

func (a *adapter) Folders(ctx context.Context) ([]string, error) {
	a.record(call{op: "Folders"})
	a.mu.Lock()
	f := a.folders
	a.mu.Unlock()
	if f != nil {
		return f(ctx)
	}
	return a.Fake.Folders(ctx)
}

func (a *adapter) setFolders(f func(context.Context) ([]string, error)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.folders = f
}

func (a *adapter) setOnRoot(f func(mediasource.NativeRef)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.onRoot = f
}

func (a *adapter) setOnChanges(f func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.onChanges = f
}

func (a *adapter) setItems(f func(context.Context, func(mediasource.Root, []mediasource.Item) error, mediasource.Unread) error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.items = f
}

// took returns and forgets the calls of op so far.
func (a *adapter) took(op string) []call {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out, rest []call
	for _, c := range a.calls {
		if c.op == op {
			out = append(out, c)
		} else {
			rest = append(rest, c)
		}
	}
	a.calls = rest
	return out
}

// store wraps the rig's store, recording how each read ended and injecting
// faults.
type store struct {
	*statedb.Store
	cursorErr  error
	observeErr error
	finishes   []finish
	mu         sync.Mutex
}

type finish struct {
	// cursor is the cursor the store holds after the read, nil when none.
	cursor   []byte
	keep     []mediasource.NativeRef
	complete bool
}

func (s *store) SourceCursor(ctx context.Context, id media.SourceID) (statedb.Cursor, bool, error) {
	s.mu.Lock()
	err := s.cursorErr
	s.mu.Unlock()
	if err != nil {
		return statedb.Cursor{}, false, err
	}
	return s.Store.SourceCursor(ctx, id)
}

func (s *store) BeginRead(id media.SourceID, sc statedb.Scope) scan.Read {
	return &read{Read: s.Store.BeginRead(id, sc), s: s, id: id}
}

type read struct {
	*statedb.Read
	s  *store
	id media.SourceID
}

func (r *read) Report(ctx context.Context, root *mediasource.Root, items []mediasource.Item) (bool, error) {
	r.s.mu.Lock()
	err := r.s.observeErr
	r.s.mu.Unlock()
	if err != nil {
		return false, err
	}
	return r.Read.Report(ctx, root, items)
}

func (r *read) End(ctx context.Context, end statedb.End) error {
	err := r.Read.End(ctx, end)
	r.s.record(ctx, r.id, end.Whole, end.Unread)
	return err
}

// record notes one finished pass with the cursor the store holds after it.
func (s *store) record(ctx context.Context, id media.SourceID, complete bool, keep []mediasource.NativeRef) {
	var b []byte
	if c, ok, err := s.Store.SourceCursor(ctx, id); err == nil && ok {
		b, _ = c.Position.MarshalBinary()
	}
	s.mu.Lock()
	s.finishes = append(s.finishes, finish{complete: complete, cursor: b, keep: slices.Clone(keep)})
	s.mu.Unlock()
}

func (s *store) fault(cursor, observe error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cursorErr, s.observeErr = cursor, observe
}

func (s *store) tookFinishes() []finish {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.finishes
	s.finishes = nil
	return out
}

// rig is one source "src" served by a Fake through a real Set, a real
// statedb under t.TempDir and a real status store; build it inside a
// synctest bubble.
type rig struct {
	lib     *sourcetest.Library
	ad      *adapter
	db      *store
	jobs    *status.Store
	status  *statusHook
	scanner *scan.Scanner
	set     *mediasource.Set
	stop    func()
	// bumped is the Scanner's Deps.Bumped.
	bumped func(context.Context, media.SourceID)
	policy language.Policy
	sched  mediasource.Schedule
	log    *slog.Logger
}

// deps is the Scanner's Deps over the rig.
func (r *rig) deps() scan.Deps {
	return scan.Deps{Store: r.db, Status: r.status, Logger: r.log, Schedule: r.sched, Bumped: r.bumped}
}

// newRig builds the rig over caps and sched; start runs it.
// rigConfig is what a rig option changes: the source's entry and the Set's
// catalogues.
type rigConfig struct {
	orders []mediasource.OrderCatalogue
	log    *slog.Logger
	cfg    mediasource.Config
}

type option func(*rigConfig)

func excluding(labels ...string) option {
	return func(c *rigConfig) { c.cfg.ExcludeTags = labels }
}

func mappedTo(to string) option {
	return func(c *rigConfig) { c.cfg.PathMappings = []mediasource.PathMapping{{From: "/movies", To: to}} }
}

// logs is a log both the Set and the Scanner write, read once they stop.
type logs struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func loggedTo(l *logs) option {
	return func(c *rigConfig) {
		c.log = slog.New(slog.NewTextHandler(l, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
}

func joinedBy(j mediasource.OrderCatalogue) option {
	return func(c *rigConfig) { c.orders = []mediasource.OrderCatalogue{j} }
}

func newRig(t *testing.T, caps mediasource.Capabilities, sched mediasource.Schedule, opts ...option) *rig {
	t.Helper()
	r := &rig{lib: &sourcetest.Library{}, sched: sched}
	r.ad = &adapter{Fake: sourcetest.NewFake(r.lib, caps)}
	kind := mediasource.AdapterKind{Type: "fake", Display: "Fake", New: func(mediasource.Config, mediasource.Deps) (mediasource.Adapter, error) { return r.ad, nil }}
	rc := rigConfig{cfg: mediasource.Config{ID: src, Type: "fake"}, orders: sourcetest.TVDBPlaces(), log: quiet()}
	for _, o := range opts {
		o(&rc)
	}
	r.log = rc.log
	set, err := mediasource.NewSet([]mediasource.AdapterKind{kind}, []mediasource.Config{rc.cfg}, mediasource.Deps{Logger: rc.log}, rc.orders)
	if err != nil {
		t.Fatal(err)
	}
	db, err := statedb.Open(t.Context(), statedb.Config{Dir: filepath.Join(t.TempDir(), "live"), Version: "test", Keys: statedbtest.Keys(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close(context.Background()) })
	p := languagetest.Policy(t, "en")
	r.policy = p
	statedbtest.AddSources(t, db, other, src)
	if err := db.Activate(t.Context(), statedb.Activation{Languages: p}); err != nil {
		t.Fatal(err)
	}
	r.db = &store{Store: db}
	if r.jobs, err = status.New(t.Context(), statustest.NewMemPersister()); err != nil {
		t.Fatal(err)
	}
	r.set = set
	r.status = &statusHook{Store: r.jobs}
	r.scanner = scan.New(r.deps(), set)
	return r
}

// statusHook is the rig's status store, with begin, when set, run inside
// every Begin before the record.
type statusHook struct {
	*status.Store
	begin func()
	mu    sync.Mutex
}

func (h *statusHook) Begin(ctx context.Context, j status.Job, stop func()) (status.Job, error) {
	h.mu.Lock()
	f := h.begin
	h.mu.Unlock()
	if f != nil {
		f()
	}
	return h.Store.Begin(ctx, j, stop)
}

func (h *statusHook) onBegin(f func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.begin = f
}

// setOf builds a Set holding each source of srcs, in id order, served by
// its adapter; the aired join answers every episode at its own place.
func setOf(t *testing.T, srcs map[media.SourceID]*adapter) *mediasource.Set {
	t.Helper()
	ids := slices.Sorted(maps.Keys(srcs))
	kinds := make([]mediasource.AdapterKind, 0, len(ids))
	cfgs := make([]mediasource.Config, 0, len(ids))
	for _, id := range ids {
		ad := srcs[id]
		typ := "fake-" + string(id)
		kinds = append(kinds, mediasource.AdapterKind{Type: typ, New: func(mediasource.Config, mediasource.Deps) (mediasource.Adapter, error) { return ad, nil }})
		cfgs = append(cfgs, mediasource.Config{ID: id, Type: typ})
	}
	set, err := mediasource.NewSet(kinds, cfgs, mediasource.Deps{Logger: quiet()}, sourcetest.TVDBPlaces())
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// newAdapter serves lib with caps.
func newAdapter(lib *sourcetest.Library, caps mediasource.Capabilities) *adapter {
	return &adapter{Fake: sourcetest.NewFake(lib, caps)}
}

// restart stops the scanner and runs a new one over the same Set, store
// and status, as a process restart would, the store's facts kept.
func (r *rig) restart(t *testing.T) {
	t.Helper()
	r.stop()
	r.scanner = scan.New(r.deps(), r.set)
	r.start(t)
}

func quiet() *slog.Logger { return slog.New(slog.DiscardHandler) }

// start runs the scanner until the test ends.
func (r *rig) start(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- r.scanner.Run(ctx) }()
	var once sync.Once
	r.stop = func() {
		once.Do(func() {
			cancel()
			if err := <-done; err != nil {
				t.Errorf("Run = %v", err)
			}
		})
	}
	t.Cleanup(r.stop)
	synctest.Wait()
}

// advance moves the bubble's clock by d and lets every loop settle.
func advance(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

// movieRoot is movie n with one item at /movies/n.mkv.
func movieRoot(n int) sourcetest.LibRoot {
	id := mediasource.NativeID(fmt.Sprint(n))
	return sourcetest.LibRoot{
		Root:  mediasource.Root{Native: movieRef(n), Title: fmt.Sprintf("Movie %d", n), External: media.ExternalIDs{TMDB: uint64(n)}, Scheme: media.TMDB},
		Items: []mediasource.Item{{Native: id, VideoPath: fmt.Sprintf("/movies/%d.mkv", n), External: media.ExternalIDs{TMDB: uint64(n)}}},
	}
}

func movieRef(n int) mediasource.NativeRef {
	return mediasource.NativeRef{ID: mediasource.NativeID(fmt.Sprint(n)), Kind: media.Movie}
}

// put lists movies from to through, each its own event.
func (r *rig) put(from, through int) {
	for n := from; n <= through; n++ {
		r.lib.Put(movieRoot(n))
	}
}

// listed answers the stored roots' titles in key order.
func (r *rig) listed(t *testing.T) []string {
	t.Helper()
	rowsPage, err := r.db.Roots(t.Context(), statedb.RootFilter{}, statedb.From{}, 500)
	rows := rowsPage.Rows
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.Root.Title)
	}
	slices.Sort(out)
	return out
}

// head is the Fake's head cursor now.
func (r *rig) head(t *testing.T) []byte {
	t.Helper()
	_, c, err := r.ad.Fake.Changes(t.Context(), mediasource.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := c.MarshalBinary()
	return b
}

// stored is the cursor the store holds, nil when none.
func (r *rig) stored(t *testing.T) []byte {
	t.Helper()
	c, ok, err := r.db.Store.SourceCursor(t.Context(), src)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		return nil
	}
	b, _ := c.Position.MarshalBinary()
	return b
}

// storeCursor completes one empty batch pass storing the Fake's head over
// its probe's cursor kinds, as an earlier run of the loop would have.
func (r *rig) storeCursor(t *testing.T) []byte {
	t.Helper()
	_, c, err := r.ad.Fake.Changes(t.Context(), mediasource.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	pr, err := r.ad.Probe(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	r.point(t, &statedb.Cursor{Position: c, Proof: pr.Instance, Kinds: pr.Capabilities.CursorKinds()})
	b, _ := c.MarshalBinary()
	return b
}

// point stores c as src's cursor.
func (r *rig) point(t *testing.T, c *statedb.Cursor) {
	t.Helper()
	if err := r.db.Store.BeginRead(src, statedb.Scope{}).End(t.Context(), statedb.End{Cursor: c}); err != nil {
		t.Fatal(err)
	}
}

// condView is a source condition's facts.
type condView struct {
	Cause, Catalogue, Series string
	Others                   float64
}

// alert answers the condition code holds for src, false when none.
func (r *rig) alert(code status.ConditionCode) (condView, bool) {
	snap, _ := r.jobs.Snapshot()
	for _, c := range snap.Conditions {
		if c.Code == string(code) && c.ID == string(src) {
			var v condView
			v.Cause, _ = c.Facts.Text(status.FactCause)
			v.Catalogue, _ = c.Facts.Text(status.FactCatalogue)
			v.Series, _ = c.Facts.Text(status.FactSeries)
			v.Others, _ = c.Facts.Number(status.FactOtherCount)
			return v, true
		}
	}
	return condView{}, false
}

// wantHeld checks that the series of titles, in order, are named as waiting for an
// order nobody can read, and that the condition of their own names the first.
func (r *rig) wantHeld(t *testing.T, when string, titles ...string) {
	t.Helper()
	held := r.scanner.Held(src)
	if a, raised := r.alert(sourceAlert); raised || !slices.Equal(held, titles) {
		t.Errorf("%s: held %q, source alert %+v, %v; want %q held and no source alert", when, held, a, raised, titles)
	}
	var want condView
	if len(titles) > 0 {
		want = condView{Series: titles[0], Others: float64(len(titles) - 1)}
	}
	if a, raised := r.alert(status.CodeSeriesOrder); raised != (len(titles) > 0) || a != want {
		t.Errorf("%s: series_order is %+v, %v; want %+v", when, a, raised, want)
	}
}

// scanWork drains and answers the queued Scan work's instances.
func (r *rig) scanWork(t *testing.T) int {
	t.Helper()
	ws, err := r.db.NextWork(t.Context(), 500)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, w := range ws {
		if w.Cause == statedb.Scan {
			n++
		}
	}
	if err := r.db.AckWork(t.Context(), ws); err != nil {
		t.Fatal(err)
	}
	return n
}

// liveJobs answers the live jobs of kind, newest first.
func (r *rig) liveJobs(kind status.Kind) []status.Job {
	snap, _ := r.jobs.Snapshot()
	var out []status.Job
	for _, j := range snap.Jobs {
		if j.Kind == kind && j.State != status.Done {
			out = append(out, j)
		}
	}
	return out
}

// job reads id's current record.
func (r *rig) job(t *testing.T, id status.JobID) status.Job {
	t.Helper()
	j, ok, err := r.jobs.Get(t.Context(), id)
	if err != nil || !ok {
		t.Fatalf("Get(%s) = %v, %v", id, ok, err)
	}
	return j
}

// gaps answers the time between consecutive calls, and from since to the
// first.
func gaps(since time.Time, calls []call) []time.Duration {
	out := make([]time.Duration, 0, len(calls))
	prev := since
	for _, c := range calls {
		out = append(out, c.at.Sub(prev))
		prev = c.at
	}
	return out
}

// blockWalk makes the walk yield nothing until its context ends, and
// answers a channel closed once it has started.
func (a *adapter) blockWalk() <-chan struct{} {
	started := make(chan struct{})
	var once sync.Once
	a.setItems(func(ctx context.Context, _ func(mediasource.Root, []mediasource.Item) error, _ mediasource.Unread) error {
		once.Do(func() { close(started) })
		<-ctx.Done()
		return &mediasource.SourceError{Cause: mediasource.Unreachable, Err: ctx.Err()}
	})
	return started
}

// walkStarted fails the test unless the walk blockWalk installed has
// started; it never blocks, so the bubble's clock stays where the test put it.
func walkStarted(t *testing.T, started <-chan struct{}) {
	t.Helper()
	select {
	case <-started:
	default:
		t.Fatalf("at %v no walk has started", time.Now())
	}
}

func unreachable(msg string) *mediasource.SourceError {
	return &mediasource.SourceError{Cause: mediasource.Unreachable, Err: errtext.New(msg), Detail: msg}
}

var movieCaps = mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Movie: {Changes: true}}, Folders: true}

func sameBytes(a, b []byte) bool { return bytes.Equal(a, b) }
