package server_test

import (
	"cmp"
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
	"sync/atomic"
	"testing"
	"time"

	"github.com/cplieger/access/accesswire"
	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/core/slogx/capture"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/httpwire/httpwiretest"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/clientaddr"
	"github.com/cplieger/subflux/internal/embedded"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/keygate"
	"github.com/cplieger/subflux/internal/keygate/keygatetest"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/language/languagetest"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/posters"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/providercalls"
	"github.com/cplieger/subflux/internal/scan"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/search/searchtest"
	"github.com/cplieger/subflux/internal/server"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/statedb/statedbtest"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/subsync/ffmpeg/ffmpegtest"
	"github.com/cplieger/subflux/internal/syncsched"
	"github.com/cplieger/subflux/internal/timing"
	"github.com/cplieger/subflux/internal/wirespec/accountcalls"
)

const sonarr, radarr media.SourceID = "sonarr", "radarr"

func TestMain(m *testing.M) { ffmpegtest.Main(m) } // the test binary stands in for ffmpeg

// everyone admits each request as an API key, the one it names or else key-1, and one with
// X-Session as a person who has just signed in.
type everyone struct{}

func (everyone) Admit(r *http.Request, _ string, _ httpwire.Access, _ bool) httpwire.Admission {
	if id := r.Header.Get("X-Session"); id != "" {
		return httpwire.Admitted(r.Context(), httpwire.SessionPrincipal(id, ownersHint, nil), accesswire.SchemeSession)
	}
	return httpwire.Admitted(r.Context(), httpwire.KeyPrincipal(cmp.Or(r.Header.Get("X-Caller"), "key-1"), nil), accesswire.SchemeKey)
}

const ownersHint = "AAAAAAAAAAAAAAAAAAAAAA"

func (everyone) Codes(httpwire.Access) []errcode.Code { return nil }

func (everyone) Person(context.Context, string) error { return nil }

func (everyone) CountsHolds() {}

func (everyone) MayRead(_ context.Context, _ httpwire.Principal, reads []httpwire.Access) ([]bool, error) {
	return slices.Repeat([]bool{true}, len(reads)), nil
}

func (everyone) PersonOf(httpwire.Principal) string { return "" }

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
	start   func() *httpwire.API // serves the same data anew, as after a restart
	active  *server.Active       // nil until something works on the library
	working *mediasource.Set     // the sources that are read
	posters *posters.Posters
	stored  server.Stored        // what a person has set up, but the lists of sources and media servers
	danger  *clientaddr.Exposure // nil when none was seen
	media   string               // the folder the videos lie in
	roots   []string             // the folders the settings name
	found   []provider.Candidate // what the subtitle site finds
	asking  chan struct{}        // one for each search that reaches the site, which then waits for it to close; nil for no wait
	moved   atomic.Int64         // how often the line of searches was said to have changed
	// asked and askedServer are the last source and media server that were built.
	asked atomic.Pointer[mediasource.Config]
	// keys are what the servers have refused.
	keys        *keygate.Gates
	askedServer atomic.Pointer[mediaserver.Config]
	serverFails error
	unread      []media.SourceID // whose folders nobody knows yet
	// signedIn is the last login the site was built with, siteRefuses what it answers.
	signedIn    atomic.Pointer[provider.Account]
	siteRefuses error
	logs        *capture.Recorder // what the calls log
	// tried is the TMDB token that was tried last, and tokenRefused what TMDB says.
	tried        string
	tokenRefused error
}

func (r *rig) MediaRoots(context.Context) (roots []string, complete bool) {
	return r.roots, true
}

func (*rig) RootOrigins(string) []string { return nil }

