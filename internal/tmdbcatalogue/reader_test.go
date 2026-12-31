package tmdbcatalogue

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/ssrf/v2"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/seriesorder"
)

const (
	series   = 1399
	dvdGroup = "5acf93efc3a368739a0000a9"
	token    = "test-token"
)

// twoSeasons is a series of a special and two seasons of two episodes,
// whose DVD group swaps the first season's episodes and folds the second
// season into its first group.
func twoSeasons() *FakeTMDB {
	return &FakeTMDB{
		Series: map[uint64]FakeSeries{series: {
			Seasons: map[int][]FakeEpisode{
				0: {{ID: 90, Number: 1, Title: "Special"}},
				1: {{ID: 11, Number: 1, AirDate: "2011-04-17", Title: "One"}, {ID: 12, Number: 2, AirDate: "2011-04-24", Title: "Two"}},
				2: {{ID: 21, Number: 1, AirDate: "2012-04-01", Title: "Three"}, {ID: 22, Number: 2, AirDate: "2012-04-08", Title: "Four"}},
			},
			Groups: []string{dvdGroup, dvdGroup},
		}},
		Groups: map[string]FakeGroup{dvdGroup: {Name: "DVD", Groups: [][]uint64{{90}, {12, 11, 21, 22}}}},
	}
}

func requested(reqs []*http.Request) []string {
	out := make([]string, len(reqs))
	for i, r := range reqs {
		out[i] = r.URL.String()
	}
	return out
}

func TestReadSeasonsAndGroups(t *testing.T) {
	f := twoSeasons()
	rd, err := NewOver(f, token).Read(t.Context(), series, dvdGroup)
	if err != nil {
		t.Fatal(err)
	}
	wantKey := []seriesorder.Titled{
		{Title: "Special", ID: 90, Episode: 1},
		{Title: "One", ID: 11, Season: 1, Episode: 1, AirDate: "2011-04-17"},
		{Title: "Two", ID: 12, Season: 1, Episode: 2, AirDate: "2011-04-24"},
		{Title: "Three", ID: 21, Season: 2, Episode: 1, AirDate: "2012-04-01"},
		{Title: "Four", ID: 22, Season: 2, Episode: 2, AirDate: "2012-04-08"},
	}
	if !slices.Equal(rd.Episodes, wantKey) {
		t.Errorf("key order %+v, want %+v", rd.Episodes, wantKey)
	}
	wantPlaces := []mediasource.Place{
		{Season: 0, Episode: 1, Listed: true},
		{Season: 1, Episode: 2, Listed: true},
		{Season: 1, Episode: 1, Listed: true},
		{Season: 1, Episode: 3, Listed: true},
		{Season: 1, Episode: 4, Listed: true},
	}
	if len(rd.Orders) != 1 || rd.Orders[0].ID != dvdGroup || rd.Orders[0].Label != "DVD" || !slices.Equal(rd.Orders[0].Places, wantPlaces) {
		t.Errorf("orders %+v, want the DVD group once, placing %+v", rd.Orders, wantPlaces)
	}
	seen := f.Set(func(*FakeTMDB) {})
	want := []string{
		origin + "/3/tv/1399?append_to_response=episode_groups&language=en",
		origin + "/3/tv/1399?append_to_response=season%2F0%2Cseason%2F1%2Cseason%2F2&language=en",
		origin + "/3/tv/episode_group/" + dvdGroup,
	}
	if got := requested(seen); !slices.Equal(got, want) {
		t.Errorf("requests %q, want %q", got, want)
	}
	for _, r := range seen {
		if got := r.Header.Get("Authorization"); got != "Bearer "+token {
			t.Errorf("%s sent Authorization %q, want the bearer token", r.URL, got)
		}
		if got := r.Header.Get("User-Agent"); !strings.HasPrefix(got, "subflux/") {
			t.Errorf("%s names %q, want subflux", r.URL, got)
		}
		if strings.Contains(r.URL.String(), token) {
			t.Errorf("%s carries the token", r.URL)
		}
	}
}

func TestReadAsksSeasonsTwentyAtATime(t *testing.T) {
	seasons := map[int][]FakeEpisode{}
	for n := 1; n <= 25; n++ {
		seasons[n] = []FakeEpisode{{ID: uint64(100 + n), Number: 1}}
	}
	f := &FakeTMDB{Series: map[uint64]FakeSeries{series: {Seasons: seasons}}}
	rd, err := NewOver(f, token).Read(t.Context(), series, dvdGroup)
	if err != nil || len(rd.Episodes) != 25 {
		t.Fatalf("Read = %d episodes, %v; want 25", len(rd.Episodes), err)
	}
	seen := f.Set(func(*FakeTMDB) {})
	if len(seen) != 3 {
		t.Fatalf("%d requests, want the outline and two of seasons", len(seen))
	}
	for i, want := range []int{20, 5} {
		if got := strings.Count(seen[i+1].URL.Query().Get("append_to_response"), "season/"); got != want {
			t.Errorf("request %d appends %d seasons, want %d", i+1, got, want)
		}
	}
}

