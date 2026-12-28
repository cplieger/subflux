package moviesubtitles_test

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"mime"
	"net"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/archive"
	"github.com/cplieger/subflux/internal/provider/internal/dialhook"
	"github.com/cplieger/subflux/internal/provider/moviesubtitles"
	"github.com/cplieger/subflux/internal/provider/providertest"
	"github.com/cplieger/subflux/internal/rank"
)

// TestMovieSubtitlesIsException: MovieSubtitles.org is a named exception for
// films, sending subflux's own agent and needing no account; its first
// search reads robots.txt, a path that file disallows is refused unsent, a
// 403, 429 or 503 pauses every op an hour with the one request sent, and a
// call's fifth request is refused.
func TestMovieSubtitlesIsException(t *testing.T) {
	e := moviesubtitles.NewEntry()
	if !e.Exception || e.UserAgent != "" {
		t.Errorf("Exception %t, UserAgent %q; want an exception with subflux's agent", e.Exception, e.UserAgent)
	}
	if !slices.Equal(e.Kinds, []media.Kind{media.Movie}) || e.Schemes != nil {
		t.Errorf("Kinds %v, Schemes %v; want films only and no scheme", e.Kinds, e.Schemes)
	}
	if !slices.Equal(e.Hosts, []string{host}) {
		t.Errorf("Hosts %v, want %s alone", e.Hosts, host)
	}
	if len(e.Schema.Fields) != 0 {
		t.Errorf("settings %v, want none", e.Schema.Fields)
	}
	t.Run("robots first", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			ctx := providertest.Serve(t, t.Context(), s, host)
			if _, err := adapter(t).Search(ctx, inception("en")); err != nil {
				t.Fatalf("search: %v", err)
			}
			want := []string{"/robots.txt", "/search.php", "/movie-5012.html"}
			if got := s.paths(); !slices.Equal(got, want) {
				t.Errorf("asked %q, want %q", got, want)
			}
		})
	})
	t.Run("disallowed", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			s.routes["/robots.txt"] = route{body: "User-agent: *\nDisallow: /movie-\nDisallow: /download-\n"}
			ctx := providertest.Serve(t, t.Context(), s, host)
			a := adapter(t)
			_, err := a.Search(ctx, inception("en"))
			if f := failure(t, err); f.Kind != provider.Permanent {
				t.Errorf("disallowed film page: %v, want Permanent", f)
			}
			_, err = a.Fetch(ctx, provider.NewRef("89836"))
			if f := failure(t, err); f.Kind != provider.Permanent {
				t.Errorf("disallowed download page: %v, want Permanent", f)
			}
			if got, want := s.asked(), []string{"q=Inception 2010"}; !slices.Equal(got, want) {
				t.Errorf("asked %q, want %q and nothing disallowed", got, want)
			}
		})
	})
	calls := []struct {
		name string
		call func(context.Context, provider.Adapter) error
	}{
		{"search", func(ctx context.Context, a provider.Adapter) error {
			_, err := a.Search(ctx, inception("en"))
			return err
		}},
		{"fetch", func(ctx context.Context, a provider.Adapter) error {
			_, err := a.Fetch(ctx, provider.NewRef("89836"))
			return err
		}},
	}
	for _, status := range []int{http.StatusForbidden, http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		for _, c := range calls {
			t.Run(c.name+" "+http.StatusText(status), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					s := recorded()
					s.searches["Inception 2010"] = route{file: "search-inception-2010.html", headers: "search.headers", status: status}
					s.routes["/download-89836.html"] = route{file: "movie-99999999.html", headers: "movie-99999999.headers", status: status}
					ctx := providertest.Serve(t, t.Context(), s, host)
					f := failure(t, c.call(ctx, adapter(t)))
					if f.Kind != provider.RateLimited || f.RetryAfter < time.Hour || !f.Whole {
						t.Errorf("%d: %v for %v (whole %t), want RateLimited for at least an hour over every op", status, f, f.RetryAfter, f.Whole)
					}
					if p := s.asked(); len(p) != 1 {
						t.Errorf("asked %q, want the one request", p)
					}
				})
			})
		}
	}
	t.Run("fifth request", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			s.routes["/download-89836.html"] = route{location: "/hop-1", status: http.StatusFound}
			s.routes["/hop-1"] = route{location: "/hop-2", status: http.StatusFound}
			s.routes["/hop-2"] = route{location: "/hop-3", status: http.StatusFound}
			s.routes["/hop-3"] = route{file: "download-89836.zip"}
			ctx := providertest.Serve(t, t.Context(), s, host)
			_, err := adapter(t).Fetch(ctx, provider.NewRef("89836"))
			if f := failure(t, err); f.Kind != provider.Permanent {
				t.Errorf("fifth request: %v, want Permanent", f)
			}
			if got, want := s.paths(), []string{"/robots.txt", "/download-89836.html", "/hop-1", "/hop-2"}; !slices.Equal(got, want) {
				t.Errorf("asked %q, want %q and no fifth", got, want)
			}
		})
	})
}

