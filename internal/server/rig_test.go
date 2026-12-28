package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/go/errcode"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/httpwire/httpwiretest"
	"github.com/cplieger/subflux/internal/embedded"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/providercalls"
	"github.com/cplieger/subflux/internal/scan"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/search/searchtest"
	"github.com/cplieger/subflux/internal/server"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/statedb/statedbtest"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/subsync/ffmpeg/ffmpegtest"
	"github.com/cplieger/subflux/internal/syncsched"
	"github.com/cplieger/subflux/internal/timing"
	"github.com/cplieger/subflux/internal/wirespec"
	"go.yaml.in/yaml/v4"
)

const sonarr, radarr media.SourceID = "sonarr", "radarr"

func TestMain(m *testing.M) { ffmpegtest.Main(m) } // the test binary stands in for ffmpeg

// everyone admits each request as one API key.
type everyone struct{}

func (everyone) Admit(r *http.Request, _ string, _ httpwire.Access, _ bool) httpwire.Admission {
	return httpwire.Admitted(r.Context(), httpwire.KeyPrincipal("key-1", nil), "api_key")
}

func (everyone) Codes(httpwire.Access) []errcode.Code { return nil }

// unhurried lets every key call as often as it likes.
type unhurried struct{}

func (unhurried) Take(string) (time.Duration, bool) { return 0, true }

// rig serves the bound calls over a real store.
type rig struct {
	t       *testing.T
	db      *statedb.Store
	status  *status.Store
	writer  *mediawrite.Writer
	sync    *syncsched.Aligner  // runs only once a test starts it
	source  *sourcetest.Fake    // behind the source sonarr
	library *sourcetest.Library // what it lists
	caller  status.Caller
	api     *httpwire.API
	active  *server.Active       // nil outside active mode
	media   string               // the folder the videos lie in
	roots   []string             // the folders the settings name
	found   []provider.Candidate // what the subtitle site finds
}

func (r *rig) MediaRoots(context.Context) (roots []string, complete bool) {
	return r.roots, true
}

func (*rig) RootOrigins(string) []string { return nil }

// newRig is a rig whose media folders are roots, one of its own without them.
func newRig(t *testing.T, roots ...string) *rig {
	t.Helper()
	r := &rig{t: t, db: statedbtest.OpenWith(t, statedb.Config{Dir: filepath.Join(t.TempDir(), "sqlite-live"), Version: "test", Answer: server.JobAnswer}), roots: roots}
	if len(roots) == 0 {
		r.roots = []string{t.TempDir()}
	}
	r.media = r.roots[0]
	r.file("a file", "") // an empty folder counts as one that is not mounted
	var err error
	r.status, err = status.New(t.Context(), r.db)
	r.must(err)
	r.caller = status.Caller{Owner: 7}
	r.writer = mediawrite.New(mediawrite.Deps{Store: r.db, Roots: r, Alerts: r.status, Policy: r.db.Policy, Logger: slog.New(slog.DiscardHandler)})
	r.background(r.writer.Run)
	for ready := time.Now().Add(10 * time.Second); r.writer.FolderState(t.Context(), r.media) != mediawrite.FolderFound || len(r.writer.Outstanding()) > 0; time.Sleep(time.Millisecond) {
		if time.Now().After(ready) {
			t.Fatal("the writer did not open its media folder within 10 s")
		}
	}
	r.active = &server.Active{
		Languages: wanted(t, "en"), Servers: r.servers(r.status), IgnoredCodecs: []string{"pgs"},
		Configured: []mediasource.Config{{ID: sonarr, Type: "fake"}}, Sources: r.sources(),
	}
	r.active.ConfiguredServers = []mediaserver.Config{{ID: "plex", Type: "holds"}, {ID: "jellyfin", Type: "empty"}}
	r.active.Search = r.engine()
	r.sync = syncsched.New(syncsched.Deps{Store: r.db, Writer: r.writer, Prober: embedded.New(r.db), Status: r.status, Policy: r.db.Policy, Logger: slog.New(slog.DiscardHandler)})
	scanner := scan.New(scan.Deps{Store: scan.Library{Store: r.db}, Status: r.status, Logger: slog.New(slog.DiscardHandler), Schedule: mediasource.Schedule{Change: time.Hour, Whole: time.Hour}}, r.active.Sources)
	api, err := httpwire.New(served(), server.Bindings(server.Deps{Store: r.db, Status: r.status, Writer: r.writer, Sync: r.sync, Scan: scanner, Logger: slog.New(slog.DiscardHandler), Caller: func(context.Context) status.Caller { return r.caller }, Active: func() (server.Active, bool) {
		if r.active == nil {
			return server.Active{}, false
		}
		return *r.active, true
	}}), httpwire.WithSchema([]byte("{}")), httpwire.WithIdempotency(httpwire.IdempotencyOptions{Store: r.db.Answers()}), httpwire.WithGuard(everyone{}),
		httpwire.WithCursorOwner(func(httpwire.Principal) string { return "1" }), httpwire.WithKeyRate(unhurried{}))
	if err != nil {
		t.Fatal(err)
	}
	r.api = api
	r.must(r.db.Activate(t.Context(), statedb.Activation{Languages: wanted(t, "en"), Sources: []media.SourceID{radarr, sonarr}}))
	return r
}

