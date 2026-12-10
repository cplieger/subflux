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
	"github.com/cplieger/plexapi/v4"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediasource"
	"go.yaml.in/yaml/v4"
)

const (
	probeMovie  = "/data/plexmedia/movies/Probe Movie (2020)/Probe Movie (2020).mkv"
	localProbe  = "/media/movies/Probe Movie (2020)/Probe Movie (2020).mkv"
	searchProbe = "GET /library/sections/1/all?type=1&file=%2Fdata%2Fplexmedia%2Fmovies%2FProbe%20Movie%20%282020%29%2FProbe%20Movie%20%282020%29.mkv&X-Plex-Container-Start=0&X-Plex-Container-Size=100"
)

// probeLibrary is a fake Plex with PROBE's movie section, answering the
// movie's file search with plexapi's recorded paged hit.
func probeLibrary() *fakePlex {
	f := newFakePlex()
	f.addSection("1", plexapi.SectionTypeMovie, "/data/plexmedia/movies")
	f.put("1", row("1", "movie", probeMovie))
	f.bodies[searchProbe] = "file-search-paged-hit.json"
	return f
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
	f := probeLibrary()
	s, _ := setOver(t, inProcess(t, f), "/media/movies")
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
	if log[2] != "PUT /library/metadata/1/refresh" {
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

// TestRedirectNeverFollowed: plexapi's own client refuses every redirect,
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

// TestPlexStatusTransientRule: a refresh's status is retried as httpclient
// retries it, 429 included, which plexapi leaves to a rate-limit option.
func TestPlexStatusTransientRule(t *testing.T) {
	for code, want := range map[int]bool{
		http.StatusServiceUnavailable: true, http.StatusTooManyRequests: true,
		http.StatusNotImplemented: false, http.StatusUnauthorized: false,
	} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			f := probeLibrary()
			f.hook = func(r *http.Request) int {
				if r.Method == http.MethodPut {
					return code
				}
				return 0
			}
			s, _ := setOver(t, inProcess(t, f), "/media/movies")
			err := s.Refresh(t.Context(), "plex", localProbe)
			if se, ok := errors.AsType[*mediaserver.ServerError](err); !ok || se.Cause != mediaserver.CauseStatus || se.Code != code || !se.Answered || httpclient.IsTransient(err) != want {
				t.Errorf("Refresh answered %d = %v, want its status, transient %v", code, err, want)
			}
		})
	}
}

func TestLabelsSidecarsOnly(t *testing.T) {
	f := newFakePlex()
	f.addSection("1", plexapi.SectionTypeMovie, "/media/movies")
	movie := recorded(t, "movie-two-sidecars")
	f.put("1", movie)
	a := inProcess(t, f)
	got, err := a.Labels(t.Context(), mediaserver.Target{Path: files(movie)[0], Owners: []mediaserver.Folder{{Path: "/media/movies", Library: "1/movie"}}})
	want := []mediaserver.Label{{LanguageTag: "en", Display: "English"}, {LanguageTag: "fr", Display: "Français"}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Labels = %+v %v, want the two sidecar streams %+v", got, err, want)
	}
}

func TestLabelsFlagsAndCap(t *testing.T) {
	streams := make([]any, 0, 70)
	for i := range 70 {
		streams = append(streams, map[string]any{
			"id": i, "streamType": 3, "key": "/library/streams/" + string(rune('a'+i%26)),
			"languageTag": "en", "displayTitle": "English", "hearingImpaired": i == 0, "forced": i == 1,
		})
	}
	streams = append(streams, map[string]any{"id": 99, "streamType": 2, "key": "/library/streams/audio", "languageTag": "en"})
	item := row("301", "movie", "/media/movies/Many.mkv")
	item["Media"].([]any)[0].(map[string]any)["Part"].([]any)[0].(map[string]any)["Stream"] = streams
	f := newFakePlex()
	f.addSection("1", plexapi.SectionTypeMovie, "/media/movies")
	f.put("1", item)
	a := inProcess(t, f)
	got, err := a.Labels(t.Context(), mediaserver.Target{Path: "/media/movies/Many.mkv", Owners: []mediaserver.Folder{{Path: "/media/movies", Library: "1/movie"}}})
	if err != nil || len(got) != maxLabels {
		t.Fatalf("Labels = %d labels %v, want the first %d", len(got), err, maxLabels)
	}
	if got[0].Flags != (language.Flags{HI: true}) || got[1].Flags != (language.Flags{Forced: true}) || got[2].Flags != (language.Flags{}) {
		t.Errorf("flags %+v %+v %+v, want HI, Forced, none", got[0].Flags, got[1].Flags, got[2].Flags)
	}
}
