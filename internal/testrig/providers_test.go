package testrig

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/keyenc"
	"github.com/cplieger/subflux/internal/embedded"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/gestdown"
	"github.com/cplieger/subflux/internal/provider/providertest"
	"github.com/cplieger/subflux/internal/providercalls"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/search/searchtest"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
	"github.com/cplieger/subflux/internal/syncsched"
	"github.com/cplieger/subflux/internal/timing"
	"go.yaml.in/yaml/v4"
)

// plainHasher fingerprints a credential as itself.
type plainHasher struct{}

func (plainHasher) Hash(_ context.Context, c string) (string, error) { return c, nil }
func (plainHasher) Verify(_ context.Context, fp, c string) (bool, error) {
	return fp == c, nil
}

// recordedGestdown serves Gestdown's recorded Breaking Bad answers, bbSRT
// for ctrlHD's download alone and a 404 for season 2, fails the test on any
// other route, and records each request's path.
type recordedGestdown struct {
	t     *testing.T
	paths []string
	mu    sync.Mutex
}

// bbShow is Gestdown's recorded show id for TVDB series 81189, and
// ctrlHD its recorded Bluray-CtrlHD English subtitle of S01E01.
const (
	bbShow = "1WLU6zJky4nlJQa5oojv5R"
	ctrlHD = "5p45mvzz1jBNntcbV3ghQX"
	bbSRT  = "1\n00:00:01,000 --> 00:00:02,000\nHello\n"
)

func (g *recordedGestdown) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.paths = append(g.paths, r.URL.Path)
	g.mu.Unlock()
	recorded := map[string]string{
		"/shows/external/tvdb/81189": "shows-tvdb-81189.json",
		"/shows/" + bbShow + "/1/en": "season-1-English.json",
	}
	if name, ok := recorded[r.URL.Path]; ok {
		b, err := os.ReadFile(filepath.Join(moduleRoot, "internal", "provider", "gestdown", "testdata", name))
		if err != nil {
			g.t.Error(err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(b)
		return
	}
	switch r.URL.Path {
	case "/subtitles/download/" + ctrlHD:
		_, _ = w.Write([]byte(bbSRT))
	case "/shows/" + bbShow + "/2/en":
		http.NotFound(w, r)
	default:
		g.t.Errorf("unexpected request %s", r.URL.Path)
		http.NotFound(w, r)
	}
}

func (g *recordedGestdown) requests() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.paths)
}

// breakingBad is Breaking Bad's root (TVDB 81189) in the aired order.
var breakingBad = mediasource.Root{
	Native: mediasource.NativeRef{ID: "81189", Kind: media.Episode}, Title: "Breaking Bad",
	External: media.ExternalIDs{TVDB: 81189}, Year: 2008, Order: mediasource.Order{ID: "official", Label: "Aired", KeyOrder: true},
	Scheme: media.TVDB,
}

// bbEpisode is Breaking Bad's episode S<season>E<n>, its video a CtrlHD
// BluRay release.
func bbEpisode(season, n int, title string) mediasource.Item {
	name := "Breaking.Bad.S" + two(season) + "E" + two(n) + ".720p.BluRay.x264-CtrlHD"
	at := media.Numbering{Scheme: media.TVDB, Season: season, Episode: n}
	return mediasource.Item{
		Native: mediasource.NativeID("bb" + two(season) + two(n)), Title: title,
		VideoPath: filepath.Join("Breaking Bad", "Season "+two(season), name+".mkv"), SceneName: name,
		Numbering: at, SeriesNumbering: at,
	}
}

func two(n int) string { return string(rune('0'+n/10)) + string(rune('0'+n%10)) }

// engineRig is one engine's world over a real store: sonarr active, a
// media root holding the videos, a running writer, an aligner delivering
// bbSRT verified, and Gestdown's entry over the recordings.
type engineRig struct {
	t       *testing.T
	db      *statedb.Store
	st      *status.Store
	funnel  *providercalls.Funnel
	writer  *mediawrite.Writer
	stop    func()
	policy  language.Policy
	items   []mediasource.Item
	dir     string
	dbPath  string
	starts  *search.Starts
	aligner *searchtest.Aligner
}