// inceptionEnglish are movie-5012.html's English blocks of one part, in
// page order: its 20 English blocks less 61073 and 61354, which have two.
var inceptionEnglish = []string{
	"89836", "59143", "131231", "131230", "109037", "98455", "62385", "61747", "61530", "61529",
	"61527", "61314", "61315", "61451", "61452", "61525", "61526", "61528",
}

// TestMovieSubtitlesSearch runs the provider's search over the recorded
// searches and film pages (testdata/README.md).
func TestMovieSubtitlesSearch(t *testing.T) {
	t.Run("skips", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			ctx := providertest.Serve(t, t.Context(), s, host)
			a := adapter(t)
			noTitle := inception("en")
			noTitle.Titles = nil
			blankTitle := inception("en")
			blankTitle.Titles = []string{" "}
			for name, q := range map[string]provider.Query{
				"no title":    noTitle,
				"blank title": blankTitle,
				"no year":     film("Inception", 0, "en"),
			} {
				_, err := a.Search(ctx, q)
				if _, ok := errors.AsType[*provider.Skipped](err); !ok {
					t.Errorf("%s: %v, want *provider.Skipped", name, err)
				}
			}
			if p := s.paths(); len(p) != 0 {
				t.Errorf("asked %q, want nothing", p)
			}
		})
	})
	t.Run("the search form", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			ctx := providertest.Serve(t, t.Context(), s, host)
			if _, err := adapter(t).Search(ctx, film("Amélie", 2001, "en")); err != nil {
				t.Fatalf("search: %v", err)
			}
			var post request
			for _, r := range s.seen() {
				if r.method == http.MethodPost {
					post = r
					break
				}
			}
			mt, _, err := mime.ParseMediaType(post.contentType)
			if post.uri != "/search.php" || err != nil || mt != "application/x-www-form-urlencoded" || post.body != "q=Am%C3%A9lie+2001" {
				t.Errorf("POST %s, Content-Type %q, body %q; want /search.php, a form, q=Am%%C3%%A9lie+2001", post.uri, post.contentType, post.body)
			}
		})
	})
	for _, c := range []struct {
		name  string
		q     provider.Query
		asked []string
		title string
		year  int
	}{
		{"the year search finds the film", inception("en"), []string{"q=Inception 2010", "/movie-5012.html"}, "Inception", 2010},
		{"a folded title", film("Amélie", 2001, "en"), []string{"q=Amélie 2001", "/movie-4927.html"}, "Amélie", 2001},
		{"a later query title", provider.Query{Kind: media.Movie, Titles: []string{"Die fabelhafte Welt der Amélie", "Amélie"}, Year: 2001, Langs: tags("en")}, []string{"q=Die fabelhafte Welt der Amélie 2001", "/movie-4927.html"}, "Amélie", 2001},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := recorded()
				// A test construction: the recorded answer naming Amelie (2001),
				// served for a first title the site would also have matched by
				// its words.
				s.searches["Die fabelhafte Welt der Amélie 2001"] = route{file: "search-amelie-2001.html", headers: "search.headers"}
				ctx := providertest.Serve(t, t.Context(), s, host)
				got, err := adapter(t).Search(ctx, c.q)
				if err != nil || len(got) == 0 {
					t.Fatalf("search: %d candidates, %v", len(got), err)
				}
				if !slices.Equal(s.asked(), c.asked) {
					t.Errorf("asked %q, want %q", s.asked(), c.asked)
				}
				for _, g := range got {
					if g.Title != c.title || g.Year != c.year || g.MatchedBy != rank.Title || g.Covers != nil {
						t.Errorf("%s: Title %q, Year %d, MatchedBy %v, Covers %v; want %q, %d by title with no Covers", g.Ref.Token(), g.Title, g.Year, g.MatchedBy, g.Covers, c.title, c.year)
					}
				}
			})
		})
	}
	t.Run("the title search follows a year search with no match", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			// A test construction: the site finds Amelie (2001) on the first
			// search, so the recorded answer whose hits all name other films
			// stands in for it.
			s.searches["Amélie 2001"] = route{file: "search-nohit.html", headers: "search.headers"}
			ctx := providertest.Serve(t, t.Context(), s, host)
			got, err := adapter(t).Search(ctx, film("Amélie", 2001, "en"))
			if err != nil || len(got) != 4 {
				t.Fatalf("search: %d candidates, %v; want movie-4927.html's 4 English blocks", len(got), err)
			}
			if want := []string{"q=Amélie 2001", "q=Amélie", "/movie-4927.html"}; !slices.Equal(s.asked(), want) {
				t.Errorf("asked %q, want %q", s.asked(), want)
			}
			if p := s.paths(); len(p) != 4 {
				t.Errorf("%d requests on the wire, want 4 with a cold robots.txt", len(p))
			}
		})
	})
	t.Run("an other title", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			// A test construction: the recorded answer naming Amelie (2001) by
			// both titles.
			s.searches["Le fabuleux destin d'Amélie Poulain 2001"] = route{file: "search-amelie-2001.html", headers: "search.headers"}
			ctx := providertest.Serve(t, t.Context(), s, host)
			got, err := adapter(t).Search(ctx, film("Le fabuleux destin d'Amélie Poulain", 2001, "en"))
			if err != nil || len(got) == 0 {
				t.Fatalf("search: %d candidates, %v", len(got), err)
			}
			for _, g := range got {
				if g.Title != "Le fabuleux destin d'Amélie Poulain" {
					t.Errorf("%s: Title %q, want the other title that matched", g.Ref.Token(), g.Title)
				}
			}
		})
	})
	for _, c := range []struct {
		name  string
		q     provider.Query
		asked []string
	}{
		// 2010 (1984) is a hit for the words of "2010 2010" but not its year.
		{"a title of another year", film("2010", 2010, "en"), []string{"q=2010 2010", "q=2010"}},
		{"no hit matches", film("Qwzxv Nonexistent Film", 2001, "en"), []string{"q=Qwzxv Nonexistent Film 2001", "q=Qwzxv Nonexistent Film"}},
		{"no hit", film("Qwzxvbnm", 2001, "en"), []string{"q=Qwzxvbnm 2001", "q=Qwzxvbnm"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := recorded()
				// Test constructions: recorded answers served for queries the
				// capture did not send.
				for q, file := range map[string]string{
					"2010 2010": "search-inception-2010.html", "2010": "search-inception-2010.html",
					"Qwzxv Nonexistent Film": "search-nohit.html", "Qwzxvbnm 2001": "search-none.html",
				} {
					s.searches[q] = route{file: file, headers: "search.headers"}
				}
				ctx := providertest.Serve(t, t.Context(), s, host)
				got, err := adapter(t).Search(ctx, c.q)
				if err != nil || len(got) != 0 {
					t.Errorf("search: %d candidates, %v; want none", len(got), err)
				}
				if !slices.Equal(s.asked(), c.asked) {
					t.Errorf("asked %q, want %q", s.asked(), c.asked)
				}
			})
		})
	}
	// Test constructions: the recorded answer listing "Happy Film, The
	// (2016)", movie 19248, and "Jag är nyfiken - en film i blått (I Am
	// Curious (Blue)) (1968)", movie 10551, neither page recorded.
	for _, c := range []struct {
		name string
		q    provider.Query
		page string
	}{
		{"a trailing article", film("The Happy Film", 2016, "en"), "/movie-19248.html"},
		{"an other title in parentheses", film("I Am Curious (Blue)", 1968, "en"), "/movie-10551.html"},
		{"a title before an other title in parentheses", film("Jag är nyfiken - en film i blått", 1968, "en"), "/movie-10551.html"},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := recorded()
				text := c.q.Titles[0] + " " + strconv.Itoa(c.q.Year)
				s.searches[text] = route{file: "search-nohit.html", headers: "search.headers"}
				ctx := providertest.Serve(t, t.Context(), s, host)
				if _, err := adapter(t).Search(ctx, c.q); err != nil {
					t.Fatalf("search: %v", err)
				}
				if got, want := s.asked(), []string{"q=" + text, c.page}; !slices.Equal(got, want) {
					t.Errorf("asked %q, want %q", got, want)
				}
			})
		})
	}
	t.Run("two hits of the title and year", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			// The recorded answer lists One Piece Film Z (2012) twice, as
			// movies 15787 and 10323.
			s.searches["One Piece Film Z 2012"] = route{file: "search-nohit.html", headers: "search.headers"}
			ctx := providertest.Serve(t, t.Context(), s, host)
			got, err := adapter(t).Search(ctx, film("One Piece Film Z", 2012, "en"))
			if err != nil || len(got) != 0 {
				t.Errorf("search: %d candidates, %v; want none", len(got), err)
			}
			if got, want := s.asked(), []string{"q=One Piece Film Z 2012"}; !slices.Equal(got, want) {
				t.Errorf("asked %q, want %q and no film page", got, want)
			}
		})
	})
	t.Run("a search page that is not found", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			s.searches["Inception 2010"] = s.routes["/movie-99999999.html"]
			s.searches["Inception"] = s.routes["/movie-99999999.html"]
			ctx := providertest.Serve(t, t.Context(), s, host)
			got, err := adapter(t).Search(ctx, inception("en"))
			if err != nil || len(got) != 0 {
				t.Errorf("search: %d candidates, %v; want none", len(got), err)
			}
		})
	})
	t.Run("a film page that is not found", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			s.routes["/movie-5012.html"] = s.routes["/movie-99999999.html"]
			ctx := providertest.Serve(t, t.Context(), s, host)
			got, err := adapter(t).Search(ctx, inception("en"))
			if err != nil || len(got) != 0 {
				t.Errorf("search: %d candidates, %v; want none", len(got), err)
			}
		})
	})
	challenge := route{body: "<!DOCTYPE html><html><title>Just a moment...</title></html>"}
	for name, c := range map[string]struct {
		search, film route
		asked        []string
	}{
		"a search answer that is no results page": {
			search: route{body: challenge.body, headers: "search.headers"},
			asked:  []string{"q=Inception 2010"},
		},
		"a film page of another film": {
			search: route{file: "search-inception-2010.html", headers: "search.headers"}, film: route{file: "movie-4927.html"},
			asked: []string{"q=Inception 2010", "/movie-5012.html"},
		},
		"a film page that is no film page": {
			search: route{file: "search-inception-2010.html", headers: "search.headers"}, film: challenge,
			asked: []string{"q=Inception 2010", "/movie-5012.html"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := recorded()
				s.searches["Inception 2010"] = c.search
				if c.film != (route{}) {
					s.routes["/movie-5012.html"] = c.film
				}
				ctx := providertest.Serve(t, t.Context(), s, host)
				got, err := adapter(t).Search(ctx, inception("en"))
				if f := failure(t, err); f.Kind != provider.Permanent || len(got) != 0 {
					t.Errorf("%d candidates, %v; want Permanent and none", len(got), f)
				}
				if !slices.Equal(s.asked(), c.asked) {
					t.Errorf("asked %q, want %q", s.asked(), c.asked)
				}
			})
		})
	}
	t.Run("a server error", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			s.searches["Inception 2010"] = route{file: "search-inception-2010.html", headers: "search.headers", status: http.StatusInternalServerError}
			ctx := providertest.Serve(t, t.Context(), s, host)
			_, err := adapter(t).Search(ctx, inception("en"))
			if f := failure(t, err); f.Kind != provider.Transient || f.Whole {
				t.Errorf("500: %v (whole %t), want Transient on the one op", f, f.Whole)
			}
			if got, want := s.asked(), []string{"q=Inception 2010"}; !slices.Equal(got, want) {
				t.Errorf("asked %q, want %q: a POST is sent once", got, want)
			}
		})
	})
	t.Run("blocks in the asked languages", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := providertest.Serve(t, t.Context(), recorded(), host)
			a := adapter(t)
			got, err := a.Search(ctx, inception("en"))
			if err != nil {
				t.Fatalf("search: %v", err)
			}
			var refs []string
			for _, c := range got {
				refs = append(refs, c.Ref.Token())
				if c.Lang != tags("en")[0] {
					t.Errorf("%s: %v, want en", c.Ref.Token(), c.Lang)
				}
			}
			if !slices.Equal(refs, inceptionEnglish) {
				t.Fatalf("refs %q, want the English blocks of one part %q", refs, inceptionEnglish)
			}
			for i, want := range map[int]string{0: "Inception", 1: "TS.IMAGiNE", 12: "DVDRip.MAXSPEED"} {
				if got[i].Release != want {
					t.Errorf("%s: Release %q, want %q", refs[i], got[i].Release, want)
				}
			}
			got, err = a.Search(ctx, inception("pt-BR", "uk"))
			if err != nil {
				t.Fatalf("search pt-BR and uk: %v", err)
			}
			refs = nil
			for _, c := range got {
				refs = append(refs, c.Ref.Token())
				if c.Lang != tags("pt-BR")[0] {
					t.Errorf("%s: %v, want pt-BR", c.Ref.Token(), c.Lang)
				}
			}
			if want := []string{"71188", "59639"}; !slices.Equal(refs, want) {
				t.Errorf("refs %q, want the two Brazilian Portuguese blocks %q", refs, want)
			}
		})
	})
	t.Run("a block of an unknown label", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			page := bytes.Replace(recording("movie-5012.html"), []byte(`title="Download english subtitles"`), []byte(`title="Download klingon subtitles"`), 1)
			s.routes["/movie-5012.html"] = route{body: string(page)}
			ctx := providertest.Serve(t, t.Context(), s, host)
			got, err := adapter(t).Search(ctx, inception(allTags...))
			if err != nil || len(got) != 50 || slices.ContainsFunc(got, func(c provider.Candidate) bool { return c.Ref.Token() == "89836" }) {
				t.Errorf("search: %d candidates, %v; want the 51 blocks of one part but 89836", len(got), err)
			}
		})
	})
}

