package tvsubtitles_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/archive"
	"github.com/cplieger/subflux/internal/provider/providertest"
	"github.com/cplieger/subflux/internal/provider/tvsubtitles"
	"github.com/cplieger/subflux/internal/rank"
)

// TestTVsubtitlesIsException: TVsubtitles.net is a named exception for TV
// episodes in TVDB's order, sending subflux's own agent and needing no
// account; its first search reads robots.txt, a path that file disallows is
// refused unsent, a 403, 429 or 503 pauses every op an hour with the one
// request sent, and a call's fifth request is refused.
func TestTVsubtitlesIsException(t *testing.T) {
	e := tvsubtitles.NewEntry()
	if !e.Exception || e.UserAgent != "" {
		t.Errorf("Exception %t, UserAgent %q; want an exception with subflux's agent", e.Exception, e.UserAgent)
	}
	if !slices.Equal(e.Kinds, []media.Kind{media.Episode}) || !slices.Equal(e.Schemes, []media.Scheme{media.TVDB}) {
		t.Errorf("Kinds %v, Schemes %v; want episodes in TVDB's order only", e.Kinds, e.Schemes)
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
			if _, err := adapter(t).Search(ctx, breakingBad("en")); err != nil {
				t.Fatalf("search: %v", err)
			}
			want := []string{"/robots.txt", "/tvshows.html", "/tvshow-133-1.html", "/episode-8080.html"}
			if got := s.paths(); !slices.Equal(got, want) {
				t.Errorf("asked %q, want %q", got, want)
			}
		})
	})
	t.Run("disallowed", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			s.routes["/robots.txt"] = route{body: "User-agent: *\nDisallow: /episode-\nDisallow: /download-\n"}
			ctx := providertest.Serve(t, t.Context(), s, host)
			a := adapter(t)
			_, err := a.Search(ctx, breakingBad("en"))
			if f := failure(t, err); f.Kind != provider.Permanent {
				t.Errorf("disallowed episode page: %v, want Permanent", f)
			}
			_, err = a.Fetch(ctx, provider.NewRef("12100"))
			if f := failure(t, err); f.Kind != provider.Permanent {
				t.Errorf("disallowed download page: %v, want Permanent", f)
			}
			if got, want := s.asked(), []string{"/tvshows.html", "/tvshow-133-1.html"}; !slices.Equal(got, want) {
				t.Errorf("asked %q, want %q and nothing disallowed", got, want)
			}
		})
	})
	calls := []struct {
		name string
		call func(context.Context, provider.Adapter) error
	}{
		{"search", func(ctx context.Context, a provider.Adapter) error {
			_, err := a.Search(ctx, breakingBad("en"))
			return err
		}},
		{"fetch", func(ctx context.Context, a provider.Adapter) error {
			_, err := a.Fetch(ctx, provider.NewRef("12100"))
			return err
		}},
	}
	for _, status := range []int{http.StatusForbidden, http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		for _, c := range calls {
			t.Run(c.name+" "+http.StatusText(status), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					s := &site{routes: map[string]route{
						"/robots.txt":          {file: "robots-404.html", status: http.StatusNotFound},
						"/tvshows.html":        {file: "tvshows.html", status: status},
						"/download-12100.html": {file: "download-12100.html", status: status},
					}}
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
			s.routes["/download-12100.html"] = route{location: "/hop-1", status: http.StatusFound}
			s.routes["/hop-1"] = route{location: "/hop-2", status: http.StatusFound}
			s.routes["/hop-2"] = route{location: "/hop-3", status: http.StatusFound}
			s.routes["/hop-3"] = route{file: "download-12100.html"}
			ctx := providertest.Serve(t, t.Context(), s, host)
			_, err := adapter(t).Fetch(ctx, provider.NewRef("12100"))
			if f := failure(t, err); f.Kind != provider.Permanent {
				t.Errorf("fifth request: %v, want Permanent", f)
			}
			if got, want := s.paths(), []string{"/robots.txt", "/download-12100.html", "/hop-1", "/hop-2"}; !slices.Equal(got, want) {
				t.Errorf("asked %q, want %q and no fifth", got, want)
			}
		})
	})
}