// waiting are the rows that have no call yet.
var waiting = []string{
	"session.get", "settings.get", "settings.save", "settings.schemas", "settings.test",
}

// served is the table without them.
func served() *httpwire.Table {
	tbl := wirespec.Table()
	tbl.Adapters = nil
	tbl.Endpoints = slices.DeleteFunc(tbl.Endpoints, func(ep httpwire.Endpoint) bool { return slices.Contains(waiting, ep.Name) })
	tbl.Areas = slices.DeleteFunc(tbl.Areas, func(a httpwire.Area) bool {
		return !slices.ContainsFunc(tbl.Endpoints, func(ep httpwire.Endpoint) bool { return strings.HasPrefix(ep.Name, a.Name+".") })
	})
	return tbl
}

// background runs run until the test ends.
func (r *rig) background(run func(context.Context) error) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.t.Context()))
	done := make(chan error, 1)
	go func() { done <- run(ctx) }()
	r.t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			r.t.Error(err)
		}
	})
}

// file writes data as the file name in the media folder and answers its path.
func (r *rig) file(name, data string) string {
	r.t.Helper()
	path := filepath.Join(r.media, name)
	r.must(os.WriteFile(path, []byte(data), 0o600))
	return path
}

// sources is a set of one source, r.source, which lists folders and can do all
// for series.
func (r *rig) sources() *mediasource.Set {
	r.t.Helper()
	can := map[media.Kind]mediasource.KindCapabilities{media.Episode: {Changes: true, Rescan: true, Posters: true}}
	r.library = &sourcetest.Library{}
	r.source = sourcetest.NewFake(r.library, mediasource.Capabilities{Kinds: can, Tags: true, Folders: true})
	kind := mediasource.AdapterKind{Type: "fake", Schema: sourcetest.FakeSchema, New: func(mediasource.Config, mediasource.Deps) (mediasource.Adapter, error) { return r.source, nil }}
	set, err := mediasource.NewSet([]mediasource.AdapterKind{kind}, []mediasource.Config{{ID: sonarr, Type: "fake"}}, mediasource.Deps{Logger: slog.New(slog.DiscardHandler)}, sourcetest.TVDBPlaces())
	r.must(err)
	r.t.Cleanup(set.Close)
	_, err = set.Probe(r.t.Context(), sonarr)
	r.must(err)
	return set
}

// site is a subtitle site that finds found for every video.
type site struct{ found *[]provider.Candidate }

func (s site) Search(context.Context, provider.Query) ([]provider.Candidate, error) {
	return *s.found, nil
}

func (site) Fetch(context.Context, provider.Ref) ([]byte, error) { return nil, nil }

// engine searches one site, which finds r.found.
func (r *rig) engine() *search.Engine {
	r.t.Helper()
	cfg, faults := search.ParseConfig(nil, r.active.Languages)
	if len(faults) > 0 {
		r.t.Fatal(faults)
	}
	quiet := slog.New(slog.DiscardHandler)
	e, err := search.New(search.Deps{
		Store: r.db, Funnel: providercalls.NewFunnel(r.db, plainHasher{}, r.status, nil), Writer: r.writer, Prober: embedded.New(r.db),
		Aligner: searchtest.NewAligner(), Evidence: noEvidence{}, Status: r.status, Logger: quiet,
	}, []provider.Entry{{
		ID: "asite", Summary: "A site the test builds.", Hosts: []string{"api.example.test"}, Languages: language.MustProviderMap(provider.WirePairs("en", "en")), Credit: provider.Credit{Text: "Found by A Site", URL: "https://example.test/"},
		New: func(provider.Client, formschema.Values) (provider.Adapter, error) { return site{&r.found}, nil },
	}}, []provider.Config{{ID: "asite", Enabled: true, Values: formschema.Values{}}}, r.active.Languages, cfg, timing.Config{})
	r.must(err)
	return e
}

// plainHasher fingerprints a credential as itself.
type plainHasher struct{}

func (plainHasher) Hash(_ context.Context, c string) (string, error)     { return c, nil }
func (plainHasher) Verify(_ context.Context, fp, c string) (bool, error) { return fp == c, nil }

type noEvidence struct{}

func (noEvidence) Evidence(context.Context, media.SourceID, mediasource.NativeRef) (mediasource.SeriesEvidence, bool, error) {
	return mediasource.SeriesEvidence{}, false, nil
}

// servers are two media servers: one holds each video, one holds none.
func (r *rig) servers(alerts *status.Store) *mediaserver.Set {
	r.t.Helper()
	kinds := []mediaserver.AdapterKind{
		{Type: "holds", New: func(mediaserver.Config, mediasource.Deps) (mediaserver.Adapter, error) {
			return labeller{folder: r.media, holds: true}, nil
		}},
		{Type: "empty", New: func(mediaserver.Config, mediasource.Deps) (mediaserver.Adapter, error) {
			return labeller{folder: r.media, holds: false}, nil
		}},
	}
	roots := func(context.Context) ([]string, []media.SourceID) { return []string{r.media}, nil }
	set, err := mediaserver.NewSet(kinds, []mediaserver.Config{{ID: "plex", Type: "holds"}, {ID: "jellyfin", Type: "empty"}}, mediasource.Deps{}, alerts, roots, mediaserver.OSDir, nil)
	r.must(err)
	return set
}