func TestReadGroupAbsentLeftOut(t *testing.T) {
	f := twoSeasons()
	delete(f.Groups, dvdGroup)
	rd, err := NewOver(f, token).Read(t.Context(), series, dvdGroup)
	if err != nil || len(rd.Orders) != 0 || len(rd.Episodes) != 5 {
		t.Errorf("Read = %d orders, %d episodes, %v; want the key order and no order", len(rd.Orders), len(rd.Episodes), err)
	}
}

// Another group's outage leaves it out of the reading, which still places
// the asked group.
func TestSiblingGroupFailureLeavesTheAskedGroup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const other = "5b0a1c2d3e4f5a6b7c8d9e0f"
		f := twoSeasons()
		s := f.Series[series]
		s.Groups = []string{dvdGroup, other}
		f.Series[series] = s
		f.Groups[other] = FakeGroup{Name: "Story", Groups: [][]uint64{{11, 12}}}
		f.GroupStatus = map[string]int{other: http.StatusServiceUnavailable}
		rd, err := NewOver(f, token).Read(t.Context(), series, dvdGroup)
		if err != nil || len(rd.Orders) != 1 || rd.Orders[0].ID != dvdGroup || !rd.Partial {
			t.Fatalf("Read = orders %+v, partial %v, %v; want the DVD group alone, partial", rd.Orders, rd.Partial, err)
		}
		if _, err := NewOver(f, token).Read(t.Context(), series, other); err == nil {
			t.Error("Read asking the failing group answered")
		}
	})
}

// The group a series follows is read before those listed ahead of it.
func TestAskedGroupReadFirst(t *testing.T) {
	const other = "5b0a1c2d3e4f5a6b7c8d9e0f"
	f := twoSeasons()
	s := f.Series[series]
	s.Groups = []string{other, dvdGroup}
	f.Series[series] = s
	f.Groups[other] = FakeGroup{Name: "Story", Groups: [][]uint64{{11, 12}}}
	rd, err := NewOver(f, token).Read(t.Context(), series, dvdGroup)
	if err != nil || len(rd.Orders) != 2 || rd.Orders[0].ID != dvdGroup {
		t.Errorf("Read = orders %+v, %v; want both, the DVD group first", rd.Orders, err)
	}
}

func TestReadStatuses(t *testing.T) {
	t.Run("a 401 is refused, asked once", func(t *testing.T) {
		f := twoSeasons()
		f.Status = http.StatusUnauthorized
		_, err := NewOver(f, token).Read(t.Context(), series, dvdGroup)
		if !errors.Is(err, mediasource.ErrCatalogueRefused) || httpclient.IsTransient(err) {
			t.Errorf("Read error %v, want the token refused, not transient", err)
		}
		if n := len(f.Set(func(*FakeTMDB) {})); n != 1 {
			t.Errorf("%d requests, want 1", n)
		}
	})
	t.Run("a 404 series is none", func(t *testing.T) {
		_, err := NewOver(&FakeTMDB{}, token).Read(t.Context(), series, dvdGroup)
		if !errors.Is(err, seriesorder.ErrNoSeries) || errors.Is(err, mediasource.ErrCatalogueRefused) {
			t.Errorf("Read error %v, want ErrNoSeries", err)
		}
	})
	for _, code := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := twoSeasons()
				f.Status = code
				_, err := NewOver(f, token).Read(t.Context(), series, dvdGroup)
				if err == nil || errors.Is(err, mediasource.ErrCatalogueRefused) || errors.Is(err, seriesorder.ErrNoSeries) {
					t.Errorf("Read error %v, want an outage", err)
				}
				if want := fmt.Sprintf("TMDB could not read series %d: HTTP %d", series, code); err != nil && err.Error() != want {
					t.Errorf("Read error %q, want %q", err, want)
				}
			})
		})
	}
	t.Run("a 503 is asked three times", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := twoSeasons()
			f.Status = http.StatusServiceUnavailable
			_, err := NewOver(f, token).Read(t.Context(), series, dvdGroup)
			if n := len(f.Set(func(*FakeTMDB) {})); n != maxAttempts || !httpclient.IsTransient(err) {
				t.Errorf("%d requests, error %v; want %d attempts and a transient error", n, err, maxAttempts)
			}
		})
	})
}