// TestTVsubtitlesSearch runs the provider's search over the recorded show
// index, season pages and episode pages (testdata/README.md).
func TestTVsubtitlesSearch(t *testing.T) {
	t.Run("skips", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			ctx := providertest.Serve(t, t.Context(), s, host)
			a := adapter(t)
			noTitle := breakingBad("en")
			noTitle.Titles = nil
			blankTitle := breakingBad("en")
			blankTitle.Titles = []string{" "}
			for name, q := range map[string]provider.Query{
				"season 0":    episode("Breaking Bad", 2008, 0, 1, "", "en"),
				"season -1":   episode("Breaking Bad", 2008, -1, 1, "", "en"),
				"no title":    noTitle,
				"blank title": blankTitle,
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
	t.Run("index cached", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			ctx := providertest.Serve(t, t.Context(), s, host)
			a := adapter(t)
			for i, want := range []int{4, 2} {
				before := len(s.seen())
				if _, err := a.Search(ctx, breakingBad("en")); err != nil {
					t.Fatalf("search %d: %v", i+1, err)
				}
				if n := len(s.seen()) - before; n != want {
					t.Errorf("search %d sent %d requests, want %d", i+1, n, want)
				}
			}
			time.Sleep(6*time.Hour + time.Second)
			before := len(s.seen())
			if _, err := a.Search(ctx, breakingBad("en")); err != nil {
				t.Fatalf("search after 6 hours: %v", err)
			}
			if got, want := s.asked()[before-1:], []string{"/tvshows.html", "/tvshow-133-1.html", "/episode-8080.html"}; !slices.Equal(got, want) {
				t.Errorf("after 6 hours asked %q, want %q", got, want)
			}
		})
	})
	// The two Beauty and the Beast rows' season pages are not recorded, so
	// both serve Belphégor's, whose 1x01 row is episode-19240.html.
	belphegor := []string{"/tvshows.html", "/tvshow-437-1.html", "/episode-19240.html"}
	for _, c := range []struct {
		name  string
		title string
		year  int
		want  []string
	}{
		{"a folded title", "Belphegor", 0, belphegor},
		{"case and punctuation", "BELPHÉGOR!", 0, belphegor},
		{"a near title", "Belphego", 0, []string{"/tvshows.html"}},
		{"a title the index lacks", "No Such Show On The Site", 0, []string{"/tvshows.html"}},
		{"two rows settled by the year", "Beauty and the Beast", 2012, []string{"/tvshows.html", "/tvshow-1196-1.html", "/episode-19240.html"}},
		{"two rows, the other year", "Beauty and the Beast", 1987, []string{"/tvshows.html", "/tvshow-599-1.html", "/episode-19240.html"}},
		{"two rows, neither year", "Beauty and the Beast", 2000, []string{"/tvshows.html"}},
		{"two rows, no year", "Beauty and the Beast", 0, []string{"/tvshows.html"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := recorded()
				s.routes["/tvshow-1196-1.html"] = route{file: "tvshow-437-1.html"}
				s.routes["/tvshow-599-1.html"] = route{file: "tvshow-437-1.html"}
				ctx := providertest.Serve(t, t.Context(), s, host)
				got, err := adapter(t).Search(ctx, episode(c.title, c.year, 1, 1, "", "en"))
				if err != nil || len(got) != 0 {
					t.Errorf("search: %d candidates, %v; want none, the episode page being unrecorded", len(got), err)
				}
				if !slices.Equal(s.asked(), c.want) {
					t.Errorf("asked %q, want %q", s.asked(), c.want)
				}
			})
		})
	}
	t.Run("a season the site lacks", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			ctx := providertest.Serve(t, t.Context(), s, host)
			got, err := adapter(t).Search(ctx, episode("Firefly", 2002, 2, 1, "", "en"))
			if err != nil || len(got) != 0 {
				t.Errorf("search: %d candidates, %v; want none", len(got), err)
			}
			if got, want := s.asked(), []string{"/tvshows.html", "/tvshow-84-2.html"}; !slices.Equal(got, want) {
				t.Errorf("asked %q, want %q", got, want)
			}
		})
	})
	t.Run("an episode the site lacks", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			ctx := providertest.Serve(t, t.Context(), s, host)
			got, err := adapter(t).Search(ctx, firefly(20, "Episode 20"))
			if err != nil || len(got) != 0 {
				t.Errorf("search: %d candidates, %v; want none", len(got), err)
			}
			if got, want := s.asked(), []string{"/tvshows.html", "/tvshow-84-1.html"}; !slices.Equal(got, want) {
				t.Errorf("asked %q, want %q", got, want)
			}
		})
	})
	t.Run("an index with no rows", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			s.routes["/tvshows.html"] = route{file: "episode-99999999.html"}
			ctx := providertest.Serve(t, t.Context(), s, host)
			a := adapter(t)
			for i := range 2 {
				_, err := a.Search(ctx, breakingBad("en"))
				if f := failure(t, err); f.Kind != provider.Permanent {
					t.Errorf("search %d: %v, want Permanent", i+1, f)
				}
			}
			if got, want := s.asked(), []string{"/tvshows.html", "/tvshows.html"}; !slices.Equal(got, want) {
				t.Errorf("asked %q, want the index each time, never kept", got)
			}
		})
	})
	t.Run("an index that is not found", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			s.routes["/tvshows.html"] = route{file: "robots-404.html", status: http.StatusNotFound}
			ctx := providertest.Serve(t, t.Context(), s, host)
			a := adapter(t)
			for i := range 2 {
				_, err := a.Search(ctx, breakingBad("en"))
				if f := failure(t, err); f.Kind != provider.NotFound {
					t.Errorf("search %d: %v, want NotFound", i+1, f)
				}
			}
			if got, want := s.asked(), []string{"/tvshows.html", "/tvshows.html"}; !slices.Equal(got, want) {
				t.Errorf("asked %q, want the index each time, never kept", got)
			}
		})
	})
	t.Run("a server error", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			s.routes["/tvshows.html"] = route{file: "tvshows.html", status: http.StatusInternalServerError}
			ctx := providertest.Serve(t, t.Context(), s, host)
			_, err := adapter(t).Search(ctx, breakingBad("en"))
			if f := failure(t, err); f.Kind != provider.Transient || f.Whole {
				t.Errorf("500: %v (whole %t), want Transient on the one op", f, f.Whole)
			}
		})
	})
	for _, path := range []string{"/tvshow-133-1.html", "/episode-8080.html"} {
		t.Run("a page that is not the site's at "+path, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := recorded()
				ctx := providertest.Serve(t, t.Context(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == path {
						_, _ = w.Write([]byte("<html><title>Access denied</title><body>No access</body></html>"))
						return
					}
					s.ServeHTTP(w, r)
				}), host)
				got, err := adapter(t).Search(ctx, breakingBad("en"))
				if f := failure(t, err); f.Kind != provider.Permanent || len(got) != 0 {
					t.Errorf("%d candidates, %v; want a Permanent failure", len(got), f)
				}
			})
		})
	}
	t.Run("a region-tagged row", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			s.routes["/tvshow-1275-1.html"] = route{file: "tvshow-133-1.html"}
			ctx := providertest.Serve(t, t.Context(), s, host)
			got, err := adapter(t).Search(ctx, episode("Mr Selfridge", 2013, 1, 1, "", "en"))
			if err != nil || len(got) == 0 {
				t.Fatalf("search: %d candidates, %v", len(got), err)
			}
			for _, c := range got {
				if c.Title != "Mr Selfridge" || c.Year != 2013 {
					t.Errorf("%s: Title %q, Year %d; want the queried title and the row's first year", c.Ref.Token(), c.Title, c.Year)
				}
			}
		})
	})
	t.Run("an episode page with no block", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			s.routes["/episode-8080.html"] = route{file: "episode-99999999.html"}
			ctx := providertest.Serve(t, t.Context(), s, host)
			got, err := adapter(t).Search(ctx, breakingBad("en"))
			if err != nil || len(got) != 0 {
				t.Errorf("search: %d candidates, %v; want none", len(got), err)
			}
		})
	})
	t.Run("blocks in the asked languages", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := providertest.Serve(t, t.Context(), recorded(), host)
			a := adapter(t)
			got, err := a.Search(ctx, breakingBad("en"))
			if err != nil {
				t.Fatalf("search: %v", err)
			}
			var refs []string
			for _, c := range got {
				refs = append(refs, c.Ref.Token())
				if c.Lang != tags("en")[0] || c.MatchedBy != rank.Title || c.Title != "Breaking Bad" || c.Year != 2008 {
					t.Errorf("%s: %v, MatchedBy %v, Title %q, Year %d; want en by title under Breaking Bad, 2008", c.Ref.Token(), c.Lang, c.MatchedBy, c.Title, c.Year)
				}
			}
			if want := []string{"12100", "10476", "293386"}; !slices.Equal(refs, want) {
				t.Fatalf("refs %q, want the three English blocks %q", refs, want)
			}
			for i, want := range []string{"Breaking Bad 1x01 (DVDRip.ORPHEUS)", "Breaking Bad 1x01 (DSR.0TV)", "Breaking Bad 1x01 (DVDRip)"} {
				if got[i].Release != want {
					t.Errorf("%s: Release %q, want %q", refs[i], got[i].Release, want)
				}
			}
			got, err = a.Search(ctx, breakingBad("pt-BR", "uk", "el"))
			if err != nil {
				t.Fatalf("search pt-BR, uk and el: %v", err)
			}
			n := map[string]int{}
			for _, c := range got {
				n[c.Lang.String()]++
			}
			if n["pt-BR"] != 1 || n["uk"] != 1 || n["el"] != 4 || len(got) != 6 {
				t.Errorf("languages %v, want the br block as pt-BR, the ua block as uk and the four gr blocks as el", n)
			}
		})
	})
	t.Run("closed", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			ctx := providertest.Serve(t, t.Context(), s, host)
			a := adapter(t)
			if err := a.(provider.Closer).Close(t.Context()); err != nil {
				t.Fatalf("Close: %v", err)
			}
			_, err := a.Search(ctx, breakingBad("en"))
			failure(t, err)
			if p := s.paths(); len(p) != 0 {
				t.Errorf("asked %q after Close, want nothing", p)
			}
		})
	})
	t.Run("Close joins the index fetch", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			ctx = providertest.Serve(t, ctx, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/robots.txt" {
					http.NotFound(w, r)
					return
				}
				<-r.Context().Done()
			}), host)
			a := adapter(t)
			searched := make(chan error, 1)
			go func() {
				_, err := a.Search(ctx, breakingBad("en"))
				searched <- err
			}()
			synctest.Wait()
			if err := a.(provider.Closer).Close(t.Context()); err != nil {
				t.Errorf("Close: %v", err)
			}
			synctest.Wait()
			select {
			case err := <-searched:
				failure(t, err)
			default:
				t.Error("the search still waits on the index fetch after Close returned")
			}
		})
	})
}