func newEngineRig(t *testing.T) *engineRig {
	t.Helper()
	r := &engineRig{t: t, dir: t.TempDir(), dbPath: filepath.Join(t.TempDir(), "state.bolt"), starts: search.NewStarts()}
	// The writer takes an empty root for an unmounted one.
	if err := os.WriteFile(filepath.Join(r.dir, ".root"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte("default: [{tag: en}]"), &doc); err != nil {
		t.Fatal(err)
	}
	p, errs := language.ParsePolicy(doc.Content[0])
	if errs != nil {
		t.Fatal(errs)
	}
	r.policy = p
	st, err := status.New(t.Context(), statustest.NewMemPersister())
	if err != nil {
		t.Fatal(err)
	}
	r.st = st
	cues, err := timing.ParseCues([]byte(bbSRT))
	if err != nil {
		t.Fatal(err)
	}
	r.aligner = searchtest.NewAligner(searchtest.Result{Aligned: syncsched.Aligned{
		Timing: timing.Identity{}, Cues: cues,
		Outcome: timing.Outcome{Verdict: timing.Verified, Method: timing.MethodReference, Decision: timing.Decision{Action: timing.ActionReference}},
	}})
	r.open()
	t.Cleanup(r.close)
	return r
}

// open opens the rig's store, activates it and runs a writer and a funnel
// over it.
func (r *engineRig) open() {
	r.t.Helper()
	db, err := statedb.Open(r.dbPath)
	if err != nil {
		r.t.Fatal(err)
	}
	r.db = db
	if err := db.Activate(r.t.Context(), statedb.Activation{Sources: []media.SourceID{"sonarr"}, Languages: r.policy}); err != nil {
		r.t.Fatal(err)
	}
	r.funnel = providercalls.NewFunnel(db, plainHasher{}, r.st)
	r.writer = mediawrite.New(mediawrite.Deps{Store: db, Roots: r, Alerts: r.st, Policy: db.Policy})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.writer.Run(ctx) }()
	r.stop = func() {
		cancel()
		if err := <-done; err != nil {
			r.t.Errorf("writer Run: %v", err)
		}
	}
}

// close stops the writer and closes the store once, so the cleanup after a
// reopen that failed never waits on the closed writer again.
func (r *engineRig) close() {
	if r.stop != nil {
		r.stop()
		r.stop = nil
	}
	if r.db != nil {
		_ = r.db.Close()
		r.db = nil
	}
}

// reopen restarts the process state over the same store and media.
func (r *engineRig) reopen() {
	r.t.Helper()
	r.close()
	r.open()
}

// MediaRoots is the rig's one media root, always complete.
func (r *engineRig) MediaRoots(context.Context) ([]string, bool) { return []string{r.dir}, true }

// RootOrigins names no root's origin.
func (*engineRig) RootOrigins(string) []string { return nil }

// Evidence reads breakingBad as the items seed saw, in aired order and
// titled in English.
func (r *engineRig) Evidence(_ context.Context, _ media.SourceID, root mediasource.NativeRef) (mediasource.SeriesEvidence, bool, error) {
	if root != breakingBad.Native {
		return mediasource.SeriesEvidence{}, false, nil
	}
	c := mediasource.Catalogue{Scheme: media.TVDB, ID: 1}
	titles := mediasource.TitleSet{Language: "eng", Found: true}
	for i, it := range r.items {
		id := uint64(1000 + i)
		c.Episodes = append(c.Episodes, mediasource.CatalogueEpisode{ID: id, Season: it.Numbering.Season, Episode: it.Numbering.Episode})
		titles.Titles = append(titles.Titles, mediasource.EpisodeTitle{ID: id, Title: it.Title})
	}
	return mediasource.SeriesEvidence{Catalogue: c, Titles: []mediasource.TitleSet{titles}}, true, nil
}

