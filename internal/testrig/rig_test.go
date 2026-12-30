package testrig

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cplieger/access"
	"github.com/cplieger/access/accessdb"
	"github.com/cplieger/access/account"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/subflux/internal/adminsock"
	"github.com/cplieger/subflux/internal/app"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/language/languagetest"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/arr/arrtest"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/number"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/statedb/statedbtest"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/timing"
)

// get asks the product listener for path; ops asks the ops listener.
func get(t *testing.T, r *Rig, path string) (int, string) {
	t.Helper()
	return fetch(t, r, r.URL+path, "")
}

func ops(t *testing.T, r *Rig, path string) (int, string) {
	t.Helper()
	return fetch(t, r, r.OpsURL+path, "")
}

// fetch GETs url, with Host host when set.
func fetch(t *testing.T, r *Rig, url, host string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	if host != "" {
		req.Host = host
	}
	resp, err := r.Client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(b)
}

func metric(t *testing.T, r *Rig, line string) bool {
	t.Helper()
	_, body := ops(t, r, "/metrics")
	return strings.Contains(body, line+"\n")
}

func TestRequestRecordedByRoute(t *testing.T) {
	r := Start(t, Options{})
	const series = `subflux_http_requests_total{method="GET",path="/{$}",status="200"}`
	_, before := ops(t, r, "/metrics")
	if code, _ := get(t, r, "/"); code != http.StatusOK {
		t.Fatalf("/ = %d", code)
	}
	_, after := ops(t, r, "/metrics")
	if count(before, series)+1 != count(after, series) {
		t.Errorf("the page request did not raise %s by one:\n%s", series, after)
	}
	if !strings.Contains(after, "subflux_http_request_duration_seconds_count ") {
		t.Errorf("no duration observed:\n%s", after)
	}
}

// count reads series' value from an exposition, 0 when absent.
func count(body, series string) int {
	for line := range strings.SplitSeq(body, "\n") {
		if v, ok := strings.CutPrefix(line, series+" "); ok {
			n := 0
			for _, c := range v {
				n = n*10 + int(c-'0')
			}
			return n
		}
	}
	return 0
}

func TestRecoveredPanicCounted(t *testing.T) {
	r := Start(t, Options{Mutate: func(c *app.Config) {
		c.Routes = func(mux *http.ServeMux) {
			mux.HandleFunc("GET /panic", func(http.ResponseWriter, *http.Request) { panic("boom") })
		}
	}})
	if code, _ := get(t, r, "/panic"); code != http.StatusInternalServerError {
		t.Errorf("a panicking route answered %d, want 500", code)
	}
	if !metric(t, r, "subflux_panics_total 1") {
		t.Error("subflux_panics_total did not reach 1")
	}
}