func TestTitlesInTwoLetterLanguage(t *testing.T) {
	f := twoSeasons()
	eps, found, err := NewOver(f, token).Titles(t.Context(), series, "fra")
	if err != nil || !found || len(eps) != 5 || eps[1].Title != "fr: One" || eps[1].ID != 11 {
		t.Errorf("Titles(fra) = %+v, %v, %v; want the key order titled in French", eps, found, err)
	}
	for _, r := range f.Set(func(*FakeTMDB) {}) {
		if q := r.URL.Query(); q.Get("language") != "fr" || strings.Contains(q.Get("append_to_response"), "episode_groups") {
			t.Errorf("%s, want language fr and no episode groups", r.URL)
		}
	}
	t.Run("a language with no two-letter code", func(t *testing.T) {
		eps, found, err := NewOver(f, token).Titles(t.Context(), series, "fil")
		if eps != nil || found || err != nil {
			t.Errorf("Titles(fil) = %v, %v, %v; want none", eps, found, err)
		}
		if n := len(f.Set(func(*FakeTMDB) {})); n != 0 {
			t.Errorf("%d requests, want none", n)
		}
	})
	t.Run("a series TMDB no longer lists", func(t *testing.T) {
		eps, found, err := NewOver(&FakeTMDB{}, token).Titles(t.Context(), series, "fra")
		if eps != nil || found || err != nil {
			t.Errorf("Titles = %v, %v, %v; want none", eps, found, err)
		}
	})
}

// rewrite answers every request from f after change.
type rewrite struct {
	f      *FakeTMDB
	change func(r *http.Request, f *FakeTMDB)
}

func (w rewrite) RoundTrip(r *http.Request) (*http.Response, error) {
	w.f.Set(func(f *FakeTMDB) { w.change(r, f) })
	return w.f.RoundTrip(r)
}

func TestReadRefusesBadAnswers(t *testing.T) {
	for name, change := range map[string]func(*FakeTMDB){
		"an episode with no id": func(f *FakeTMDB) {
			f.Series[series].Seasons[1] = append(f.Series[series].Seasons[1], FakeEpisode{Number: 3})
		},
		"an episode group id outside [a-z0-9]": func(f *FakeTMDB) {
			s := f.Series[series]
			s.Groups = []string{"../season/1"}
			f.Series[series] = s
		},
		"too many seasons": func(f *FakeTMDB) {
			for n := range maxSeasons + 1 {
				f.Series[series].Seasons[n] = nil
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := twoSeasons()
			change(f)
			if _, err := NewOver(f, token).Read(t.Context(), series, dvdGroup); err == nil || errors.Is(err, seriesorder.ErrNoSeries) {
				t.Errorf("Read error %v, want the answer refused", err)
			}
		})
	}
	t.Run("an answer for another series", func(t *testing.T) {
		f := twoSeasons()
		f.Series[7] = f.Series[series]
		w := rewrite{f: f, change: func(r *http.Request, _ *FakeTMDB) { r.URL.Path = "/3/tv/7" }}
		_, err := NewOver(w, token).Read(t.Context(), series, dvdGroup)
		if err == nil || !strings.Contains(err.Error(), "not for the series asked") {
			t.Errorf("Read error %v, want the answer refused", err)
		}
	})
}

func TestRedirectToOtherHostRefused(t *testing.T) {
	f := &FakeTMDB{Status: http.StatusFound}
	located := locate{rt: f, to: "https://api.example.org/3/tv/1399"}
	_, err := NewOver(located, token).Read(t.Context(), series, dvdGroup)
	if _, refused := errors.AsType[*httpclient.RedirectRefusedError](err); !refused {
		t.Errorf("Read error %v, want a refused redirect", err)
	}
	if n := len(f.Set(func(*FakeTMDB) {})); n != 1 {
		t.Errorf("%d requests, want only the first", n)
	}
}

// locate adds a Location header to rt's answers.
type locate struct {
	rt http.RoundTripper
	to string
}

func (l locate) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := l.rt.RoundTrip(r)
	if err == nil {
		resp.Header.Set("Location", l.to)
	}
	return resp, err
}

type staticResolver []netip.Addr

func (r staticResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return r, nil
}

func TestPrivateAddressRefused(t *testing.T) {
	for _, addr := range []string{"127.0.0.1", "10.1.2.3", "169.254.169.254", "fd00::1"} {
		t.Run(addr, func(t *testing.T) {
			saved := transportOptions
			t.Cleanup(func() { transportOptions = saved })
			transportOptions = []ssrf.TransportOption{ssrf.WithResolver(staticResolver{netip.MustParseAddr(addr)})}
			_, err := New(nil, nil, token, nil).Read(t.Context(), series, dvdGroup)
			if err == nil || errors.Is(err, seriesorder.ErrNoSeries) {
				t.Errorf("Read error %v, want the dial refused", err)
			}
		})
	}
}

// TestDecodeFailureNamesTheField: a series answer whose value its field
// refuses names the field by its declared path, never the value.
func TestDecodeFailureNamesTheField(t *testing.T) {
	_, err := decodeOutline([]byte(`{"id":"leak-me"}`), series, false)
	const want = "the answer does not decode: a JSON string where a number belongs in id at byte 6"
	if err == nil || err.Error() != want {
		t.Errorf("decodeOutline error %v, want %q", err, want)
	}
	_, err = decodeSeasons([]byte(`{"id":"leak-me"}`), series, []int{1})
	const season = "the answer's id: the answer does not decode: a JSON string where a number belongs"
	if err == nil || err.Error() != season {
		t.Errorf("decodeSeasons error %v, want %q", err, season)
	}
}
