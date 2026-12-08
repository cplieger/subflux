package moviesubtitles_test

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"sync"
	"testing"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/moviesubtitles"
	"github.com/cplieger/subflux/internal/provider/providertest"
)

const host = "www.moviesubtitles.org"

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
	return providertest.Build(t, moviesubtitles.NewEntry(), "")
}

func failure(t *testing.T, err error) *provider.Failure {
	t.Helper()
	f, ok := errors.AsType[*provider.Failure](err)
	if !ok {
		t.Fatalf("%v, want a *provider.Failure", err)
	}
	return f
}

// film is a query for the film title of year.
func film(title string, year int, langs ...string) provider.Query {
	return provider.Query{Kind: media.Movie, Titles: []string{title}, Year: year, Langs: tags(langs...)}
}

// inception is the recorded known-positive search.
func inception(langs ...string) provider.Query { return film("Inception", 2010, langs...) }

// route is one answer: a testdata file, else body, its status (0 for 200)
// and its Location.
type route struct {
	file, body, location string
	status               int
}

// request is what the site saw of one request: a search's q and raw body.
type request struct {
	method, path, uri, host, contentType, q, body string
}

// site answers a GET by its path and a POST to /search.php by its q, each
// with its route, any other with 404, and records every request.
type site struct {
	routes   map[string]route
	searches map[string]route
	reqs     []request
	mu       sync.Mutex
}

func (s *site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rq := request{method: r.Method, path: r.URL.Path, uri: r.RequestURI, host: r.Host, contentType: r.Header.Get("Content-Type")}
	rt, ok := s.routes[r.URL.Path]
	if r.Method == http.MethodPost {
		b, _ := io.ReadAll(r.Body)
		v, _ := url.ParseQuery(string(b))
		rq.body, rq.q = string(b), v.Get("q")
		rt, ok = s.searches[rq.q]
		ok = ok && r.URL.Path == "/search.php"
	}
	s.mu.Lock()
	s.reqs = append(s.reqs, rq)
	s.mu.Unlock()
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

func (s *site) seen() []request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.reqs)
}

// paths is each request's path, robots.txt's included.
func (s *site) paths() []string {
	var out []string
	for _, r := range s.seen() {
		out = append(out, r.path)
	}
	return out
}

// asked is each request's path, a search's as "q=<q>", robots.txt's left
// out.
func (s *site) asked() []string {
	var out []string
	for _, r := range s.seen() {
		switch {
		case r.path == "/robots.txt":
		case r.method == http.MethodPost:
			out = append(out, "q="+r.q)
		default:
			out = append(out, r.path)
		}
	}
	return out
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
	inceptionZip = "/files/Inception_2010.en.zip"
	twoPartZip   = "/files/Inception_2010.DVDRip.ARROW.en.zip"
)

// recorded serves the capture's answers (testdata/README.md).
func recorded() *site {
	return &site{
		routes: map[string]route{
			"/robots.txt":             {file: "robots.txt"},
			"/movie-5012.html":        {file: "movie-5012.html"},
			"/movie-4927.html":        {file: "movie-4927.html"},
			"/movie-99999999.html":    {file: "movie-99999999.html", status: http.StatusNotFound},
			"/download-89836.html":    {location: inceptionZip, status: http.StatusFound},
			inceptionZip:              {file: "download-89836.zip"},
			"/download-61073.html":    {location: twoPartZip, status: http.StatusFound},
			twoPartZip:                {file: "download-61073.zip"},
			"/download-99999999.html": {status: http.StatusNotFound},
		},
		searches: map[string]route{
			"Inception 2010":              {file: "search-inception-2010.html"},
			"Amélie 2001":                 {file: "search-amelie-2001.html"},
			"Amélie":                      {file: "search-amelie.html"},
			"Qwzxv Nonexistent Film 2001": {file: "search-nohit.html"},
			"Qwzxvbnm":                    {file: "search-none.html"},
		},
	}
}