// TestMovieSubtitlesFetch: a download page's 302 names a ZIP on the site,
// followed there; a redirect elsewhere, an HTML body or an empty one fails.
func TestMovieSubtitlesFetch(t *testing.T) {
	t.Run("not an id", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			ctx := providertest.Serve(t, t.Context(), s, host)
			a := adapter(t)
			for _, tok := range []string{"", "abc", "12a", "../1", "1/2", "-1", "1234567890", "https://" + host + "/x"} {
				_, err := a.Fetch(ctx, provider.NewRef(tok))
				if f := failure(t, err); f.Kind != provider.Permanent {
					t.Errorf("fetch %q: %v, want Permanent", tok, f)
				}
			}
			if p := s.paths(); len(p) != 0 {
				t.Errorf("asked %q, want nothing", p)
			}
		})
	})
	for _, c := range []struct {
		ref, file, zip string
		members        []string
	}{
		{"89836", inceptionZip, "download-89836.zip", []string{"Inception (2010).en.srt"}},
		// A block of 2 parts, which search drops: one member per disc.
		{"61073", twoPartZip, "download-61073.zip", []string{"Inception.DVDRip.ARROW.part1.en.srt", "Inception.DVDRip.ARROW.part2.en.srt"}},
	} {
		t.Run("recorded "+c.ref, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := recorded()
				ctx := providertest.Serve(t, t.Context(), s, host)
				b, err := adapter(t).Fetch(ctx, provider.NewRef(c.ref))
				if err != nil {
					t.Fatalf("fetch: %v", err)
				}
				if !bytes.Equal(b, recording(c.zip)) {
					t.Errorf("fetch: %d bytes, want the recorded ZIP", len(b))
				}
				reqs := s.seen()
				if r := reqs[len(reqs)-1]; r.uri != c.file || r.host != host {
					t.Errorf("fetch asked %s on %s, want %s on %s", r.uri, r.host, c.file, host)
				}
				var listed []string
				sub, err := archive.Extract(t.Context(), b, func(names []string) (int, error) { listed = names; return 0, nil })
				if err != nil || len(sub) == 0 || !slices.Equal(listed, c.members) {
					t.Errorf("the ZIP offers %q (%d bytes, %v), want %q", listed, len(sub), err, c.members)
				}
			})
		})
	}
	// Each is refused before a dial: another host by the host pin, which
	// names itself, plain HTTP by the redirect policy first.
	const elsewhere = "elsewhere.example"
	for name, c := range map[string]struct{ location, msg string }{
		"a redirect to another host":   {"https://" + elsewhere + inceptionZip, "the request's host is not one of the provider's hosts"},
		"a protocol-relative redirect": {"//" + elsewhere + inceptionZip, "the request's host is not one of the provider's hosts"},
		"a redirect to plain HTTP":     {"http://" + host + inceptionZip, "the address is refused (a disallowed scheme)"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var mu sync.Mutex
				var dialed []string
				ctx := dialhook.With(t.Context(), func(_ context.Context, _, addr string) (net.Conn, error) {
					mu.Lock()
					defer mu.Unlock()
					dialed = append(dialed, addr)
					return nil, errors.New("no such server")
				})
				s := recorded()
				s.routes["/download-89836.html"] = route{location: c.location, status: http.StatusFound}
				ctx = providertest.Serve(t, ctx, s, host)
				_, err := adapter(t).Fetch(ctx, provider.NewRef("89836"))
				if f := failure(t, err); f.Msg.String() != c.msg {
					t.Errorf("%v, want %q", f, c.msg)
				}
				mu.Lock()
				defer mu.Unlock()
				if len(dialed) != 0 {
					t.Errorf("dialed %q, want nothing", dialed)
				}
			})
		})
	}
	for name, rt := range map[string]route{
		"HTML where the file is expected": {file: "movie-5012.html"},
		"an empty body":                   {},
		"a plain-text error":              {body: "File not found.\n"},
		"a bare subtitle":                 {body: "1\n00:00:01,000 --> 00:00:02,000\nHello\n"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := recorded()
				s.routes[inceptionZip] = rt
				ctx := providertest.Serve(t, t.Context(), s, host)
				_, err := adapter(t).Fetch(ctx, provider.NewRef("89836"))
				if f := failure(t, err); f.Kind != provider.Permanent {
					t.Errorf("%v, want Permanent", f)
				}
			})
		})
	}
	t.Run("an id the site lacks", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := providertest.Serve(t, t.Context(), recorded(), host)
			_, err := adapter(t).Fetch(ctx, provider.NewRef("99999999"))
			if f := failure(t, err); f.Kind != provider.NotFound {
				t.Errorf("%v, want NotFound", f)
			}
		})
	})
}