// TestTVsubtitlesRowByTitle: on Firefly's recorded season page, whose rows
// 1x12 to 1x15 are Trash, The Message, Heart of Gold and The Message, a TVDB
// episode is read on the one row its title names, placed there, else on its
// number's row, unconfirmed.
func TestTVsubtitlesRowByTitle(t *testing.T) {
	for _, c := range []struct {
		name   string
		q      provider.Query
		page   string
		placed bool
	}{
		{"Heart of Gold on 1x14", firefly(12, "Heart of Gold"), "/episode-5334.html", true},
		{"Trash on 1x12", firefly(13, "Trash"), "/episode-5332.html", true},
		{"a title two rows share", firefly(14, "The Message"), "/episode-5334.html", false},
		{"no episode title", firefly(12, ""), "/episode-5332.html", false},
		{"a title in another language", firefly(12, "Cœur d'or"), "/episode-5332.html", false},
		{"a near title", firefly(12, "Heart"), "/episode-5332.html", false},
		{"a title no row has", firefly(15, "Nothing Like It"), "/episode-5335.html", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := recorded()
				ctx := providertest.Serve(t, t.Context(), s, host)
				got, err := adapter(t).Search(ctx, c.q)
				if err != nil || len(got) == 0 {
					t.Fatalf("search: %d candidates, %v", len(got), err)
				}
				if p := s.asked(); p[len(p)-1] != c.page {
					t.Errorf("read %s, want %s", p[len(p)-1], c.page)
				}
				for _, g := range got {
					if c.placed && (!g.Placed || g.Unconfirmed || !slices.Equal(g.Covers, []media.Numbering{c.q.Numbering})) {
						t.Errorf("%s: Placed %t, Unconfirmed %t, Covers %v; want placed on %v", g.Ref.Token(), g.Placed, g.Unconfirmed, g.Covers, c.q.Numbering)
					}
					if !c.placed && (g.Placed || !g.Unconfirmed || g.Covers != nil) {
						t.Errorf("%s: Placed %t, Unconfirmed %t, Covers %v; want unconfirmed with no Covers", g.Ref.Token(), g.Placed, g.Unconfirmed, g.Covers)
					}
				}
			})
		})
	}
}

