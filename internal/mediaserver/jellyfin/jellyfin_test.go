package jellyfin

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/masked"
	"github.com/cplieger/jellyapi"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediasource"
	"go.yaml.in/yaml/v4"
)

const (
	probeMovie  = "/srv/jfmedia/movies/Probe Movie (2020)/Probe Movie (2020).mkv"
	localProbe  = "/media/movies/Probe Movie (2020)/Probe Movie (2020).mkv"
	moviesLib   = "00000000000000000000000000000101"
	moviesOwner = "movies/" + moviesLib
)

// probeRoots are subflux's folders that pair with the recorded libraries'
// folders under /srv/jfmedia.
var probeRoots = []string{"/media/movies", "/media/tv", "/media/x/Movies", "/media/y/Movies"}

var movieTarget = mediaserver.Target{Path: probeMovie, Owners: []mediaserver.Folder{{Path: "/srv/jfmedia/movies", Library: moviesOwner}}}

// recordedServer is a fake Jellyfin answering the recorded library list
// testdata/answers/<folders>.json on every folder read, behind an active
// Set over probeRoots.
func recordedServer(t *testing.T, folders string) (*fakeJellyfin, *mediaserver.Set) {
	t.Helper()
	f := newFake(t)
	f.serveEvery(loadAnswer(t, "answers/"+folders))
	s := setOver(t, inProcess(t, f), probeRoots...)
	return f, s
}

// noHit is jellyapi's recorded empty search, answering line.
func noHit(t *testing.T, line string) answer {
	t.Helper()
	return loadAnswer(t, "answers/items-by-name-no-hit").as(line)
}

// TestRefreshSendsVideoPath: a refresh of a video no item holds as another
// file's version reads the libraries, searches for the video, then reports
// its own server path as modified, never its folder.
func TestRefreshSendsVideoPath(t *testing.T) {
	f, s := recordedServer(t, "virtual-folders-probe")
	search := searchLine(moviesLib, "Probe Movie", jellyapi.KindMovie)
	f.serve(noHit(t, search), loadAnswer(t, "answers/media-updated-videofile"))
	if err := s.Refresh(t.Context(), serverID, localProbe); err != nil {
		t.Fatalf("Refresh = %v", err)
	}
	wantLog(t, f, foldersLine, search, updatedLine)
	want := `{"Updates":[{"Path":"/srv/jfmedia/movies/Probe Movie (2020)/Probe Movie (2020).mkv","UpdateType":"Modified"}]}`
	if got := f.sent(); !slices.Equal(got, []string{want}) {
		t.Errorf("bodies sent %q, want %q", got, want)
	}
}

// TestRefreshVersionItemScoped: a version whose file is a source of an
// item whose Path is the other version gets that item's refresh, since a
// report of its path re-reads the whole library folder; the version the
// item's Path names is reported by path.
func TestRefreshVersionItemScoped(t *testing.T) {
	const (
		item = "00000000000000000000000000000116"
		hd   = "/media/movies/Film (2020)/Film (2020) - 1080p.mkv"
		uhd  = "/media/movies/Film (2020)/Film (2020) - 2160p.mkv"
	)
	chain := loadChain(t, "chain-movie-versions")
	f, s := recordedServer(t, "virtual-folders-probe")
	f.serve(chain[0], chain[1], loadAnswer(t, "answers/refresh-item").as(refreshLine(item)))
	if err := s.Refresh(t.Context(), serverID, hd); err != nil {
		t.Errorf("Refresh(1080p) = %v", err)
	}
	wantLog(t, f, foldersLine, chain[0].line(), chain[1].line(), refreshLine(item))

	f, s = recordedServer(t, "virtual-folders-probe")
	f.serve(chain[0], chain[1], loadAnswer(t, "answers/media-updated-videofile"))
	if err := s.Refresh(t.Context(), serverID, uhd); err != nil {
		t.Errorf("Refresh(2160p) = %v", err)
	}
	wantLog(t, f, foldersLine, chain[0].line(), chain[1].line(), updatedLine)
	if got, want := f.sent(), `{"Updates":[{"Path":"/srv/jfmedia/movies/Film (2020)/Film (2020) - 2160p.mkv","UpdateType":"Modified"}]}`; !slices.Equal(got, []string{want}) {
		t.Errorf("bodies sent %q, want %q", got, want)
	}
}