// newRig is a rig whose media folders are roots, one of its own without them.
func newRig(t *testing.T, roots ...string) *rig {
	t.Helper()
	r := &rig{t: t, roots: roots}
	keys := statedbtest.Keys(t)
	sections, err := settings.New(keys, []provider.Entry{r.entry()})
	r.must(err)
	r.db = statedbtest.OpenWith(t, statedb.Config{
		Dir: filepath.Join(t.TempDir(), "sqlite-live"), Version: "test", Answer: server.JobAnswer, Keys: keys, Settings: []sqlitestore.Part{sections.All.Part()},
	})
	if len(roots) == 0 {
		r.roots = []string{t.TempDir()}
	}
	r.media = r.roots[0]
	r.file("a file", "") // an empty folder counts as one that is not mounted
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
	r.working = r.sources()
	r.posters, err = posters.Open(filepath.Join(t.TempDir(), "posters"), func() *mediasource.Set { return r.working })
	r.must(err)
	t.Cleanup(func() { _ = r.posters.Close(context.Background()) })
	r.active = &server.Active{
		Servers: r.servers(r.status), IgnoredCodecs: []string{"pgs"},
	}
	r.stored = server.Stored{
		Languages: wanted(t, "en"), Sources: []statedb.SourceRow{{ID: sonarr, Type: "sonarr", Enabled: true}},
	}
	r.active.Search = r.engine()
	r.keys = keygate.New(&keygatetest.Store{}, slog.New(slog.DiscardHandler))
	r.sync = syncsched.New(syncsched.Deps{Store: r.db, Writer: r.writer, Prober: embedded.New(r.db), Status: r.status, Policy: r.db.Policy, Logger: slog.New(slog.DiscardHandler)})
	scanner := scan.New(scan.Deps{Store: scan.Library{Store: r.db}, Status: r.status, Logger: slog.New(slog.DiscardHandler), Schedule: mediasource.Schedule{Change: time.Hour, Whole: time.Hour}}, r.working)
	logger, logs := capture.New()
	r.logs = logs
	r.start = func() *httpwire.API {
		api, err := httpwire.New(served(t), server.Bindings(server.Deps{Store: r.db, Status: r.status, Writer: r.writer, Sync: r.sync, Scan: scanner, Logger: logger, Searched: func() { r.moved.Add(1) }, Caller: func(context.Context) status.Caller { return r.caller }, Stored: func(context.Context) (server.Stored, error) { return r.stored, nil }, Sources: func() *mediasource.Set { return r.working }, Posters: r.posters, Metadata: sections.Metadata, TryToken: func(_ context.Context, token masked.Secret) error { r.tried = token.Reveal(); return r.tokenRefused }, Sites: sections.Sites, Funnel: providercalls.NewFunnel(r.db, plainHasher{}, r.status, nil), Who: func(context.Context) string { return "somebody" }, Outbound: mediasource.Deps{Keys: r.keys}, Zone: func(context.Context) *time.Location { return time.UTC }, SourceKinds: r.sourceKinds(), ServerKinds: r.serverKinds(), Roots: r.reachable, Exposure: func() (clientaddr.Exposure, bool) { return *cmp.Or(r.danger, &clientaddr.Exposure{}), r.danger != nil }, Active: func() (server.Active, bool) {
			if r.active == nil {
				return server.Active{}, false
			}
			return *r.active, true
		}}), httpwire.WithSchema([]byte("{}")), httpwire.WithSealer(keys), httpwire.WithIdempotency(httpwire.IdempotencyOptions{Store: r.db.Answers()}), httpwire.WithGuard(everyone{}),
			httpwire.WithCursorOwner(func(httpwire.Principal) string { return "1" }), httpwire.WithKeyRate(unhurried{}))
		r.must(err)
		return api
	}
	r.api = r.start()
	statedbtest.AddSources(t, r.db, radarr, sonarr)
	r.must(r.db.Activate(t.Context(), statedb.Activation{Languages: wanted(t, "en")}))
	return r
}

// served is the table without the calls of access and of its description.
func served(t testing.TB) *httpwire.Table {
	tbl := table(t)
	tbl.Adapters = slices.DeleteFunc(tbl.Adapters, func(u httpwire.AdapterUse) bool { return u.Admits || len(u.Adapter.Specs) == 0 })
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
	set, err := mediasource.NewSet(r.sourceKinds(), []mediasource.Config{{ID: sonarr, Type: "sonarr"}}, mediasource.Deps{Logger: slog.New(slog.DiscardHandler)}, sourcetest.TVDBPlaces())
	r.must(err)
	r.t.Cleanup(set.Close)
	_, err = set.Probe(r.t.Context(), sonarr)
	r.must(err)
	return set
}

// sourceKinds is Sonarr alone, r.source behind it, which refuses the key "bad".
func (r *rig) sourceKinds() []mediasource.AdapterKind {
	return []mediasource.AdapterKind{{Type: "sonarr", New: func(c mediasource.Config, _ mediasource.Deps) (mediasource.Adapter, error) {
		if !c.APIKey.IsZero() && c.APIKey.Reveal() == "bad" {
			return nil, errtext.New("no key looks like this")
		}
		r.asked.Store(&c)
		return r.source, nil
	}}}
}

// site is a subtitle site that finds found for every video.
type site struct {
	found   *[]provider.Candidate
	refuses *error
	asking  *chan struct{}
}

