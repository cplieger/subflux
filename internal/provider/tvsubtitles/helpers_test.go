package tvsubtitles_test

import (
	"errors"
	"net/http"
	"os"
	"slices"
	"sync"
	"testing"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/providertest"
	"github.com/cplieger/subflux/internal/provider/tvsubtitles"
)

const host = "www.tvsubtitles.net"

func tags(ss ...string) []language.Tag {
	var out []language.Tag
	for _, s := range ss {
		tg, ok := language.Parse(s)
		if !ok {
			panic("tag " + s)
		}
		out = append(out, tg)
	}
	return out
}

func adapter(t *testing.T) provider.Adapter {
	return providertest.Build(t, tvsubtitles.NewEntry(), provider.Account{})
}

func failure(t *testing.T, err error) *provider.Failure {
	t.Helper()
	f, ok := errors.AsType[*provider.Failure](err)
	if !ok {
		t.Fatalf("%v, want a *provider.Failure", err)
	}
	return f
}

// episode is a query for show's TVDB-aired SsEe titled title.
func episode(show string, year, s, e int, title string, langs ...string) provider.Query {
	return provider.Query{
		Kind: media.Episode, Titles: []string{show}, Year: year, EpisodeTitle: title,
		Numbering: media.Numbering{Scheme: media.TVDB, Season: s, Episode: e}, Langs: tags(langs...),
	}
}

// breakingBad is the recorded known-positive search, S01E01 "Pilot".
func breakingBad(langs ...string) provider.Query {
	return episode("Breaking Bad", 2008, 1, 1, "Pilot", langs...)
}

// firefly is S01En of the recorded Firefly season, TVDB-aired.
func firefly(n int, title string) provider.Query {
	return episode("Firefly", 2002, 1, n, title, "en")
}

// route is one answer: a testdata file, else body, its status (0 for 200)
// and its Location.
type route struct {
	file, body, location string
	status               int
}

// site answers each request by its path with its route, any other with
// 404, and records every request.
type site struct {
	routes map[string]route
	reqs   []*http.Request
	mu     sync.Mutex
}

func (s *site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.reqs = append(s.reqs, r)
	s.mu.Unlock()
	rt, ok := s.routes[r.URL.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	b := []byte(rt.body)
	if rt.file != "" {
		b = recording(rt.file)
	}
	if rt.location != "" {
		w.Header().Set("Location", rt.location)
	}
	if rt.status != 0 {
		w.WriteHeader(rt.status)
	}
	_, _ = w.Write(b)
}

func (s *site) seen() []*http.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.reqs)
}

// paths is each request's path, robots.txt's included.
func (s *site) paths() []string {
	var out []string
	for _, r := range s.seen() {
		out = append(out, r.URL.Path)
	}
	return out
}

// asked is each request's path, robots.txt's left out.
func (s *site) asked() []string {
	return slices.DeleteFunc(s.paths(), func(p string) bool { return p == "/robots.txt" })
}

func recording(name string) []byte {
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		panic(err)
	}
	return b
}

// The recorded downloads' file paths.
const (
	breakingBadZip = "/files/Breaking Bad_1x01_DVDRip.ORPHEUS.en.zip"
	fireflyZip     = "/files/Firefly_1x14_en.zip"
)

// recorded serves the capture's answers (testdata/README.md).
func recorded() *site {
	rs := map[string]route{
		"/robots.txt":             {file: "robots-404.html", status: http.StatusNotFound},
		"/download-99999999.html": {location: "/subtitle-99999999.html", status: http.StatusFound},
		breakingBadZip:            {file: "download-12100.zip"},
		fireflyZip:                {file: "download-6102.zip"},
	}
	for _, f := range []string{
		"tvshows.html", "tvshow-133-1.html", "tvshow-84-1.html", "tvshow-84-2.html", "tvshow-437-1.html",
		"episode-8080.html", "episode-5332.html", "episode-5333.html", "episode-5334.html", "episode-5335.html",
		"episode-99999999.html", "download-12100.html", "download-6102.html",
	} {
		rs["/"+f] = route{file: f}
	}
	return &site{routes: rs}
}