// TestTVsubtitlesFetch: a download page's script pieces name a ZIP under
// files/ on the site, fetched escaped; any other path, a page without the
// pieces or a body that is no ZIP is Permanent.
func TestTVsubtitlesFetch(t *testing.T) {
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
	t.Run("recorded", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			ctx := providertest.Serve(t, t.Context(), s, host)
			for _, c := range []struct{ ref, uri, zip, member string }{
				{"12100", "/files/Breaking%20Bad_1x01_DVDRip.ORPHEUS.en.zip", "download-12100.zip", "Breaking Bad - 1x01 - Pilot.DVDRip.ORPHEUS.en.srt"},
				{"6102", "/files/Firefly_1x14_en.zip", "download-6102.zip", "Firefly - 1x14 - Heart of Gold.en.srt"},
			} {
				b, err := adapter(t).Fetch(ctx, provider.NewRef(c.ref))
				if err != nil {
					t.Fatalf("fetch %s: %v", c.ref, err)
				}
				if !bytes.Equal(b, recording(c.zip)) {
					t.Errorf("fetch %s: %d bytes, want the recorded ZIP", c.ref, len(b))
				}
				reqs := s.seen()
				if r := reqs[len(reqs)-1]; r.RequestURI != c.uri || r.Host != host {
					t.Errorf("fetch %s asked %s on %s, want %s on %s", c.ref, r.RequestURI, r.Host, c.uri, host)
				}
				var listed []string
				sub, err := archive.Extract(t.Context(), b, func(names []string) (int, error) { listed = names; return 0, nil })
				if err != nil || len(sub) == 0 || !slices.Equal(listed, []string{c.member}) {
					t.Errorf("fetch %s: the ZIP offers %q (%d bytes, %v), want %q", c.ref, listed, len(sub), err, c.member)
				}
			}
		})
	})
	page := string(recording("download-12100.html"))
	for _, c := range []struct{ name, old, new string }{
		{"outside files/", "'fil'", "'dl/fil'"},
		{"a parent step", "'aking Bad_1x01_DVDRip.ORPHEUS.en.zip'", "'/../../x.zip'"},
		{"a scheme and host", "'fil'", "'https://elsewhere.example/fil'"},
		{"a host", "'fil'", "'//elsewhere.example/fil'"},
		{"a rooted path", "'fil'", "'/fil'"},
		{"no pieces", "var s", "var t"},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				if !strings.Contains(page, c.old) {
					t.Fatalf("the recorded page holds no %s", c.old)
				}
				s := recorded()
				s.routes["/download-12100.html"] = route{body: strings.ReplaceAll(page, c.old, c.new)}
				ctx := providertest.Serve(t, t.Context(), s, host)
				_, err := adapter(t).Fetch(ctx, provider.NewRef("12100"))
				if f := failure(t, err); f.Kind != provider.Permanent {
					t.Errorf("%v, want Permanent", f)
				}
				if got, want := s.asked(), []string{"/download-12100.html"}; !slices.Equal(got, want) {
					t.Errorf("asked %q, want %q", got, want)
				}
			})
		})
	}
	t.Run("HTML where the ZIP is expected", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			s.routes[breakingBadZip] = route{file: "episode-99999999.html"}
			ctx := providertest.Serve(t, t.Context(), s, host)
			_, err := adapter(t).Fetch(ctx, provider.NewRef("12100"))
			if f := failure(t, err); f.Kind != provider.Permanent {
				t.Errorf("%v, want Permanent", f)
			}
		})
	})
	t.Run("an id the site lacks", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := recorded()
			ctx := providertest.Serve(t, t.Context(), s, host)
			if _, err := adapter(t).Fetch(ctx, provider.NewRef("99999999")); err == nil {
				t.Error("fetched a file for the id the site answered with a redirect")
			}
		})
	})
}