// TestProviderMaps: the map holds the site's 13 labels (5.3), and every
// block of movie-5012.html of one part carries a mapped one.
func TestProviderMaps(t *testing.T) {
	m := moviesubtitles.NewEntry().Languages
	want := map[string]string{
		"arabic": "ar", "english": "en", "french": "fr", "german": "de", "greek": "el", "hungarian": "hu",
		"italian": "it", "polish": "pl", "portugese(br)": "pt-BR", "russian": "ru", "spanish": "es", //nolint:misspell // the site's spelling
		"turkish": "tr", "ukrainian": "uk",
	}
	for label, tag := range want {
		if got, ok := m.Tag(label); !ok || got != tags(tag)[0] {
			t.Errorf("label %s: %v (%t), want %s", label, got, ok, tag)
		}
	}
	if n := len(m.Tags()); n != len(want) {
		t.Errorf("%d tags, want %d", n, len(want))
	}
	// Counted by hand from each page's blocks of one part.
	for _, c := range []struct {
		q    provider.Query
		want map[string]int
	}{
		{inception(allTags...), map[string]int{
			"en": 18, "es": 1, "fr": 6, "de": 1, "pt-BR": 2, "ru": 3, "it": 1, "el": 12, "ar": 4, "hu": 1, "pl": 1, "tr": 1,
		}},
		{film("Amélie", 2001, allTags...), map[string]int{"en": 4, "pt-BR": 1, "ru": 1}},
	} {
		synctest.Test(t, func(t *testing.T) {
			ctx := providertest.Serve(t, t.Context(), recorded(), host)
			got, err := adapter(t).Search(ctx, c.q)
			if err != nil {
				t.Fatalf("search %s: %v", c.q.Titles[0], err)
			}
			n := map[string]int{}
			for _, g := range got {
				n[g.Lang.String()]++
			}
			if !maps.Equal(n, c.want) {
				t.Errorf("%s: blocks by tag %v, want %v", c.q.Titles[0], n, c.want)
			}
		})
	}
}

// allTags are the tags of the site's 13 labels.
var allTags = []string{"ar", "en", "fr", "de", "el", "hu", "it", "pl", "pt-BR", "ru", "es", "tr", "uk"}