// TestBootOverRealStore: a second start finds the account and the languages the
// first one left.
func TestBootOverRealStore(t *testing.T) {
	const name = "somebody@home"
	first := Start(t, Options{})
	english(t, first)
	if _, err := first.Accounts.Account().SetupWithPassword(t.Context(), account.Client{Host: "127.0.0.1:8374", Peer: netip.MustParseAddr("127.0.0.1"), Direct: true, Secure: true}, account.SetupPassword{Username: name, Password: access.NewSecret("a long enough sentence for a test")}); err != nil {
		t.Fatal(err)
	}
	if err := first.Stop(); err != nil {
		t.Fatal(err)
	}
	second := Start(t, Options{Mutate: func(c *app.Config) { c.Paths = first.Paths }})
	db, err := second.Store.Accounts()
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Read(t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, found, err := accessdb.In(tx).UserByUsername(ctx, name)
		if !found {
			t.Error("the account is gone after a second start")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got := second.Store.Policy().Digest(); got != languagetest.Policy(t, "en").Digest() {
		t.Error("the languages after a second start are not the ones saved before it")
	}
}

// put edits a section of r's library in its own save.
func put[T any](t *testing.T, r *Rig, s *settings.Section[T], edit func(*T)) {
	t.Helper()
	if err := r.Store.DB().Save(t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, err := s.Change(ctx, tx, "a test", func(v *T) error { edit(v); return nil })
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// english wants a standard English subtitle of every video.
func english(t *testing.T, r *Rig) {
	t.Helper()
	en, _ := language.Parse("en")
	put(t, r, r.Settings.Languages, func(l *language.Settings) {
		l.Default = []language.Wanted{{Tag: en, Variants: []language.Variant{language.Standard}, HICounts: true}}
	})
	want := languagetest.Policy(t, "en").Digest()
	if !eventually(func() bool { return r.Store.Policy().Digest() == want }) {
		t.Fatal("the saved languages were not put in force")
	}
}

// addTV stores the Sonarr source tv at url, on, with /media/tv mapped to root
// when it is not empty.
func addTV(t *testing.T, r *Rig, url, root string) {
	t.Helper()
	c := arrtest.Config("sonarr", url, "")
	c.ID, c.Enabled = "tv", true
	if root != "" {
		c.PathMappings = []mediasource.PathMapping{{From: "/media/tv", To: root}}
	}
	if err := r.Store.Change(t.Context(), "add a source of a test", func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, err := r.Store.AddSource(ctx, tx, &c)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// scriptish matches a script element, an inline event handler or a
// javascript: URL.
var scriptish = regexp.MustCompile(`(?i)<script|\son[a-z]+\s*=|javascript:`)

func TestPlaceholderHasNoScript(t *testing.T) {
	r := Start(t, Options{})
	code, body := get(t, r, "/")
	if code != http.StatusOK || !strings.Contains(body, "being rebuilt") {
		t.Fatalf("/ = %d %q", code, body)
	}
	if scriptish.MatchString(body) {
		t.Errorf("the placeholder carries script:\n%s", body)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, r.URL+"/", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := r.Client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("CSP %q, want default-src 'none'", csp)
	}
	if code, _ := get(t, r, "/elsewhere"); code != http.StatusNotFound {
		t.Errorf("/elsewhere = %d, want 404", code)
	}
}

func eventually(cond func() bool) bool { return within(readyBudget, cond) }

// within polls cond until it holds or d passes.
func within(d time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return cond()
}

// sonarrRecording is the recorded Sonarr v5 the source rigs serve.
var sonarrRecording = filepath.Join(moduleRoot, "internal", "mediasource", "sonarr", "testdata", "v5-api-v5")

// tvdbOnly answers for every token the catalogue placing each TVDB episode at
// its own place.
func tvdbOnly(masked.Secret) []mediasource.OrderCatalogue { return sourcetest.TVDBPlaces() }

// sourceRig is a rig wanting English with one Sonarr source, tv, at url, asked
// for changes every 10 seconds. The catalogues are sourcetest.TVDBPlaces, so no
// rig reaches SkyHook.
func sourceRig(t *testing.T, url, root string) *Rig {
	t.Helper()
	r := Start(t, Options{Mutate: func(c *app.Config) { c.Orders = tvdbOnly }})
	english(t, r)
	put(t, r, r.Settings.Scan, func(s *mediasource.ScheduleSettings) { s.ChangeMs = number.Of(10 * time.Second) })
	addTV(t, r, url, root)
	return r
}

// endedJob waits up to d for a job of kind on source tv to end, and answers
// its outcome.
func endedJob(t *testing.T, st *status.Store, kind status.Kind, d time.Duration) status.Outcome {
	t.Helper()
	var out status.Outcome
	if !within(d, func() bool {
		snap, _ := st.Snapshot()
		i := slices.IndexFunc(snap.Jobs, func(j status.Job) bool { return j.Kind == kind && j.Source == "tv" && j.State == status.Done })
		if i >= 0 {
			out = snap.Jobs[i].Outcome
		}
		return i >= 0
	}) {
		t.Fatalf("no %v job on tv ended within %v", kind, d)
	}
	return out
}

// importRecord is Sonarr's history answer holding one folder import into
// Firefly (series 2188) dated at, shaped as the recording's own import.
func importRecord(t *testing.T, srv *arrtest.Server, at time.Time) []byte {
	t.Helper()
	var recs []map[string]any
	if err := json.Unmarshal(srv.Body("history-since.json"), &recs); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(recs, func(r map[string]any) bool { return r["eventType"] == "downloadFolderImported" })
	if i < 0 {
		t.Fatal("the recording holds no folder import")
	}
	rec := recs[i]
	rec["id"], rec["seriesId"], rec["episodeId"], rec["date"] = 970001, 2188, 180639, at.UTC().Format(time.RFC3339)
	b, err := json.Marshal([]map[string]any{rec})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// fireflyFiles counts the recorded Firefly episodes that have a file.
func fireflyFiles(t *testing.T, srv *arrtest.Server) int {
	t.Helper()
	var eps []struct{ HasFile bool }
	if err := json.Unmarshal(srv.Body("episode-2188.json"), &eps); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range eps {
		if e.HasFile {
			n++
		}
	}
	return n
}

func TestRigSourceImportFlow(t *testing.T) {
	srv := arrtest.Load(t, sonarrRecording)
	imports := importRecord(t, srv, time.Now())
	var imported atomic.Bool
	srv.Handle("/api/v5/history/since", func(w http.ResponseWriter, _ *http.Request) {
		if imported.Load() {
			srv.Write(w, http.StatusOK, imports)
			return
		}
		srv.Write(w, http.StatusOK, []byte("[]"))
	})
	files := fireflyFiles(t, srv)
	r := sourceRig(t, srv.URL(), "")
	if o := endedJob(t, r.Status, status.Scan, readyBudget); o != status.Succeeded {
		t.Fatalf("the whole pass ended %v", o)
	}
	// The search takes a video out of the line at once, so the line's own table
	// notes who comes into it.
	inLine := func(do func(ctx context.Context, tx *sqlitestore.Tx) error) {
		t.Helper()
		if err := r.Store.DB().Save(t.Context(), do); err != nil {
			t.Fatal(err)
		}
	}
	inLine(func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, err := tx.ExecContext(ctx, "create temp table came (video integer primary key)")
		for _, on := range []string{"insert", "update"} {
			if err == nil {
				_, err = tx.ExecContext(ctx, fmt.Sprintf("create temp trigger came_%[1]s after %[1]s on main.queue when new.cause = %[2]d begin insert or ignore into came values (new.video); end", on, statedb.Import))
			}
		}
		return err
	})
	imported.Store(true)
	o := endedJob(t, r.Status, status.Import, 3*readyBudget)
	var came int
	inLine(func(ctx context.Context, tx *sqlitestore.Tx) error {
		return tx.QueryRowContext(ctx, "select count(*) from came").Scan(&came)
	})
	if o != status.Succeeded {
		t.Fatalf("the import batch ended %v", o)
	}
	if came != files {
		t.Errorf("the import put %d videos in line, want Firefly's %d files in English", came, files)
	}
}

// closedURL is an http URL on a loopback port nothing listens on.
func closedURL(t *testing.T) string {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	url := "http://" + ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return url
}

func TestRigBootWithArrDown(t *testing.T) {
	r := sourceRig(t, closedURL(t), "")
	if !eventually(func() bool { return metric(t, r, `subflux_condition{code="source",id="tv"} 1`) }) {
		_, body := ops(t, r, "/metrics")
		t.Errorf("an unreachable source raised no source condition:\n%s", body)
	}
	if code, _ := ops(t, r, "/healthz"); code != http.StatusOK {
		t.Errorf("/healthz = %d with the source down, want 200", code)
	}
}

// fireflyVideo is the recorded Firefly S01E01's file, as Sonarr reports it.
const fireflyVideo = "/media/tv/Firefly (2002) {imdb-tt0303461}/Season 01/Firefly (2002) - S01E01 - Serenity [DSNP][WEBDL-1080p][EAC3 5.1][h264]-FLUX.mkv"

// mediaRig is a sourceRig whose tv maps /media/tv to a temp media root holding
// Firefly S01E01's video.
type mediaRig struct {
	*Rig
	// root is the local media root; video the local Firefly S01E01.
	root, video string
}

func newMediaRig(t *testing.T, url string) *mediaRig {
	t.Helper()
	m := &mediaRig{root: filepath.Join(t.TempDir(), "tv")}
	m.video = filepath.Join(m.root, strings.TrimPrefix(fireflyVideo, "/media/tv/"))
	if err := os.MkdirAll(filepath.Dir(m.video), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m.video, []byte("video"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.Rig = sourceRig(t, url, m.root)
	return m
}

// firefly waits for the first whole pass of tv and answers Firefly S01E01's instance.
func (m *mediaRig) firefly(t *testing.T) statedb.InstanceID {
	t.Helper()
	if o := endedJob(t, m.Status, status.Scan, readyBudget); o != status.Succeeded {
		t.Fatalf("the whole pass ended %v", o)
	}
	k, ok := media.Choose(media.Episode, media.ExternalIDs{TVDB: 78874}, media.Numbering{Scheme: media.TVDB, Season: 1, Episode: 1})
	if !ok {
		t.Fatal("no key for Firefly S01E01")
	}
	row, found, err := statedbtest.ItemRow(t.Context(), m.Store, k)
	if err != nil || !found || row.Inst == 0 {
		t.Fatalf("ItemRow(%s) = %v, %v, %v; want Firefly S01E01's instance", k, row.Inst, found, err)
	}
	return row.Inst
}

// deliver delivers an English SRT saying text for inst through the writer.
func (m *mediaRig) deliver(t *testing.T, inst statedb.InstanceID, text string) statedb.FileRecord {
	t.Helper()
	cues, err := timing.ParseCues([]byte("1\n00:00:01,000 --> 00:00:02,000\n" + text + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	en, _ := language.Parse("en")
	ctx, cancel := context.WithTimeout(t.Context(), readyBudget)
	defer cancel()
	rec, err := m.Writer.Deliver(ctx, mediawrite.Delivery{
		Inst: inst, Tag: en, Target: en, Variant: language.Standard, Cues: cues, Timing: timing.Identity{},
		Provenance: statedb.Provenance{Provider: "opensubtitles", Release: "Firefly.S01E01"},
		Run:        statedb.RunID{1}, Attempt: 1, Candidate: sha256.Sum256([]byte(text)),
	})
	if err != nil {
		t.Fatalf("Deliver = %v", err)
	}
	return rec
}

// rescans counts the RescanSeries commands srv receives per series, each
// answered by answer when set, else accepted.
type rescans struct {
	answer func(w http.ResponseWriter, r *http.Request)
	got    map[int]int
	mu     sync.Mutex
}

func countRescans(srv *arrtest.Server, answer func(http.ResponseWriter, *http.Request)) *rescans {
	c := &rescans{got: map[int]int{}, answer: answer}
	srv.Handle("/api/v5/command", func(w http.ResponseWriter, r *http.Request) {
		var cmd struct {
			Name     string `json:"name"`
			SeriesID int    `json:"seriesId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&cmd); err == nil && cmd.Name == "RescanSeries" {
			c.mu.Lock()
			c.got[cmd.SeriesID]++
			c.mu.Unlock()
		}
		if c.answer != nil {
			c.answer(w, r)
			return
		}
		srv.Write(w, http.StatusCreated, []byte(`{"id":7}`))
	})
	return c
}

func (c *rescans) of(series int) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.got[series]
}

func TestRigDeliveryRescansSource(t *testing.T) {
	srv := arrtest.Load(t, sonarrRecording)
	sent := countRescans(srv, nil)
	m := newMediaRig(t, srv.URL())
	m.deliver(t, m.firefly(t), "Hello")
	if !eventually(func() bool { return sent.of(2188) > 0 }) {
		t.Fatal("Sonarr received no RescanSeries for Firefly after the delivery")
	}
	// A duplicate could only come from a later batch, after mediarefresh's
	// 5 s debounce.
	time.Sleep(7 * time.Second)
	if n := sent.of(2188); n != 1 {
		t.Errorf("Sonarr received %d RescanSeries for Firefly, want 1", n)
	}
}

func TestRigWriteNeverWaitsOnSink(t *testing.T) {
	srv := arrtest.Load(t, sonarrRecording)
	hung := make(chan struct{}, 1)
	sent := countRescans(srv, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case hung <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	})
	m := newMediaRig(t, srv.URL())
	inst := m.firefly(t)
	m.deliver(t, inst, "Hello")
	select {
	case <-hung:
	case <-time.After(readyBudget):
		t.Fatal("the rescan never reached the hung Sonarr")
	}
	start := time.Now()
	m.deliver(t, inst, "Hello again")
	if d := time.Since(start); d > 2*time.Second || sent.of(2188) != 1 {
		t.Errorf("a delivery with the rescan hung took %v with %d rescans sent, want it at once beside the one", d, sent.of(2188))
	}
}

// agrees fails t unless rec's file, rec and its baseline agree: the file
// holds rec's bytes, and they are the baseline rendered under rec's timing,
// want.
func (m *mediaRig) agrees(t *testing.T, rec statedb.FileRecord, want timing.Timing, text string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(filepath.Dir(m.video), rec.Name))
	if err != nil {
		t.Fatal(err)
	}
	if sha256.Sum256(b) != rec.Identity.SHA256 || int64(len(b)) != rec.Identity.Size {
		t.Errorf("%s holds %d bytes the record (%d bytes) does not name", rec.Name, len(b), rec.Identity.Size)
	}
	ctx, cancel := context.WithTimeout(t.Context(), readyBudget)
	defer cancel()
	cur, err := m.Writer.Current(ctx, mediawrite.RefOf(rec), mediawrite.Expectation{Generation: rec.Generation, SHA256: rec.Identity.SHA256})
	if err != nil {
		t.Fatalf("Current = %v", err)
	}
	if cur.Timing != want || rec.Timing != want {
		t.Errorf("timing: record %v, Current %v; want %v", rec.Timing, cur.Timing, want)
	}
	if ev := cur.Cues.Events(); len(ev) != 1 || ev[0].Text != text || ev[0].StartMs != 1000 {
		t.Errorf("baseline events = %+v, want the delivered cue %q at 1000 ms", ev, text)
	}
	if rendered, err := timing.Render(cur.Cues, cur.Timing); err != nil || !bytes.Equal(rendered, b) {
		t.Errorf("the baseline under %v renders %q, %v; the file holds %q", cur.Timing, rendered, err, b)
	}
}

func TestRigWriteJourney(t *testing.T) {
	srv := arrtest.Load(t, sonarrRecording)
	countRescans(srv, nil)
	m := newMediaRig(t, srv.URL())
	inst := m.firefly(t)
	rec := m.deliver(t, inst, "Hello")
	m.agrees(t, rec, timing.Identity{}, "Hello")

	shift := timing.Shift{Ms: 500}
	ctx, cancel := context.WithTimeout(t.Context(), readyBudget)
	defer cancel()
	retimed, err := m.Writer.Retime(ctx, mediawrite.RefOf(rec), mediawrite.Expectation{Generation: rec.Generation, SHA256: rec.Identity.SHA256}, shift, nil, statedb.VideoStamp{})
	if err != nil {
		t.Fatalf("Retime = %v", err)
	}
	m.agrees(t, retimed, shift, "Hello")

	if err := m.Writer.Delete(ctx, mediawrite.RefOf(retimed), mediawrite.Expectation{Generation: retimed.Generation, SHA256: retimed.Identity.SHA256}); err != nil {
		t.Fatalf("Delete = %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(m.video), retimed.Name)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("after Delete, stat %s = %v; want it gone", retimed.Name, err)
	}
	if files, err := m.Store.Files(ctx, inst); err != nil || len(files) != 0 {
		t.Errorf("after Delete the store holds %+v, %v; want no record", files, err)
	}
}

func TestRigSaveAppliesToNextDelivery(t *testing.T) {
	srv := arrtest.Load(t, sonarrRecording)
	countRescans(srv, nil)
	m := newMediaRig(t, srv.URL())
	inst := m.firefly(t)
	read := func(rec statedb.FileRecord) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(filepath.Dir(m.video), rec.Name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if got := read(m.deliver(t, inst, "<i>Hello</i>")); strings.Contains(got, "<i>") || !strings.Contains(got, "Hello") {
		t.Errorf("under the default section the delivery reads %q, want its tags stripped", got)
	}
	put(t, m.Rig, m.Settings.PostProcessing, func(o *timing.CleanOptions) { o.StripTags = false })
	var got string
	if !eventually(func() bool {
		got = read(m.deliver(t, inst, "<i>Hello again</i>"))
		return strings.Contains(got, "<i>Hello again</i>")
	}) {
		t.Errorf("after a save that keeps the tags a delivery reads %q", got)
	}
}

func TestRigSocketAfterUncleanExit(t *testing.T) {
	dir, err := os.MkdirTemp("", "sfx")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "admin.sock")
	// A crashed process leaves its socket file behind.
	stale, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", path)
	if err != nil {
		t.Fatal(err)
	}
	stale.(*net.UnixListener).SetUnlinkOnClose(false)
	if err := stale.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("the stale socket is gone before boot: %v", err)
	}
	Start(t, Options{Mutate: func(c *app.Config) { c.Paths.Socket = path }})
	if reply, err := adminsock.Call(t.Context(), path, &adminsock.Request{Command: adminsock.StoreStatus}); err != nil || reply.Inspection == nil {
		t.Errorf("store over the rebound socket = %+v, %v; want an inspection", reply, err)
	}
}
