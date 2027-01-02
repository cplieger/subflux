package app

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/core/slogx"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/sqlitestore"
	sections "github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/subflux/internal/accounts"
	"github.com/cplieger/subflux/internal/embedded"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/providers"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/settings"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/statedb/statedbtest"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
)

type countedResets struct{ n int }

func (c *countedResets) Reset() { c.n++ }

// newEnforcer is an enforcer over new stores, which nothing runs.
func newEnforcer(t *testing.T) (*enforcer, *countedResets) {
	t.Helper()
	all := openAll(t, testPaths(t, t.TempDir()))
	t.Cleanup(func() { _ = all.close() })
	st, err := status.New(t.Context(), statustest.NewMemPersister())
	if err != nil {
		t.Fatal(err)
	}
	first, err := all.read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	p := &process{posters: filepath.Join(t.TempDir(), "posters"), stores: all, providers: providers.New()}
	accts, err := newAccounts(t.Context(), p, noProxies)
	if err != nil {
		t.Fatal(err)
	}
	w, err := newWork(p, st, accts.Hasher(), mediasource.Deps{Logger: slog.New(slog.DiscardHandler)}, first)
	if err != nil {
		t.Fatal(err)
	}
	proxies := newProxySet(t.Context(), nil)
	resets := &countedResets{}
	e := &enforcer{
		stores: all, accounts: accts, level: new(slog.LevelVar), form: new(slogx.FormatVar), alerts: st, wake: make(chan struct{}, 1),
		hosts: newHostList(testCerts(t, t.TempDir(), &first.signIn.Reach), &first.signIn.Reach), proxies: proxies, exposure: resets,
		writer: w.live.writer, sources: w.sources, servers: w.servers, engine: w.engine,
	}
	t.Cleanup(func() {
		ctx := context.WithoutCancel(t.Context())
		e.end(ctx)
		w.live.load().Close()
		if err := errors.Join(proxies.close(), accts.Run(canceled(ctx))); err != nil {
			t.Error(err)
		}
	})
	return e, resets
}

