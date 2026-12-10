package plex

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/masked"
	"github.com/cplieger/plexapi/v4"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/status"
	"go.yaml.in/yaml/v4"
)

const (
	probeMovie = "/data/plexmedia/movies/Probe Movie (2020)/Probe Movie (2020).mkv"
	localProbe = "/media/movies/Probe Movie (2020)/Probe Movie (2020).mkv"
	// localTwoEpisodes is the file Plex holds as two episodes, keys 11 and 12.
	localTwoEpisodes = "/media/tv/Probe Show/Season 01/Probe Show - S01E03-E04.mkv"
	localEpisode     = "/media/tv/Probe Show/Season 01/Probe Show - S01E01.mkv"
	localNoSuchMovie = "/media/movies/No Such Movie (1999)/No Such Movie (1999).mkv"
)

// probeRoots are subflux's folders that pair with the recorded sections'
// folders under /data/plexmedia.
var probeRoots = []string{"/media/movies", "/media/tv", "/media/x/Movies", "/media/y/Movies"}

// probeLibrary is a fake Plex with one movie section holding the movie.
func probeLibrary() *fakePlex {
	f := newFakePlex()
	f.addSection("1", plexapi.SectionTypeMovie, "/data/plexmedia/movies")
	f.put("1", row("1", "movie", probeMovie))
	return f
}

// recordedServer is a fake Plex answering the recorded sections answer on
// every folder read and the named recorded answers in turn, behind an
// active Set over probeRoots.
func recordedServer(t *testing.T, sections string, names ...string) (*fakePlex, *mediaserver.Set, *status.Store) {
	t.Helper()
	f := newFakePlex()
	f.serveEvery(t, "sections/"+sections)
	f.replay(t, names...)
	s, st := setOver(t, inProcess(t, f), probeRoots...)
	return f, s, st
}

const sectionsLine = "GET /library/sections"

func putLine(key string) string { return "PUT /library/metadata/" + key + "/refresh" }

func metadataLine(key string) string { return "GET /library/metadata/" + key }

// searchLine is the request line of the recorded search answer name.
func searchLine(t *testing.T, name string) string {
	t.Helper()
	return loadAnswer(t, "search/"+name).line()
}

// refreshed is Plex's recorded 200 to a refresh, for key.
func refreshed(t *testing.T, key string) answer {
	t.Helper()
	return loadAnswer(t, "refresh/refresh-held").as(putLine(key))
}

// gone is Plex's recorded 404 to a refresh of a key it no longer holds,
// for key, carrying the protocol marker or not.
func gone(t *testing.T, key string, marked bool) answer {
	t.Helper()
	a := loadAnswer(t, "refresh/refresh-removed").as(putLine(key))
	if !marked {
		a = a.unmarked()
	}
	return a
}

// failing is a marked answer of code to line, with no body.
func failing(line string, code int) answer {
	return answer{Request: line, Status: code, Headers: map[string]string{"X-Plex-Protocol": "1.0"}}
}

// emptyObject is a 200 whose body is "{}", for the recorded search name.
func emptyObject(t *testing.T, name string) answer {
	t.Helper()
	a := loadAnswer(t, "search/"+name)
	a.Body = "{}"
	return a
}