// TestRefreshPathReportOnUnusableListing: a refresh whose locate read gets
// an answer no read can use, a series's episode listing over the body cap,
// still reports the video's path, as for a name miss.
func TestRefreshPathReportOnUnusableListing(t *testing.T) {
	steps := loadChain(t, "chain-episode")
	huge := answer{
		Request: underLine("00000000000000000000000000000112"), Status: http.StatusOK,
		Headers: map[string]string{"Content-Type": "application/json; charset=utf-8"},
		Body:    `{"Items":[],"TotalRecordCount":0,"StartIndex":0}` + strings.Repeat(" ", 5<<20),
	}
	f := chainFake(t, steps[0], huge, loadAnswer(t, "answers/media-updated-videofile"))
	if err := inProcess(t, f).Refresh(t.Context(), owned(probeEpisode, "/srv/jfmedia/tv", "tvshows/"+tvLib)); err != nil {
		t.Errorf("Refresh = %v, want the path report", err)
	}
	wantLog(t, f, steps[0].line(), huge.line(), updatedLine)
}

// TestLabelsNameMiss: a name search that finds nothing is an error naming
// the name, never "not held": Jellyfin can't be asked by path, so a miss
// doesn't prove the server lacks the video.
func TestLabelsNameMiss(t *testing.T) {
	f, s := recordedServer(t, "virtual-folders-probe")
	search := searchLine(moviesLib, "Probe Movie", jellyapi.KindMovie)
	f.serve(noHit(t, search))
	got, err := s.Labels(t.Context(), localProbe)
	if err != nil {
		t.Fatal(err)
	}
	want := "media server living-room: labels failed: found no item named Probe Movie at this path"
	if len(got) != 1 || got[0].NotHeld || got[0].Err != want {
		t.Errorf("Labels = %+v, want one line with the error %q", got, want)
	}
	wantLog(t, f, foldersLine, search)
	t.Run("adapter", func(t *testing.T) {
		f := newFake(t)
		f.serve(noHit(t, search))
		_, err := inProcess(t, f).Labels(t.Context(), movieTarget)
		if se, ok := errors.AsType[*mediaserver.ServerError](err); !ok || errors.Is(err, mediaserver.ErrNotHeld) ||
			se.Cause != mediaserver.CauseNotFound || se.Name != "Probe Movie" || !se.Answered {
			t.Errorf("Labels = %v, want an answered name miss for Probe Movie", err)
		}
	})
}

// pingServer runs the connection test over the adapter a, as the settings
// form would through the registry.
func pingServer(t *testing.T, a *adapter, roots ...string) error {
	t.Helper()
	kind := mediaserver.AdapterKind{Type: "jellyfin", Schema: schema, New: func(mediaserver.Config, mediasource.Deps) (mediaserver.Adapter, error) { return a, nil }}
	read := func(context.Context) ([]string, []media.SourceID) { return roots, nil }
	_, err := mediaserver.PingServer(t.Context(), []mediaserver.AdapterKind{kind}, mediasource.Deps{}, mediaserver.Config{ID: serverID, Type: "jellyfin"}, read, mediaserver.OSDir)
	return err
}

// TestEmbyFoldersRefused: an Emby server's library list, whose ids aren't
// Jellyfin's, fails the folder read as an unusable answer, so the
// connection test, a ping, a refresh and a label read all fail and no item
// request or refresh follows; the same calls on Jellyfin's own list send
// both.
func TestEmbyFoldersRefused(t *testing.T) {
	const unusable = "media server living-room: folder read failed: the server's answer could not be used"
	f := newFake(t)
	f.serveEvery(loadAnswer(t, "answers/emby-virtual-folders").as(foldersLine))
	a := inProcess(t, f)
	s := setOver(t, a, probeRoots...)
	if err := pingServer(t, a, probeRoots...); err == nil || err.Error() != unusable {
		t.Errorf("PingServer = %v, want %q", err, unusable)
	}
	if err := s.Ping(t.Context(), serverID); err == nil || err.Error() != unusable {
		t.Errorf("Ping = %v, want %q", err, unusable)
	}
	if err := s.Refresh(t.Context(), serverID, localProbe); err == nil || err.Error() != unusable {
		t.Errorf("Refresh = %v, want %q", err, unusable)
	}
	if got, err := s.Labels(t.Context(), localProbe); err != nil || len(got) != 1 || got[0].Err != unusable {
		t.Errorf("Labels = %+v %v, want the line %q", got, err, unusable)
	}
	wantLog(t, f, foldersLine, foldersLine, foldersLine, foldersLine)
	t.Run("jellyfin control", func(t *testing.T) {
		f, s := recordedServer(t, "virtual-folders-probe")
		search := searchLine(moviesLib, "Probe Movie", jellyapi.KindMovie)
		f.serve(noHit(t, search), loadAnswer(t, "answers/media-updated-videofile"), noHit(t, search))
		if err := s.Refresh(t.Context(), serverID, localProbe); err != nil {
			t.Errorf("Refresh = %v", err)
		}
		if _, err := s.Labels(t.Context(), localProbe); err != nil {
			t.Fatal(err)
		}
		wantLog(t, f, foldersLine, search, updatedLine, foldersLine, search)
	})
}