func enforce(t *testing.T, e *enforcer) {
	t.Helper()
	if err := e.enforce(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// What is known of the proxies in front and of the names people use begins anew
// with other ones, and only then.
func TestEnforceForgetsExposure(t *testing.T) {
	e, resets := newEnforcer(t)
	enforce(t, e)
	for _, c := range []struct {
		name string
		save func()
		want int
	}{
		{"nothing", func() {}, 0},
		{"another log level", func() {
			put(t, e.stores.library.DB(), e.stores.settings.Log, func(l *settings.Log) { l.Level = "warn" })
		}, 0},
		{"another name", func() { named(t, "nas.lan")(e.stores) }, 1},
		{"another proxy", func() {
			e.stores.reach(t, accounts.Reach{Names: []string{"nas.lan"}, TrustedProxies: []string{"192.0.2.7"}})
		}, 2},
		{"the same again", func() {}, 2},
	} {
		c.save()
		enforce(t, e)
		if resets.n != c.want {
			t.Errorf("after %s: %d resets, want %d", c.name, resets.n, c.want)
		}
	}
}

// addServer stores a media server that is on.
func addServer(t *testing.T, s *stores, c mediaserver.Config) {
	t.Helper()
	c.APIKey, c.Enabled = masked.NewSecret("key"), true
	if err := s.library.Change(t.Context(), "add a media server of a test", func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, err := s.library.AddMediaServer(ctx, tx, &c)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// What cannot be put in force holds nothing else up, and is tried again without
// another save.
func TestEnforcerTriesAgain(t *testing.T) {
	var refuse atomic.Bool
	refuse.Store(true)
	fake := sourcetest.NewFake(&sourcetest.Library{}, mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Movie: {}}})
	kind := sourcetest.FakeKind("fake", fake)
	kind.New = func(_ mediasource.Config, d mediasource.Deps) (mediasource.Adapter, error) {
		if refuse.Load() && d.Logger != nil {
			return nil, errors.New("no adapter")
		}
		return fake, nil
	}
	shorten(t, &sourceKinds, []mediasource.AdapterKind{kind})
	e, _ := newEnforcer(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- e.run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("run = %v", err)
		}
	}()
	if !eventually(func() bool { return e.now.Load() != nil }) {
		t.Fatal("nothing was put in force at the start")
	}
	addSource(t, e.stores.library, "films", "fake", "http://films")
	addServer(t, e.stores, mediaserver.Config{ID: "plex", Type: "plex", URL: "http://plex.invalid"})
	if !eventually(func() bool { return slices.Equal(e.servers.set.Load().Servers(), []string{"plex"}) }) {
		t.Error("a source that could not be put in force held up the media servers")
	}
	if got := e.sources.live.load().Sources(); len(got) != 0 {
		t.Fatalf("%v is read by an adapter that could not be made", got)
	}
	refuse.Store(false)
	if !eventually(func() bool { return slices.Equal(e.sources.live.load().Sources(), []media.SourceID{"films"}) }) {
		t.Error("the source was not tried again")
	}
}

// Media servers follow their saves; one that did not change keeps its Set.
func TestMediaServersFollowSaves(t *testing.T) {
	e, _ := newEnforcer(t)
	addServer(t, e.stores, mediaserver.Config{ID: "plex", Type: "plex", URL: "http://plex.invalid"})
	enforce(t, e)
	set := e.servers.set.Load()
	if got := set.Servers(); !slices.Equal(got, []string{"plex"}) {
		t.Fatalf("servers = %v, want plex", got)
	}
	enforce(t, e)
	if e.servers.set.Load() != set {
		t.Error("the same servers got another Set")
	}
	rows, err := e.stores.library.MediaServers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	off := rows[0].Config
	off.Enabled = false
	if err := e.stores.library.Change(t.Context(), "turn it off", func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, err := e.stores.library.SaveMediaServer(ctx, tx, statedb.Seen{Tag: rows[0].Tag}, &off, nil)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	enforce(t, e)
	if got := e.servers.set.Load().Servers(); len(got) != 0 {
		t.Errorf("turned off, %v is still asked", got)
	}
}

// TestSavedMediaServerIsAsked: a media server is asked as soon as somebody has saved it,
// also as it was, so that its condition says at once whether it works.
func TestSavedMediaServerIsAsked(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	e, _ := newEnforcer(t)
	addServer(t, e.stores, mediaserver.Config{ID: "plex", Type: "plex", URL: srv.URL})
	enforce(t, e)
	for range 2 {
		before := asked.Load()
		rows, err := e.stores.library.MediaServers(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if err := e.stores.library.Change(t.Context(), "save it as it was", func(ctx context.Context, tx *sqlitestore.Tx) error {
			_, err := e.stores.library.SaveMediaServer(ctx, tx, statedb.Seen{Tag: rows[0].Tag}, &rows[0].Config, nil)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		enforce(t, e)
		if !eventually(func() bool { return asked.Load() > before && hasCondition(e.alerts, status.CodeMediaServer, "plex") }) {
			t.Errorf("asked %d times after a save, want once more, and a condition", asked.Load()-before)
		}
	}
}

// TestMediaServerHearsOfASubtitle: the running program asks a media server to look
// again at the video beside which a subtitle changed, by the server's own path, and
// asks it for nothing before.
func TestMediaServerHearsOfASubtitle(t *testing.T) {
	var asked atomic.Int32
	heard := make(chan string, 9)
	player := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		w.Header().Set("Server", "Kestrel")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		switch r.URL.Path {
		case "/Library/VirtualFolders":
			_, _ = io.WriteString(w, `[{"Name":"TV","Locations":["/srv/tv"],"CollectionType":"tvshows","ItemId":"00000000000000000000000000000101"}]`)
		case "/Library/Media/Updated":
			body, _ := io.ReadAll(r.Body)
			w.WriteHeader(http.StatusNoContent)
			heard <- string(body)
		default:
			_, _ = io.WriteString(w, `{"Items":[],"TotalRecordCount":0,"StartIndex":0}`)
		}
	}))
	defer player.Close()
	const video = "/tv/Show/E01.mkv"
	b := boot(t, func(s *stores) {
		addServer(t, s, mediaserver.Config{ID: "player", Type: "jellyfin", URL: player.URL, PathMappings: []mediasource.PathMapping{{From: "/srv/tv", To: "/tv"}}})
		statedbtest.AddSources(t, s.library, "shows")
	}, nil)
	read := b.Store.BeginRead("shows", statedb.Scope{})
	root := mediasource.Root{Native: mediasource.NativeRef{ID: "7", Kind: media.Episode}, Title: "Show", External: media.ExternalIDs{TVDB: 70}, Scheme: media.TVDB}
	at := media.Numbering{Scheme: media.TVDB, Season: 1, Episode: 1}
	if _, err := read.Report(t.Context(), &root, []mediasource.Item{{Native: "71", Title: "Pilot", VideoPath: video, ReleaseName: "E01.mkv", Numbering: at}}); err != nil {
		t.Fatal(err)
	}
	if err := read.End(t.Context(), statedb.End{Whole: true}); err != nil {
		t.Fatal(err)
	}
	key, _ := media.Choose(media.Episode, root.External, at)
	row, _, err := statedbtest.ItemRow(t.Context(), b.Store, key)
	if err != nil {
		t.Fatal(err)
	}
	if n := asked.Load(); n != 0 {
		t.Fatalf("the media server got %d requests before any subtitle", n)
	}
	if err := errors.Join(b.Store.BeginDelete(t.Context(), video, row.Inst, "E01.en.srt", [32]byte{1}), b.Store.EndDelete(t.Context(), row.Inst, "E01.en.srt", true)); err != nil {
		t.Fatal(err)
	}
	select {
	case body := <-heard:
		if want := `{"Updates":[{"Path":"/srv/tv/Show/E01.mkv","UpdateType":"Modified"}]}`; body != want {
			t.Errorf("the media server was asked for %s, want %s", body, want)
		}
	case <-time.After(3 * waitBudget):
		t.Error("the media server heard of no change")
	}
}

// The search starts anew under other settings only, and says which site lacks its
// login.
func TestSearchFollowsSaves(t *testing.T) {
	e, _ := newEnforcer(t)
	queued, all := 0, e.engine.queueAll
	e.engine.queueAll = func(ctx context.Context) error { queued++; return all(ctx) }
	enforce(t, e)
	first := e.engine.live.Load()
	put(t, e.stores.library.DB(), e.stores.settings.Log, func(l *settings.Log) { l.Level = "warn" })
	enforce(t, e)
	if e.engine.live.Load() != first {
		t.Error("another log level started another engine")
	}
	put(t, e.stores.library.DB(), e.stores.settings.Search, func(c *search.Config) { c.UpgradeWindowDays = 8 })
	enforce(t, e)
	if first = e.engine.live.Load(); queued != 0 {
		t.Errorf("the library was queued %d times for settings that give no video more", queued)
	}
	i := slices.IndexFunc(e.stores.settings.Sites, func(s settings.Site) bool { return s.Entry.ID == "subdl" })
	site := e.stores.settings.Sites[i].Section
	reason := func() string {
		f, _ := conditionFacts(e.alerts, status.CodeProvider, "subdl")
		r, _ := f.Text(status.FactReason)
		return r
	}
	put(t, e.stores.library.DB(), site, func(s *provider.Site) { s.Enabled = true })
	enforce(t, e)
	second := e.engine.live.Load()
	if second == first {
		t.Error("a site turned on started no other engine")
	}
	if queued != 0 {
		t.Errorf("a site nobody can ask yet queued the library %d times", queued)
	}
	if got := reason(); got != status.ReasonIncomplete {
		t.Errorf("a site without its key says %q, want %s", got, status.ReasonIncomplete)
	}
	if err := e.stores.library.DB().Save(t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, err := site.Change(ctx, tx, "me", func(s *provider.Site) error { s.Priority++; return nil })
		return err
	}); err != nil {
		t.Fatal(err)
	}
	enforce(t, e)
	if got := reason(); got != status.ReasonIncomplete {
		t.Errorf("still without its key it says %q", got)
	}
	if err := e.stores.library.DB().Save(t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) error {
		now, err := site.Stored(ctx, tx)
		if err != nil {
			return err
		}
		_, err = site.Set(ctx, tx, "me", sections.Input[provider.Site]{Tag: now.Tag, Value: now.Value, Secrets: map[string]sections.SecretChange{"api_key": sections.Replace(masked.NewSecret("k"))}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	full := errors.New("the disk is full")
	e.engine.queueAll = func(context.Context) error { return full }
	if err := e.enforce(t.Context()); !errors.Is(err, full) {
		t.Errorf("with the line out of reach = %v, want the error, and another try", err)
	}
	e.engine.queueAll = func(ctx context.Context) error { queued++; return all(ctx) }
	enforce(t, e)
	enforce(t, e)
	if e.engine.live.Load() == second || queued != 1 {
		t.Errorf("a site that got its key queued the library %d times, want once, with an engine of its own", queued)
	}
	en, _ := language.Parse("en")
	put(t, e.stores.library.DB(), e.stores.settings.Languages, func(l *language.Settings) {
		l.Default = []language.Wanted{{Tag: en, Variants: []language.Variant{language.Standard}}}
	})
	enforce(t, e)
	if queued != 2 {
		t.Errorf("a new language queued the library %d times, want once more", queued-1)
	}
	if got := reason(); got != "" {
		t.Errorf("with its key it still says %q", got)
	}
	var refused health.Facts
	refused.SetText(status.FactReason, status.ReasonRefused)
	e.alerts.Report(status.CodeProvider, "subdl", true, refused)
	if got := reason(); got != status.ReasonRefused {
		t.Fatalf("a site that refused its key says %q", got)
	}
	put(t, e.stores.library.DB(), site, func(s *provider.Site) { s.Enabled = false })
	enforce(t, e)
	if f, raised := conditionFacts(e.alerts, status.CodeProvider, "subdl"); raised {
		t.Errorf("switched off, the site still asks for somebody: %v", f)
	}
}

// TestIgnoredFormatsFollowSaves: a subtitle inside a video whose format is ignored is no
// subtitle, and counts from the save on that ignores it no more.
func TestIgnoredFormatsFollowSaves(t *testing.T) {
	ctx := t.Context()
	e, _ := newEnforcer(t)
	lib := e.stores.library
	en, _ := language.Parse("en")
	put(t, lib.DB(), e.stores.settings.Languages, func(l *language.Settings) {
		l.Default = []language.Wanted{{Tag: en, Variants: []language.Variant{language.Standard}, HICounts: true}}
	})
	statedbtest.AddSources(t, lib, "shows")
	root := mediasource.Root{Native: mediasource.NativeRef{ID: "7", Kind: media.Episode}, Title: "Show", External: media.ExternalIDs{TVDB: 70}, Scheme: media.TVDB}
	at := media.Numbering{Scheme: media.TVDB, Season: 1, Episode: 1}
	if _, err := lib.BeginRead("shows", statedb.Scope{}).Report(ctx, &root, []mediasource.Item{{Native: "71", VideoPath: "/tv/Show/E01.mkv", Numbering: at}}); err != nil {
		t.Fatal(err)
	}
	k, _ := media.Choose(media.Episode, root.External, at)
	row, _, err := statedbtest.ItemRow(ctx, lib, k)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(lib.PutEmbedded(ctx, row.Inst, statedb.VideoProbe{Stamp: statedb.VideoStamp{Size: 1, MtimeNs: 1}, Tracks: []statedb.EmbeddedTrack{{Codec: "pgs", Tag: en}}}), lib.PutExternal(ctx, row.Inst, nil)); err != nil {
		t.Fatal(err)
	}
	// Nothing waits, so that no search looks for a video that is on no disk.
	waiting, err := lib.NextWork(ctx, 10)
	if err := errors.Join(err, lib.AckWork(ctx, waiting)); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		what    string
		ignored []string
		missing int
	}{{"pictures ignored", []string{"pgs", "vobsub"}, 1}, {"nothing ignored", []string{}, 0}, {"pictures ignored again", []string{"pgs"}, 1}} {
		put(t, lib.DB(), e.stores.settings.Embedded, func(v *embedded.Config) { v.IgnoreCodecs = c.ignored })
		enforce(t, e)
		title, _, err := lib.Root(ctx, k.Root())
		if err != nil || len(title.Counts) != 1 || title.Counts[0].Missing != c.missing || title.Counts[0].Exact != 1-c.missing {
			t.Errorf("%s: counted %+v, %v; want %d missing", c.what, title.Counts, err, c.missing)
		}
	}
}

// TestReachFromTheServer: each command changes its own list alone, and one with an entry
// that cannot be there changes nothing.
func TestReachFromTheServer(t *testing.T) {
	all := openAll(t, testPaths(t, t.TempDir()))
	t.Cleanup(func() { _ = all.close() })
	was := accounts.Reach{Address: "https://subflux.example", Names: []string{"nas.lan"}, TrustedProxies: []string{"192.0.2.7"}}
	all.reach(t, was)
	holds := func(want accounts.Reach) {
		t.Helper()
		now, err := all.read(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if got := now.signIn.Reach; got.Address != want.Address || !slices.Equal(got.Names, want.Names) || !slices.Equal(got.TrustedProxies, want.TrustedProxies) {
			t.Errorf("reached by %+v, want %+v", got, want)
		}
	}
	if err := all.TrustProxies(t.Context(), []string{"192.0.2.8", "0.0.0.0/0"}); err == nil {
		t.Error("everybody is trusted as a proxy")
	}
	holds(was)
	if err := all.TrustProxies(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	was.TrustedProxies = nil
	holds(was)
	if err := all.AllowHosts(t.Context(), []string{"box.lan", "subflux"}); err != nil {
		t.Fatal(err)
	}
	was.Names = []string{"box.lan", "subflux"}
	holds(was)
}

// TestStartRefusals: a start that cannot go on says what a person can do.
func TestStartRefusals(t *testing.T) {
	t.Run("another subflux runs on the files", func(t *testing.T) {
		b := boot(t, nil, nil)
		shorten(t, &keysWait, 50*time.Millisecond)
		if err := Run(t.Context(), Config{Paths: b.paths, HTTPS: loopbackListener(t), Plain: loopbackListener(t), LogOutput: io.Discard}); !errors.Is(err, errRunning) {
			t.Errorf("a second start = %v, want %v", err, errRunning)
		}
		stored := func(want string) {
			t.Helper()
			var said strings.Builder
			if code := StoreCommand(t.Context(), &b.paths, []string{"check"}, io.Discard, &said); code == 0 || !strings.Contains(said.String(), want) {
				t.Errorf("a command beside it = %d %q, want it refused with %q", code, &said, want)
			}
		}
		stored("stop it first")
		if err := os.Rename(b.paths.Keys, b.paths.Keys+".away"); err != nil {
			t.Fatal(err)
		}
		stored("a stop would lose it")
		if err := os.WriteFile(b.paths.Keys, []byte("no key"), 0o600); err != nil {
			t.Fatal(err)
		}
		stored("or the key is lost")
		if err := os.Rename(b.paths.Keys+".away", b.paths.Keys); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("nobody may manage users", func(t *testing.T) {
		b := boot(t, nil, nil)
		owner(t, b)
		b.cancel()
		if err := b.wait(t); err != nil {
			t.Fatal(err)
		}
		all := openAll(t, b.paths)
		err := all.accounts.Save(t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) error {
			_, err := tx.ExecContext(ctx, "update access_users set owner = 0")
			return err
		})
		if err := errors.Join(err, all.close()); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), waitBudget)
		defer cancel()
		if err := Run(ctx, Config{Paths: b.paths, HTTPS: loopbackListener(t), Plain: loopbackListener(t), LogOutput: io.Discard}); !errors.Is(err, errNobodyManages) {
			t.Errorf("a start with no owner = %v, want %v", err, errNobodyManages)
		}
	})
}