// TestProviderMaps: the map holds the site's 24 flag codes (5.3), and every
// block of episode-8080.html carries a mapped one.
func TestProviderMaps(t *testing.T) {
	m := tvsubtitles.NewEntry().Languages
	want := map[string]string{
		"ar": "ar", "bg": "bg", "br": "pt-BR", "cn": "zh", "cz": "cs", "da": "da", "de": "de", "en": "en",
		"es": "es", "fi": "fi", "fr": "fr", "gr": "el", "hu": "hu", "it": "it", "jp": "ja", "ko": "ko",
		"nl": "nl", "pl": "pl", "pt": "pt-PT", "ro": "ro", "ru": "ru", "sv": "sv", "tr": "tr", "ua": "uk",
	}
	for code, tag := range want {
		if got, ok := m.Tag(code); !ok || got != tags(tag)[0] {
			t.Errorf("flag %s: %v (%t), want %s", code, got, ok, tag)
		}
	}
	if n := len(m.Tags()); n != len(want) {
		t.Errorf("%d tags, want %d", n, len(want))
	}
	synctest.Test(t, func(t *testing.T) {
		ctx := providertest.Serve(t, t.Context(), recorded(), host)
		got, err := adapter(t).Search(ctx, breakingBad(slices.Collect(func(yield func(string) bool) {
			for _, tag := range want {
				if !yield(tag) {
					return
				}
			}
		})...))
		if err != nil || len(got) != 21 {
			t.Errorf("every language of episode-8080.html: %d candidates, %v; want its 21 blocks", len(got), err)
		}
	})
}
