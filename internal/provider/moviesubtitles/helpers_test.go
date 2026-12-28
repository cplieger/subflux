package moviesubtitles_test

import (
	"cmp"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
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
	return providertest.Build(t, moviesubtitles.NewEntry(), provider.Account{})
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

// route is one answer: a testdata file, else body, the recorded headers
// file whose status and headers it carries, and a written status (0 for the
// headers', else 200) and Location over them.
type route struct {
	file, body, headers, location string
	status                        int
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
	if rt.headers != "" {
		rt.status = cmp.Or(rt.status, replay(w.Header(), rt.headers))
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

// replay sets the headers a testdata .headers file recorded, all but the
// framing ones the test server writes itself, and returns its status, the
// "HTTP <status>" first line; a "#" line is a note.
func replay(h http.Header, name string) int {
	lines := strings.Split(strings.TrimSpace(string(recording(name))), "\n")
	status, err := strconv.Atoi(strings.TrimPrefix(lines[0], "HTTP "))
	if err != nil {
		panic(name + ": " + lines[0])
	}
	for _, l := range lines[1:] {
		k, v, ok := strings.Cut(l, ": ")
		switch {
		case strings.HasPrefix(l, "#"):
		case !ok:
			panic(name + ": " + l)
		case k != "Date" && k != "Content-Length" && k != "Transfer-Encoding" && k != "Connection":
			h.Add(k, v)
		}
	}
	return status
}

func recording(name string) []byte {
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		panic(err)
	}
	return b
}

// The recorded downloads' file paths, the Locations of their .headers.
const (
	inceptionZip = "/files/Inception_2010.en.zip"
	twoPartZip   = "/files/Inception_2010.DVDRip.ARROW.en.zip"
)

// recorded serves the capture's answers (testdata/README.md).
func recorded() *site {
	search := func(file string) route { return route{file: file, headers: "search.headers"} }
	return &site{
		routes: map[string]route{
			"/robots.txt":             {file: "robots.txt"},
			"/movie-5012.html":        {file: "movie-5012.html"},
			"/movie-4927.html":        {file: "movie-4927.html"},
			"/movie-99999999.html":    {file: "movie-99999999.html", headers: "movie-99999999.headers"},
			"/download-89836.html":    {headers: "download-89836.headers"},
			inceptionZip:              {file: "download-89836.zip"},
			"/download-61073.html":    {headers: "download-61073.headers"},
			twoPartZip:                {file: "download-61073.zip"},
			"/download-99999999.html": {headers: "download-99999999.headers"},
		},
		searches: map[string]route{
			"Inception 2010":              search("search-inception-2010.html"),
			"Amélie 2001":                 search("search-amelie-2001.html"),
			"Amélie":                      search("search-amelie.html"),
			"Qwzxv Nonexistent Film 2001": search("search-nohit.html"),
			"Qwzxvbnm":                    search("search-none.html"),
		},
	}
}