// seed has sonarr see items under breakingBad, writes each video with a
// stored probe, and returns each item's instance.
func (r *engineRig) seed(items ...mediasource.Item) []statedb.InstanceID {
	r.t.Helper()
	ctx := r.t.Context()
	for i := range items {
		items[i].VideoPath = filepath.Join(r.dir, items[i].VideoPath)
		if err := os.MkdirAll(filepath.Dir(items[i].VideoPath), 0o750); err != nil {
			r.t.Fatal(err)
		}
		b := make([]byte, 256<<10)
		b[0] = 1
		if err := os.WriteFile(items[i].VideoPath, b, 0o600); err != nil {
			r.t.Fatal(err)
		}
	}
	r.items = items
	pass, err := r.db.BeginPass(ctx, "sonarr", statedb.PassScope{})
	if err != nil {
		r.t.Fatal(err)
	}
	if err := r.db.ObserveItems(ctx, "sonarr", pass, breakingBad, items); err != nil {
		r.t.Fatal(err)
	}
	var ids []statedb.InstanceID
	for _, it := range items {
		row, found, err := r.db.ItemRow(ctx, keyOf(r.t, it))
		if err != nil || !found || row.Inst == 0 {
			r.t.Fatalf("ItemRow = %v, %v, %v", row.Inst, found, err)
		}
		info, err := os.Stat(it.VideoPath)
		if err != nil {
			r.t.Fatal(err)
		}
		probe := statedb.VideoProbe{FPS: 23.976, Stamp: statedb.VideoStamp{Size: info.Size(), MtimeNs: info.ModTime().UnixNano()}}
		if err := r.db.PutEmbedded(ctx, row.Inst, probe); err != nil {
			r.t.Fatal(err)
		}
		ids = append(ids, row.Inst)
	}
	return ids
}

func keyOf(t *testing.T, it mediasource.Item) media.Key {
	t.Helper()
	k, ok := media.Choose(media.Episode, breakingBad.External, it.Numbering)
	if !ok {
		t.Fatal("no key")
	}
	return k
}

// engine builds an engine over gestdown's entry, enabled with no settings.
func (r *engineRig) engine() *search.Engine {
	r.t.Helper()
	cfg, errs := search.ParseConfig(nil, r.policy)
	if errs != nil {
		r.t.Fatal(errs)
	}
	entry := gestdown.NewEntry()
	deps := search.Deps{
		Starts: r.starts, Store: r.db, Funnel: r.funnel, Writer: r.writer,
		Prober: embedded.New(r.db), Aligner: r.aligner, Evidence: r, Status: r.st,
	}
	e, err := search.New(deps, []provider.Entry{entry}, []provider.Config{providertest.Config(r.t, entry, "")}, r.policy, cfg, timing.Config{})
	if err != nil {
		r.t.Fatal(err)
	}
	return e
}

// drain runs e's Drain under ctx until 10 minutes pass and the bubble is
// idle, then ends it.
func drain(t *testing.T, ctx context.Context, e *search.Engine) {
	t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- e.Drain(ctx) }()
	time.Sleep(10 * time.Minute)
	synctest.Wait()
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Drain = %v, want context.Canceled", err)
	}
}

func (r *engineRig) enqueue(ids ...statedb.InstanceID) {
	r.t.Helper()
	if err := r.db.EnqueueWork(r.t.Context(), ids, statedb.Scan); err != nil {
		r.t.Fatal(err)
	}
}

// queued counts the work table's rows, deferred ones included.
func (r *engineRig) queued() int {
	r.t.Helper()
	in, err := r.db.Inspect(r.t.Context(), statedb.InspectOptions{})
	if err != nil {
		r.t.Fatal(err)
	}
	for _, ns := range in.Namespaces {
		for _, tb := range ns.Tables {
			if tb.Name == "work" {
				return tb.Rows
			}
		}
	}
	r.t.Fatal("no work table")
	return 0
}

// subtitles are the .srt names beside inst's video.
func (r *engineRig) subtitles(inst statedb.InstanceID) []string {
	r.t.Helper()
	in, _, err := r.db.Instance(r.t.Context(), inst)
	if err != nil {
		r.t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Dir(in.VideoPath))
	if err != nil {
		r.t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".srt") {
			out = append(out, e.Name())
		}
	}
	return out
}