func wantLog(t *testing.T, f *fakePlex, want ...string) {
	t.Helper()
	if got := f.log(); !slices.Equal(got, want) {
		t.Errorf("requests\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// wantFailure checks err is a *ServerError of cause and code that the
// server answered, transient as wanted.
func wantFailure(t *testing.T, err error, cause mediaserver.Cause, code int, transient bool) {
	t.Helper()
	se, ok := errors.AsType[*mediaserver.ServerError](err)
	if !ok || se.Cause != cause || se.Code != code || !se.Answered || httpclient.IsTransient(err) != transient {
		t.Errorf("error %v, want cause %d code %d answered, transient %v", err, cause, code, transient)
	}
}

// request is one logged request as its method, route and query.
type request struct {
	method, path string
	query        url.Values
}

func parsed(t *testing.T, logged string) request {
	t.Helper()
	method, uri, _ := strings.Cut(logged, " ")
	u, err := url.ParseRequestURI(uri)
	if err != nil {
		t.Fatal(err)
	}
	return request{method: method, path: u.Path, query: u.Query()}
}

// TestPlexRefreshByPath: a refresh through the Set reads the sections,
// searches the owning section for the video's server path in one page, and
// refreshes the one item found, by key.
func TestPlexRefreshByPath(t *testing.T) {
	f, s, _ := recordedServer(t, "sections-probe", "search/movie-hit")
	f.serve(refreshed(t, "3"))
	if err := s.Refresh(t.Context(), "plex", localProbe); err != nil {
		t.Fatalf("Refresh = %v", err)
	}
	log := f.log()
	if len(log) != 3 {
		t.Fatalf("requests %v, want the folder read, one search and one refresh", log)
	}
	if r := parsed(t, log[0]); r.method != http.MethodGet || r.path != "/library/sections" {
		t.Errorf("first request %v, want the section list", log[0])
	}
	r := parsed(t, log[1])
	want := url.Values{"type": {"1"}, "file": {probeMovie}, "X-Plex-Container-Start": {"0"}, "X-Plex-Container-Size": {"100"}}
	if r.method != http.MethodGet || r.path != "/library/sections/1/all" || !queryEqual(r.query, want) {
		t.Errorf("second request %v, want the movie section's file search %v", log[1], want)
	}
	if log[2] != putLine("3") {
		t.Errorf("third request %v, want the item's refresh", log[2])
	}
}

func queryEqual(a, b url.Values) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if !slices.Equal(v, b[k]) {
			return false
		}
	}
	return true
}

func TestNewRefusesBadURL(t *testing.T) {
	for name, url := range map[string]string{"scheme": "ftp://plex:32400", "host": "http://"} {
		t.Run(name, func(t *testing.T) {
			if _, err := newPlex(plexConfig("plex", url, testToken), mediasource.Deps{}); err == nil {
				t.Errorf("newPlex(%q) succeeded", url)
			}
		})
	}
}

func TestNewAcceptsBracketedIPv6(t *testing.T) {
	if _, err := newPlex(plexConfig("plex", "http://[::1]:32400", testToken), mediasource.Deps{}); err != nil {
		t.Errorf("newPlex of a bracketed IPv6 url: %v", err)
	}
}

// TestConfigURLRefusalNamesNoValue: a url Plex would refuse, or one holding
// a credential in userinfo, query or fragment, is refused by a sentence
// naming the field, so the value never reaches the field message.
func TestConfigURLRefusalNamesNoValue(t *testing.T) {
	for name, url := range map[string]string{
		"userinfo": "https://user:MARKER@plex:32400",
		"query":    "https://plex:32400/?X-Plex-Token=MARKER",
		"fragment": "https://plex:32400/#MARKER",
		"scheme":   "MARKER://plex:32400",
		"parse":    "http://plex:MARKER",
		// No MARKER fits the cases below: each is refused for its shape.
		"bare query":    "https://plex:32400/?",
		"bare fragment": "https://plex:32400/#",
		"no host":       "http:///library",
		"port, no host": "http://:32400",
	} {
		t.Run(name, func(t *testing.T) {
			doc := "- {id: plex, type: plex, url: '" + url + "', token: " + testToken + "}"
			var n yaml.Node
			if err := yaml.Unmarshal([]byte(doc), &n); err != nil {
				t.Fatal(err)
			}
			_, errs := mediaserver.ParseConfigs(n.Content[0], []mediaserver.AdapterKind{Kind})
			if len(errs) != 1 || errs[0].Path != "media_servers[0].url" || !strings.HasPrefix(errs[0].Message, "must be ") {
				t.Fatalf("ParseConfigs(url %q) = %v, want one refusal naming url", url, errs)
			}
			if strings.Contains(strings.ToLower(errs[0].Message), "marker") {
				t.Errorf("refusal %q holds the url's value", errs[0].Message)
			}
		})
	}
}

// TestConfigURLPathRefused: a url with a path is refused at its field with
// the reason, since plexapi would send every request to the host's root;
// the host's root itself, with or without its slash, is accepted.
func TestConfigURLPathRefused(t *testing.T) {
	parse := func(t *testing.T, url string) []formschema.FieldError {
		t.Helper()
		var n yaml.Node
		if err := yaml.Unmarshal([]byte("- {id: plex, type: plex, url: '"+url+"', token: "+testToken+"}"), &n); err != nil {
			t.Fatal(err)
		}
		_, errs := mediaserver.ParseConfigs(n.Content[0], []mediaserver.AdapterKind{Kind})
		return errs
	}
	const want = "must be the server's address with no path; a path prefix is not supported"
	for name, url := range map[string]string{"prefix": "https://proxy.example/plex", "prefix and slash": "https://proxy.example/plex/", "web path": "http://plex:32400/web"} {
		t.Run(name, func(t *testing.T) {
			if errs := parse(t, url); len(errs) != 1 || errs[0].Path != "media_servers[0].url" || errs[0].Message != want {
				t.Errorf("ParseConfigs = %v, want the url refused: %s", errs, want)
			}
		})
	}
	for name, url := range map[string]string{"root": "http://plex:32400", "root and slash": "http://plex:32400/"} {
		t.Run(name, func(t *testing.T) {
			if errs := parse(t, url); len(errs) != 0 {
				t.Errorf("ParseConfigs = %v, want the url accepted", errs)
			}
		})
	}
}

// TestPingServerThroughKind: the connection test reads the sections through
// the registry's New, so a refused token answers before any Save.
func TestPingServerThroughKind(t *testing.T) {
	f := probeLibrary()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	kinds := []mediaserver.AdapterKind{Kind}
	roots := func(context.Context) ([]string, []media.SourceID) { return []string{"/media/movies"}, nil }
	rep, err := mediaserver.PingServer(t.Context(), kinds, mediasource.Deps{}, plexConfig("plex", srv.URL, testToken), roots, mediaserver.OSDir)
	if want := "Connected. subflux's /media/movies is plex's /data/plexmedia/movies."; err != nil || rep.Text() != want {
		t.Errorf("PingServer = %q %v, want %q", rep.Text(), err, want)
	}
	if !slices.Equal(f.log(), []string{"GET /library/sections"}) {
		t.Errorf("requests %v, want one section list", f.log())
	}
	_, err = mediaserver.PingServer(t.Context(), kinds, mediasource.Deps{}, plexConfig("plex", srv.URL, "wrong"), roots, mediaserver.OSDir)
	if se, ok := errors.AsType[*mediaserver.ServerError](err); !ok || se.Cause != mediaserver.CauseStatus || se.Code != http.StatusUnauthorized ||
		err.Error() != "media server plex: folder read failed: the server answered 401 Unauthorized" {
		t.Errorf("PingServer with a refused token = %v, want its 401", err)
	}
	if _, ok := errors.AsType[*plexapi.StatusError](err); !ok {
		t.Errorf("PingServer = %v, want errors.As to reach plexapi's status", err)
	}
}

// TestRedirectNeverFollowed: the adapter's client refuses every redirect,
// so the token never reaches another host.
func TestRedirectNeverFollowed(t *testing.T) {
	var reached atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
	}))
	t.Cleanup(target.Close)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusFound)
	}))
	t.Cleanup(origin.Close)
	a, err := newPlex(plexConfig("plex", origin.URL, testToken), mediasource.Deps{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Folders(t.Context()); err == nil {
		t.Error("Folders through a redirect succeeded")
	}
	owner := mediaserver.Target{Path: probeMovie, Owners: []mediaserver.Folder{{Path: "/data/plexmedia/movies", Library: "1/movie"}}}
	if err := a.Refresh(t.Context(), owner); err == nil {
		t.Error("Refresh through a redirect succeeded")
	}
	if n := reached.Load(); n != 0 {
		t.Errorf("the redirect target saw %d requests, want none", n)
	}
}

// TestRefreshRefusedKeySendsNothing: a key that breaks plexapi's rating key
// rule is refused before sending, as subflux's own refusal.
func TestRefreshRefusedKeySendsNothing(t *testing.T) {
	f := newFakePlex()
	f.addSection("1", plexapi.SectionTypeMovie, "/data/plexmedia/movies")
	f.put("1", row("../x", "movie", probeMovie))
	s, _ := setOver(t, inProcess(t, f), "/media/movies")
	err := s.Refresh(t.Context(), "plex", localProbe)
	if se, ok := errors.AsType[*mediaserver.ServerError](err); !ok || se.Cause != mediaserver.CauseConfig || httpclient.IsTransient(err) {
		t.Errorf("Refresh = %v, want subflux's permanent refusal", err)
	}
	if slices.ContainsFunc(f.log(), func(r string) bool { return strings.HasPrefix(r, "PUT ") }) {
		t.Errorf("requests %v, want no refresh sent", f.log())
	}
}

// TestRefreshTwoEpisodeFile: a file Plex holds as two episodes gets a
// refresh for each.
func TestRefreshTwoEpisodeFile(t *testing.T) {
	f, s, _ := recordedServer(t, "sections-probe", "search/two-episode-file")
	f.serve(refreshed(t, "11"))
	f.serve(refreshed(t, "12"))
	if err := s.Refresh(t.Context(), "plex", localTwoEpisodes); err != nil {
		t.Errorf("Refresh = %v", err)
	}
	wantLog(t, f, sectionsLine, searchLine(t, "two-episode-file"), putLine("11"), putLine("12"))
}

// TestRefreshSkipsVanishedItem: a refresh answering 404 is explained by a
// second search that no longer lists the key, so the call succeeds.
func TestRefreshSkipsVanishedItem(t *testing.T) {
	for _, marked := range []bool{true, false} {
		t.Run(markName(marked), func(t *testing.T) {
			f, s, _ := recordedServer(t, "sections-probe", "search/two-episode-file")
			f.serve(gone(t, "11", marked))
			f.serve(refreshed(t, "12"))
			f.serve(loadAnswer(t, "search/two-episode-file").listing(t, "12"))
			if err := s.Refresh(t.Context(), "plex", localTwoEpisodes); err != nil {
				t.Errorf("Refresh = %v", err)
			}
			search := searchLine(t, "two-episode-file")
			wantLog(t, f, sectionsLine, search, putLine("11"), putLine("12"), search)
		})
	}
	t.Run("recorded removal", func(t *testing.T) {
		f, s, _ := recordedServer(t, "sections-probe", "search/movie-hit", "refresh/refresh-removed", "search/replacement-gone")
		if err := s.Refresh(t.Context(), "plex", localProbe); err != nil {
			t.Errorf("Refresh = %v", err)
		}
		search := searchLine(t, "movie-hit")
		wantLog(t, f, sectionsLine, search, putLine("3"), search)
	})
}

func markName(marked bool) string {
	if marked {
		return "marked"
	}
	return "markerless"
}

// TestRefresh404StillListed: a 404 on a key the second search still lists
// fails the call with that 404, permanent, and no third search is sent.
func TestRefresh404StillListed(t *testing.T) {
	for _, marked := range []bool{true, false} {
		t.Run(markName(marked), func(t *testing.T) {
			f, s, _ := recordedServer(t, "sections-probe", "search/movie-hit", "search/movie-hit")
			f.serve(gone(t, "3", marked))
			err := s.Refresh(t.Context(), "plex", localProbe)
			wantFailure(t, err, mediaserver.CauseStatus, http.StatusNotFound, false)
			search := searchLine(t, "movie-hit")
			wantLog(t, f, sectionsLine, search, putLine("3"), search)
		})
	}
}

// TestRefresh404RecheckFails: a second search that fails explains no 404,
// so the call fails with the search's own class.
func TestRefresh404RecheckFails(t *testing.T) {
	for _, marked := range []bool{true, false} {
		t.Run(markName(marked), func(t *testing.T) {
			search := searchLine(t, "movie-hit")
			for _, c := range []struct {
				name      string
				recheck   answer
				cause     mediaserver.Cause
				code      int
				transient bool
			}{
				{"503", failing(search, http.StatusServiceUnavailable), mediaserver.CauseStatus, http.StatusServiceUnavailable, true},
				{"unusable", emptyObject(t, "movie-hit"), mediaserver.CauseUnknownAnswer, 0, false},
			} {
				t.Run(c.name, func(t *testing.T) {
					f, s, _ := recordedServer(t, "sections-probe", "search/movie-hit")
					f.serve(gone(t, "3", marked))
					f.serve(c.recheck)
					err := s.Refresh(t.Context(), "plex", localProbe)
					wantFailure(t, err, c.cause, c.code, c.transient)
					wantLog(t, f, sectionsLine, search, putLine("3"), search)
				})
			}
		})
	}
}

// TestRefreshNoItem: a counted empty search answers ErrNotHeld with no
// refresh sent, and records no failure.
func TestRefreshNoItem(t *testing.T) {
	f, s, st := recordedServer(t, "sections-probe", "search/counted-zero")
	if err := s.Refresh(t.Context(), "plex", localNoSuchMovie); !errors.Is(err, mediaserver.ErrNotHeld) {
		t.Errorf("Refresh = %v, want ErrNotHeld", err)
	}
	wantLog(t, f, sectionsLine, searchLine(t, "counted-zero"))
	if text, raised := alert(st); raised {
		t.Errorf("alert %q raised for a video the server doesn't hold", text)
	}
}

// TestSubstringHitFiltered: Plex answers a path differing only in case with
// the movie's row, and the exact match keeps it out, so nothing is
// refreshed; the exact path refreshes the one key.
func TestSubstringHitFiltered(t *testing.T) {
	const lowered = "/media/movies/probe movie (2020)/probe movie (2020).mkv"
	f, s, _ := recordedServer(t, "sections-probe", "search/case-only", "search/case-only")
	if err := s.Refresh(t.Context(), "plex", lowered); !errors.Is(err, mediaserver.ErrNotHeld) {
		t.Errorf("Refresh of the lowercased path = %v, want ErrNotHeld", err)
	}
	labels, err := s.Labels(t.Context(), lowered)
	if err != nil || len(labels) != 1 || !labels[0].NotHeld {
		t.Errorf("Labels of the lowercased path = %+v %v, want not held", labels, err)
	}
	search := searchLine(t, "case-only")
	wantLog(t, f, sectionsLine, search, sectionsLine, search)

	f, s, _ = recordedServer(t, "sections-probe", "search/movie-hit")
	f.serve(refreshed(t, "3"))
	if err := s.Refresh(t.Context(), "plex", localProbe); err != nil {
		t.Errorf("Refresh of the exact path = %v", err)
	}
	wantLog(t, f, sectionsLine, searchLine(t, "movie-hit"), putLine("3"))
}

// TestRefreshEveryHolderOrderFree: one key's failure doesn't stop the
// other's refresh, and the answer is the same whichever key fails first: a
// transient failure makes the call transient, even beside a permanent one.
func TestRefreshEveryHolderOrderFree(t *testing.T) {
	search := searchLine(t, "two-episode-file")
	for _, c := range []struct {
		name string
		// x and y answer the refreshes of the subtest's first and second
		// key, whichever the search lists first.
		x, y    func(t *testing.T, key string) answer
		recheck *answer
	}{
		{name: "503 and success", x: unavailable, y: refreshed},
		{name: "400 and 503", x: refused, y: unavailable},
		{name: "404 still listed and 503", x: stale, y: unavailable, recheck: new(loadAnswer(t, "search/two-episode-file"))},
		{name: "503 and 404 with an unusable recheck", x: unavailable, y: stale, recheck: new(emptyObject(t, "two-episode-file"))},
	} {
		for _, keys := range [][2]string{{"11", "12"}, {"12", "11"}} {
			t.Run(c.name+" "+keys[0]+" first", func(t *testing.T) {
				f, s, _ := recordedServer(t, "sections-probe", "search/two-episode-file")
				f.serve(c.x(t, keys[0]))
				f.serve(c.y(t, keys[1]))
				want := []string{sectionsLine, search, putLine("11"), putLine("12")}
				if c.recheck != nil {
					f.serve(*c.recheck)
					want = append(want, search)
				}
				err := s.Refresh(t.Context(), "plex", localTwoEpisodes)
				wantFailure(t, err, mediaserver.CauseStatus, http.StatusServiceUnavailable, true)
				wantLog(t, f, want...)
			})
		}
	}
}

// unavailable is a marked 503 to key's refresh.
func unavailable(_ *testing.T, key string) answer {
	return failing(putLine(key), http.StatusServiceUnavailable)
}

// refused is a marked 400 to key's refresh, a permanent failure that is no
// 404, so no recheck follows.
func refused(_ *testing.T, key string) answer {
	return failing(putLine(key), http.StatusBadRequest)
}

// stale is Plex's marked 404 to key's refresh.
func stale(t *testing.T, key string) answer { return gone(t, key, true) }

// TestSearchUnknownAnswer: a search answer the exact match can't account
// for is a permanent unusable answer for a refresh and for labels, never
// not held, and nothing is refreshed.
func TestSearchUnknownAnswer(t *testing.T) {
	line := searchLine(t, "movie-hit")
	hit := loadAnswer(t, "search/movie-hit")
	for name, a := range map[string]answer{
		"unpaged hit":      loadAnswer(t, "search/unpaged-hit").as(line),
		"unpaged miss":     loadAnswer(t, "search/unpaged-miss").as(line),
		"empty object":     emptyObject(t, "movie-hit"),
		"size off":         hit.edited(t, func(mc map[string]any) { mc["size"] = 2 }),
		"total above":      hit.edited(t, func(mc map[string]any) { mc["totalSize"] = 2 }),
		"total below":      hit.edited(t, func(mc map[string]any) { mc["totalSize"] = 0 }),
		"row with no part": hit.edited(t, func(mc map[string]any) { delete(mc["Metadata"].([]any)[0].(map[string]any), "Media") }),
	} {
		t.Run(name, func(t *testing.T) {
			f, s, _ := recordedServer(t, "sections-probe")
			f.serve(a)
			f.serve(a)
			err := s.Refresh(t.Context(), "plex", localProbe)
			wantFailure(t, err, mediaserver.CauseUnknownAnswer, 0, false)
			labels, err := s.Labels(t.Context(), localProbe)
			if want := "media server plex: labels failed: the server's answer could not be used"; err != nil || len(labels) != 1 || labels[0].NotHeld || labels[0].Err != want {
				t.Errorf("Labels = %+v %v, want %q", labels, err, want)
			}
			wantLog(t, f, sectionsLine, line, sectionsLine, line)
		})
	}
}

// TestSearchInOwningSections: a video is searched only in the section that
// owns its folder, with the metadata type that section holds.
func TestSearchInOwningSections(t *testing.T) {
	f, s, _ := recordedServer(t, "sections-probe", "search/show-hit", "search/movie-hit")
	f.serve(refreshed(t, "9"))
	f.serve(refreshed(t, "3"))
	if err := s.Refresh(t.Context(), "plex", localEpisode); err != nil {
		t.Errorf("Refresh of the episode = %v", err)
	}
	if err := s.Refresh(t.Context(), "plex", localProbe); err != nil {
		t.Errorf("Refresh of the movie = %v", err)
	}
	wantLog(t, f, sectionsLine, searchLine(t, "show-hit"), putLine("9"), sectionsLine, searchLine(t, "movie-hit"), putLine("3"))
	for _, r := range f.log()[1:2] {
		if q := parsed(t, r).query; q.Get("type") != "4" {
			t.Errorf("episode search %v, want type 4", r)
		}
	}
}

// TestRefreshEveryOwner: two sections over one folder are both searched and
// each key listed gets one refresh, a key both list only one.
func TestRefreshEveryOwner(t *testing.T) {
	a, b := searchLine(t, "shared-folder-a"), searchLine(t, "shared-folder-b")
	t.Run("a key each", func(t *testing.T) {
		f, s, _ := recordedServer(t, "sections-owners", "search/shared-folder-a", "search/shared-folder-b")
		f.serve(refreshed(t, "3"))
		f.serve(refreshed(t, "18"))
		if err := s.Refresh(t.Context(), "plex", localProbe); err != nil {
			t.Errorf("Refresh = %v", err)
		}
		wantLog(t, f, sectionsLine, a, b, putLine("3"), putLine("18"))
	})
	t.Run("one key in both", func(t *testing.T) {
		f, s, _ := recordedServer(t, "sections-owners", "search/shared-folder-a")
		f.serve(loadAnswer(t, "search/shared-folder-a").as(b))
		f.serve(refreshed(t, "3"))
		if err := s.Refresh(t.Context(), "plex", localProbe); err != nil {
			t.Errorf("Refresh = %v", err)
		}
		wantLog(t, f, sectionsLine, a, b, putLine("3"))
	})
}

// TestRefreshReplacementGetsPut: a key the second search lists that the
// first didn't, the item Plex made when the file came back, gets its own
// refresh; that refresh's 404 is permanent with no third search.
func TestRefreshReplacementGetsPut(t *testing.T) {
	search := searchLine(t, "movie-hit")
	t.Run("refreshed", func(t *testing.T) {
		f, s, _ := recordedServer(t, "sections-probe", "search/movie-hit", "refresh/refresh-removed", "search/replacement-after", "refresh/refresh-held")
		if err := s.Refresh(t.Context(), "plex", localProbe); err != nil {
			t.Errorf("Refresh = %v", err)
		}
		wantLog(t, f, sectionsLine, search, putLine("3"), search, putLine("19"))
	})
	t.Run("its 404", func(t *testing.T) {
		f, s, _ := recordedServer(t, "sections-probe", "search/movie-hit", "refresh/refresh-removed", "search/replacement-after")
		f.serve(gone(t, "19", true))
		err := s.Refresh(t.Context(), "plex", localProbe)
		wantFailure(t, err, mediaserver.CauseStatus, http.StatusNotFound, false)
		wantLog(t, f, sectionsLine, search, putLine("3"), search, putLine("19"))
	})
}

// TestPlexFoldersVideoSectionsOnly: music and photo sections are left out
// of the folders, every movie and show section's location kept.
func TestPlexFoldersVideoSectionsOnly(t *testing.T) {
	f := newFakePlex()
	f.serveEvery(t, "sections/sections-kinds")
	got, err := inProcess(t, f).Folders(t.Context())
	want := []mediaserver.Folder{
		{Path: "/data/plexmedia/movies/Kids", Library: "6/movie"},
		{Path: "/data/plexmedia/movies", Library: "1/movie"},
		{Path: "/data/plexmedia/movies", Library: "5/movie"},
		{Path: "/data/plexmedia/x/Movies", Library: "3/movie"},
		{Path: "/data/plexmedia/y/Movies", Library: "4/movie"},
		{Path: "/data/plexmedia/tv", Library: "2/show"},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Folders = %v %v, want %v", got, err, want)
	}
}

// TestErrorClasses: each Plex failure is classified by its status, never
// by plexapi's unknown-answer test alone: a marked 404 on a read is
// transient, a 404 on a refresh permanent marked or not, a 200 no read can
// use permanent, and a status as httpclient retries it.
func TestErrorClasses(t *testing.T) {
	search := searchLine(t, "movie-hit")
	for _, c := range []struct {
		name      string
		answers   []answer
		cause     mediaserver.Cause
		code      int
		transient bool
	}{
		{"marked 404 on a search", []answer{loadAnswer(t, "refresh/refresh-removed").as(search)}, mediaserver.CauseStatus, http.StatusNotFound, true},
		{"marked 404 on a refresh", []answer{loadAnswer(t, "search/movie-hit"), gone(t, "3", true), loadAnswer(t, "search/movie-hit")}, mediaserver.CauseStatus, http.StatusNotFound, false},
		{"markerless 404 on a refresh", []answer{loadAnswer(t, "search/movie-hit"), gone(t, "3", false), loadAnswer(t, "search/movie-hit")}, mediaserver.CauseStatus, http.StatusNotFound, false},
		{"unusable 200", []answer{emptyObject(t, "movie-hit")}, mediaserver.CauseUnknownAnswer, 0, false},
		{"501", []answer{loadAnswer(t, "search/movie-hit"), failing(putLine("3"), http.StatusNotImplemented)}, mediaserver.CauseStatus, http.StatusNotImplemented, false},
		{"400", []answer{loadAnswer(t, "search/movie-hit"), failing(putLine("3"), http.StatusBadRequest)}, mediaserver.CauseStatus, http.StatusBadRequest, false},
		{"401", []answer{loadAnswer(t, "search/movie-hit"), failing(putLine("3"), http.StatusUnauthorized)}, mediaserver.CauseStatus, http.StatusUnauthorized, false},
		{"503", []answer{loadAnswer(t, "search/movie-hit"), failing(putLine("3"), http.StatusServiceUnavailable)}, mediaserver.CauseStatus, http.StatusServiceUnavailable, true},
		{"429", []answer{loadAnswer(t, "search/movie-hit"), failing(putLine("3"), http.StatusTooManyRequests)}, mediaserver.CauseStatus, http.StatusTooManyRequests, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, s, _ := recordedServer(t, "sections-probe")
			for _, a := range c.answers {
				f.serve(a)
			}
			wantFailure(t, s.Refresh(t.Context(), "plex", localProbe), c.cause, c.code, c.transient)
		})
	}
	t.Run("marked 404 on a metadata read", func(t *testing.T) {
		f := newFakePlex()
		f.replay(t, "search/movie-hit")
		f.serve(loadAnswer(t, "refresh/refresh-removed").as(metadataLine("3")))
		_, err := inProcess(t, f).Labels(t.Context(), movieTarget)
		wantFailure(t, err, mediaserver.CauseStatus, http.StatusNotFound, true)
	})
	t.Run("unreachable", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		srv.Close()
		c, err := plexapi.New(srv.URL, masked.NewSecret(testToken), plexapi.WithMaxAttempts(1))
		if err != nil {
			t.Fatal(err)
		}
		_, err = (&adapter{c: c}).Folders(t.Context())
		se, ok := errors.AsType[*mediaserver.ServerError](err)
		if !ok || se.Cause != mediaserver.CauseUnreachable || se.Answered || !httpclient.IsTransient(err) {
			t.Errorf("Folders of a closed server = %v, want unreachable, unanswered and transient", err)
		}
	})
}

// movieTarget is the movie's server path in the movie section.
var movieTarget = mediaserver.Target{Path: probeMovie, Owners: []mediaserver.Folder{{Path: "/data/plexmedia/movies", Library: "1/movie"}}}