// TestFoldersVideoLibrariesOnly: music and book libraries are left out of
// the folders, silently, and every movie, show and untyped library's
// location is kept with its type and id.
func TestFoldersVideoLibrariesOnly(t *testing.T) {
	f := newFake(t)
	f.serveEvery(loadAnswer(t, "answers/virtual-folders-kinds"))
	got, err := inProcess(t, f).Folders(t.Context())
	want := []mediaserver.Folder{
		{Path: "/srv/jfmedia/movies", Library: moviesOwner},
		{Path: "/media/mixed", Library: "/00000000000000000000000000000106"},
		{Path: "/srv/jfmedia/y/Movies", Library: "movies/00000000000000000000000000000102"},
		{Path: "/srv/jfmedia/x/Movies", Library: "movies/00000000000000000000000000000103"},
		{Path: "/srv/jfmedia/tv", Library: "tvshows/00000000000000000000000000000104"},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Folders = %v %v, want %v", got, err, want)
	}
	t.Run("ping logs no warning", func(t *testing.T) {
		logs := captureWarnings(t)
		s := setOver(t, inProcess(t, f), append(slices.Clone(probeRoots), "/local/mixed")...)
		if err := s.Ping(t.Context(), serverID); err != nil {
			t.Errorf("Ping = %v", err)
		}
		if got := logs(); len(got) > 0 {
			t.Errorf("warnings %q, want none", got)
		}
	})
}

// captureWarnings swaps the default logger for one recording each record
// at WARN and above, restored at cleanup.
func captureWarnings(t *testing.T) func() []string {
	t.Helper()
	var mu sync.Mutex
	var got []string
	prev := slog.Default()
	slog.SetDefault(slog.New(recordHandler{mu: &mu, got: &got}))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got)
	}
}

type recordHandler struct {
	mu  *sync.Mutex
	got *[]string
}

func (recordHandler) Enabled(_ context.Context, l slog.Level) bool { return l >= slog.LevelWarn }

func (h recordHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	*h.got = append(*h.got, r.Message)
	return nil
}

func (h recordHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h recordHandler) WithGroup(string) slog.Handler { return h }

// wantFailure checks err is a *ServerError of cause and code, answered and
// transient as wanted.
func wantFailure(t *testing.T, err error, cause mediaserver.Cause, code int, answered, transient bool) {
	t.Helper()
	se, ok := errors.AsType[*mediaserver.ServerError](err)
	if !ok || se.Cause != cause || se.Code != code || se.Answered != answered || httpclient.IsTransient(err) != transient {
		t.Errorf("error %v, want cause %d code %d, answered %v, transient %v", err, cause, code, answered, transient)
	}
}

// TestErrorClasses: each Jellyfin failure is classified by its jellyapi
// type: a status by its code as httpclient retries it, an unusable or
// short answer permanent, a refusal before sending subflux's own, and no
// answer at all unreachable and transient.
func TestErrorClasses(t *testing.T) {
	for _, c := range []struct {
		name      string
		code      int
		transient bool
	}{
		{"503", http.StatusServiceUnavailable, true},
		{"429", http.StatusTooManyRequests, true},
		{"501", http.StatusNotImplemented, false},
		{"400", http.StatusBadRequest, false},
		{"401", http.StatusUnauthorized, false},
		{"404", http.StatusNotFound, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, s := recordedServer(t, "virtual-folders-probe")
			f.serve(noHit(t, searchLine(moviesLib, "Probe Movie", jellyapi.KindMovie)), failing(updatedLine, c.code))
			wantFailure(t, s.Refresh(t.Context(), serverID, localProbe), mediaserver.CauseStatus, c.code, true, c.transient)
		})
	}
	t.Run("unusable library list", func(t *testing.T) {
		vf := loadAnswer(t, "answers/virtual-folders-probe")
		vf.Body = "{}"
		f := newFake(t)
		f.serveEvery(vf)
		s := setOver(t, inProcess(t, f), probeRoots...)
		wantFailure(t, s.Refresh(t.Context(), serverID, localProbe), mediaserver.CauseUnknownAnswer, 0, true, false)
	})
	t.Run("short search with no match", func(t *testing.T) {
		f := newFake(t)
		search := searchLine(moviesLib, "Probe Movie", jellyapi.KindMovie)
		f.serve(listing(t, search, 2, row(id(1), "Probe Movie (1999)", jellyapi.KindMovie, "/srv/jfmedia/movies/Probe Movie (1999)/Probe Movie (1999).mkv")))
		_, err := inProcess(t, f).Labels(t.Context(), movieTarget)
		wantFailure(t, err, mediaserver.CauseUnknownAnswer, 0, true, false)
		if _, ok := errors.AsType[*jellyapi.ShortAnswerError](err); !ok {
			t.Errorf("Labels = %v, want errors.As to reach jellyapi's short answer", err)
		}
	})
	t.Run("refused before sending", func(t *testing.T) {
		f := newFake(t)
		err := inProcess(t, f).Refresh(t.Context(), mediaserver.Target{Path: "/srv/\xff.mkv"})
		wantFailure(t, err, mediaserver.CauseConfig, 0, false, false)
		wantLog(t, f)
	})
	t.Run("unreachable", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		srv.Close()
		c, err := jellyapi.New(srv.URL, masked.NewSecret(testKey), jellyapi.WithMaxAttempts(1), jellyapi.WithLogger(slog.New(slog.DiscardHandler)))
		if err != nil {
			t.Fatal(err)
		}
		_, err = (&adapter{c: c}).Folders(t.Context())
		wantFailure(t, err, mediaserver.CauseUnreachable, 0, false, true)
	})
}