type labeller struct {
	folder string
	holds  bool
}

func (l labeller) Folders(context.Context) ([]mediaserver.Folder, error) {
	return []mediaserver.Folder{{Path: mediaserver.ServerText(l.folder), Library: "1"}}, nil
}

func (labeller) Refresh(context.Context, mediaserver.Target) error { return nil }
func (l labeller) Labels(context.Context, mediaserver.Target) ([]mediaserver.Label, error) {
	if !l.holds {
		return nil, mediaserver.ErrNotHeld
	}
	return []mediaserver.Label{{File: "1.en.srt", LanguageTag: "en", Display: "English (SRT)"}}, nil
}

func (r *rig) must(err error) {
	r.t.Helper()
	if err != nil {
		r.t.Fatal(err)
	}
}

// report is a whole read of src that finds root with items.
func (r *rig) report(src media.SourceID, root mediasource.Root, items ...mediasource.Item) {
	r.t.Helper()
	read := r.db.BeginRead(src, statedb.Scope{})
	_, err := read.Report(r.t.Context(), &root, items)
	r.must(err)
	r.must(read.End(r.t.Context(), statedb.End{}))
}

// call sends one request with the headers, name and value in turn, decodes a
// success into out, and holds the answer of what changes nothing to the row's
// declared shape.
func (r *rig) call(row, method, target, body string, out any, header ...string) (status int, e httpwire.Envelope) {
	r.t.Helper()
	req := func() *http.Request {
		q := httptest.NewRequestWithContext(r.t.Context(), method, target, strings.NewReader(body))
		if body != "" {
			q.Header.Set("Content-Type", "application/json")
		}
		for i := 0; i < len(header); i += 2 {
			q.Header.Set(header[i], header[i+1])
		}
		if method != http.MethodGet {
			tbl := wirespec.Table()
			q.Header.Set("Wire-Version", tbl.Version.String())
			q = q.WithContext(httpserver.WithTestAuthorityCovering(q.Context(), q.Host, tbl.CredentialNames()))
		}
		return q
	}
	rec := httptest.NewRecorder()
	r.api.ServeHTTP(rec, req())
	if method == http.MethodGet || rec.Code >= http.StatusBadRequest { // a second one changes nothing
		httpwiretest.Contract(r.t, r.api, []httpwiretest.Case{{Row: row, Request: req()}})
	}
	if rec.Code >= http.StatusBadRequest {
		e, err := httpwire.DecodeEnvelope(rec.Body.Bytes())
		r.must(err)
		return rec.Code, e
	}
	if out != nil {
		r.must(json.Unmarshal(rec.Body.Bytes(), out))
	}
	return rec.Code, e
}

// get is a call that must succeed.
func get[D any](r *rig, row, target string) (doc D) {
	r.t.Helper()
	if status, e := r.call(row, http.MethodGet, target, "", &doc); status != http.StatusOK {
		r.t.Fatalf("GET %s = %d %s %q", target, status, e.Code, e.Message)
	}
	return doc
}

func wanted(t *testing.T, langs ...string) language.Policy {
	t.Helper()
	var n yaml.Node
	if err := yaml.Unmarshal([]byte("default:\n  - tag: "+strings.Join(langs, "\n  - tag: ")+"\n"), &n); err != nil {
		t.Fatal(err)
	}
	p, faults := language.ParsePolicy(n.Content[0])
	if len(faults) > 0 {
		t.Fatal(faults)
	}
	return p
}

func series(native, title string, tvdb uint64) mediasource.Root {
	return mediasource.Root{
		Native: mediasource.NativeRef{ID: mediasource.NativeID(native), Kind: media.Episode}, Title: title, Year: 2020, Link: "https://sonarr.example/series/" + native,
		External: media.ExternalIDs{TVDB: tvdb}, Scheme: media.TVDB,
	}
}

// episode is number e of season 1, in a file at video unless that is "".
func episode(e int, video string) mediasource.Item {
	n := media.Numbering{Scheme: media.TVDB, Season: 1, Episode: e}
	it := mediasource.Item{Native: mediasource.NativeID(fmt.Sprint(e)), Title: fmt.Sprintf("Episode %d", e), AirDate: "2020-01-02", VideoPath: video, Numbering: n, SeriesNumbering: n}
	if video != "" {
		it.Variant, it.ReleaseName = mediasource.NativeID("f"+fmt.Sprint(e)), path.Base(video)
	}
	return it
}

func english(t *testing.T) language.Tag {
	t.Helper()
	tag, ok := language.Parse("en")
	if !ok {
		t.Fatal("en is no tag")
	}
	return tag
}

func keyOf(t *testing.T, text string) media.Key {
	t.Helper()
	k, err := media.ParseKey(text)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

var _ httpwire.Guard = everyone{}