// TestEngineScanDeliversAndBacksOff drives the engine end to end over a
// real store, the real writer and Gestdown's recorded answers: Scan work
// for an episode Gestdown has subtitles for is delivered, and for one it
// has none for books a no-result row, so a rescan after a restart asks
// Gestdown nothing for it.
func TestEngineScanDeliversAndBacksOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newEngineRig(t)
		g := &recordedGestdown{t: t}
		ctx := providertest.Serve(t, t.Context(), g, "api.gestdown.info")
		pilot, next := bbEpisode(1, 1, "Pilot"), bbEpisode(2, 1, "Seven Thirty-Seven")
		ids := r.seed(pilot, next)
		served, empty := ids[0], ids[1]

		e := r.engine()
		time.Sleep(time.Hour)
		r.enqueue(served, empty)
		drain(t, ctx, e)

		stem := strings.TrimSuffix(filepath.Base(pilot.VideoPath), ".mkv")
		if subs := r.subtitles(served); !slices.Equal(subs, []string{stem + ".en.srt"}) {
			t.Fatalf("subtitles %q, want the unnumbered %s.en.srt", subs, stem)
		}
		recs, err := r.db.Files(t.Context(), served)
		if err != nil || len(recs) != 1 || recs[0].Provenance == nil {
			t.Fatalf("records %+v, %v; want one delivered", recs, err)
		}
		rec := recs[0]
		p := rec.Provenance
		if rec.Ordinal != 0 || rec.Locked || p.Manual {
			t.Errorf("record %+v, want an automatic delivery: no ordinal, unlocked", rec)
		}
		if p.Provider != string(gestdown.ID) || p.Release != "Bluray-CtrlHD" || p.MatchedBy != rank.ID || p.Fit != rank.SameRelease {
			t.Errorf("provenance %+v, want gestdown's Bluray-CtrlHD matched by id at same_release", p)
		}
		if p.Facts.Source != rank.Same || p.Facts.Group != rank.Same {
			t.Errorf("facts %+v, want the source and the group the video's", p.Facts)
		}
		if p.Timing.Verdict != timing.Verified {
			t.Errorf("timing %+v, want the aligner's verified outcome", p.Timing)
		}
		rows, _, err := r.db.History(t.Context(), statedb.ItemHistory(keyOf(t, pilot)), "", 100)
		if err != nil {
			t.Fatal(err)
		}
		// The attempt key is the SHA-256 of the keyenc join of the provider
		// id and the Ref's token (design 8.3).
		key := sha256.Sum256([]byte(keyenc.Join(string(gestdown.ID), ctrlHD)))
		if i := slices.IndexFunc(rows, func(d statedb.Download) bool { return d.Candidate == key }); i < 0 || !rows[i].Delivered || rows[i].Attempt != 1 {
			t.Errorf("download rows %+v, want %s's attempt 1 delivered", rows, ctrlHD)
		}
		k := keyOf(t, next)
		noRows, err := r.db.NoResults(t.Context(), k.Root(), 2)
		if err != nil {
			t.Fatal(err)
		}
		en, _ := language.Parse("en")
		if len(noRows) != 1 || noRows[0].Provider != string(gestdown.ID) || noRows[0].Tag != en || noRows[0].Count != 1 {
			t.Fatalf("season 2 no-result rows %+v, want one of gestdown's for en, count 1", noRows)
		}
		if subs := r.subtitles(empty); len(subs) != 0 {
			t.Errorf("subtitles %q beside the unanswered episode", subs)
		}
		if n := r.queued(); n != 0 {
			t.Errorf("%d work rows left, want both acknowledged", n)
		}

		r.reopen()
		before := len(g.requests())
		e = r.engine()
		r.enqueue(empty)
		drain(t, ctx, e)
		if asked := g.requests()[before:]; len(asked) != 0 {
			t.Errorf("the rescan sent %q, want nothing while the no-result row holds", asked)
		}
		if n := r.queued(); n != 0 {
			t.Errorf("%d work rows left after the rescan, want it acknowledged", n)
		}
	})
}