func (s site) Search(ctx context.Context, _ provider.Query) ([]provider.Candidate, error) {
	if *s.asking != nil {
		*s.asking <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return *s.found, nil
}

func (site) Fetch(context.Context, provider.Ref) ([]byte, error) { return nil, nil }

func (site) Allowance() provider.Allowance {
	return provider.Allowance{Left: 3, Of: 20, Until: nextDay}
}

// nextDay is when the site gives its downloads anew.
var nextDay = time.Date(2100, 1, 2, 0, 0, 0, 0, time.UTC)

// entry is the one site there is.
func (r *rig) entry() provider.Entry {
	return provider.Entry{
		ID: "asite", Summary: "A site the test builds.", Hosts: []string{"api.example.test"}, Languages: language.MustProviderMap(provider.WirePairs("en", "en")), Credit: provider.Credit{Text: "Found by A Site", URL: "https://example.test/"},
		Login: provider.PasswordLogin,
		New: func(_ provider.Client, a provider.Account) provider.Adapter {
			r.signedIn.Store(&a)
			return site{&r.found, &r.siteRefuses, &r.asking}
		},
	}
}

// engine searches one site, which finds r.found.
func (r *rig) engine() *search.Engine {
	r.t.Helper()
	cfg := search.NewSection().Default()
	quiet := slog.New(slog.DiscardHandler)
	e, err := search.New(search.Deps{
		Store: r.db, Funnel: providercalls.NewFunnel(r.db, plainHasher{}, r.status, nil), Writer: r.writer, Prober: embedded.New(r.db),
		Aligner: searchtest.NewAligner(), Evidence: noEvidence{}, Status: r.status, Logger: quiet,
	}, []provider.Entry{r.entry()}, []provider.Config{{ID: "asite", Enabled: true, Account: provider.Account{Username: "me", Password: masked.NewSecret("pw"), APIKey: masked.NewSecret("k")}}}, r.stored.Languages, cfg, timing.Config{})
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
	set, err := mediaserver.NewSet(r.serverKinds(), []mediaserver.Config{{ID: "plex", Type: "plex"}, {ID: "jellyfin", Type: "jellyfin"}}, mediasource.Deps{}, alerts, r.reachable, mediaserver.OSDir, nil)
	r.must(err)
	return set
}

func (r *rig) reachable(context.Context) ([]string, []media.SourceID) {
	return []string{r.media}, r.unread
}

// serverKinds are a Plex that holds each video, and a Jellyfin that holds none.
func (r *rig) serverKinds() []mediaserver.AdapterKind {
	var all []mediaserver.AdapterKind
	for kind, holds := range map[string]bool{"plex": true, "jellyfin": false} {
		all = append(all, mediaserver.AdapterKind{Type: kind, New: func(c mediaserver.Config, _ mediasource.Deps) (mediaserver.Adapter, error) {
			r.askedServer.Store(&c)
			return labeller{folder: r.media, holds: holds, fail: &r.serverFails}, nil
		}})
	}
	return all
}

type labeller struct {
	fail   *error
	folder string
	holds  bool
}

func (l labeller) Folders(context.Context) ([]mediaserver.Folder, error) {
	return []mediaserver.Folder{{Path: mediaserver.ServerText(l.folder), Library: "1"}}, *l.fail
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

// request is one as it stands behind the gates of the ports.
func request(t *testing.T, method, target, body string, header ...string) *http.Request {
	t.Helper()
	q := httptest.NewRequestWithContext(t.Context(), method, target, strings.NewReader(body))
	if body != "" {
		q.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i < len(header); i += 2 {
		q.Header.Set(header[i], header[i+1])
	}
	if method != http.MethodGet {
		tbl := table(t)
		q.Header.Set("Wire-Version", tbl.Version.String())
		q = q.WithContext(httpserver.WithTestAuthorityCovering(q.Context(), q.Host, tbl.CredentialNames()))
	}
	return q
}

// call sends one request with the headers, name and value in turn, decodes a
// success into out, and holds the answer of what changes nothing to the row's
// declared shape.
func (r *rig) call(row, method, target, body string, out any, header ...string) (status int, e httpwire.Envelope) {
	r.t.Helper()
	req := func() *http.Request { return request(r.t, method, target, body, header...) }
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
	return languagetest.Policy(t, langs...)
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

// table is subflux's table with the calls for the accounts.
func table(t testing.TB) *httpwire.Table {
	t.Helper()
	tbl, stop, err := accountcalls.Table(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	return tbl
}