// TestRedirectNeverFollowed: the adapter's client refuses every redirect,
// so the API key never reaches another host.
func TestRedirectNeverFollowed(t *testing.T) {
	var reached atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached.Add(1) }))
	t.Cleanup(target.Close)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusFound)
	}))
	t.Cleanup(origin.Close)
	a, err := newJellyfin(jellyfinConfig(serverID, origin.URL, testKey), mediasource.Deps{Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Folders(t.Context()); err == nil {
		t.Error("Folders through a redirect succeeded")
	}
	if err := a.Refresh(t.Context(), movieTarget); err == nil {
		t.Error("Refresh through a redirect succeeded")
	}
	if n := reached.Load(); n != 0 {
		t.Errorf("the redirect target saw %d requests, want none", n)
	}
}

// TestBaseURLPathKept: a url with a path, Jellyfin's base URL setting,
// sends every request under that path.
func TestBaseURLPathKept(t *testing.T) {
	f := newFake(t)
	f.serveEvery(loadAnswer(t, "answers/virtual-folders-probe"))
	mux := http.NewServeMux()
	mux.Handle("/jellyfin/", http.StripPrefix("/jellyfin", f))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	a, err := newJellyfin(jellyfinConfig(serverID, srv.URL+"/jellyfin", testKey), mediasource.Deps{})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := a.Folders(t.Context()); err != nil || len(got) == 0 {
		t.Errorf("Folders = %v %v, want the recorded libraries read under /jellyfin", got, err)
	}
	wantLog(t, f, foldersLine)
}

// TestConfigRefusalsNameNoValue: a url or an API key jellyapi would refuse
// is refused at its own field by a sentence that holds no part of it.
func TestConfigRefusalsNameNoValue(t *testing.T) {
	for _, c := range []struct{ name, url, key, field string }{
		{"userinfo", "https://user:MARKER@jellyfin:8096", testKey, "url"},
		{"query", "https://jellyfin:8096/?api_key=MARKER", testKey, "url"},
		{"fragment", "https://jellyfin:8096/#MARKER", testKey, "url"},
		{"scheme", "MARKER://jellyfin:8096", testKey, "url"},
		{"key with a space", "http://jellyfin:8096", "MARKER key", "api_key"},
		{"key with a quote", "http://jellyfin:8096", `MARKER"`, "api_key"},
	} {
		t.Run(c.name, func(t *testing.T) {
			doc := "- {id: living-room, type: jellyfin, url: '" + c.url + "', api_key: '" + c.key + "'}"
			var n yaml.Node
			if err := yaml.Unmarshal([]byte(doc), &n); err != nil {
				t.Fatal(err)
			}
			_, errs := mediaserver.ParseConfigs(n.Content[0], []mediaserver.AdapterKind{Kind})
			if len(errs) != 1 || errs[0].Path != "media_servers[0]."+c.field || !strings.HasPrefix(errs[0].Message, "must be ") {
				t.Fatalf("ParseConfigs = %v, want one refusal naming %s", errs, c.field)
			}
			if strings.Contains(strings.ToLower(errs[0].Message), "marker") {
				t.Errorf("refusal %q holds the value", errs[0].Message)
			}
		})
	}
	t.Run("accepted", func(t *testing.T) {
		if _, err := newJellyfin(jellyfinConfig(serverID, "http://[::1]:8096/jellyfin", testKey), mediasource.Deps{}); err != nil {
			t.Errorf("newJellyfin of a bracketed IPv6 url with a base path: %v", err)
		}
	})
}
