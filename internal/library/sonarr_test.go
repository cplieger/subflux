package library

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/arrapi/v4/sonarr"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/outbound/httpclient"
	"github.com/cplieger/subflux/internal/invented"
	"github.com/cplieger/subflux/internal/store"
)

// newShows is a house with a Sonarr that has shows.
func newShows(t *testing.T, shows ...*invented.Show) (*house, *invented.Sonarr) {
	t.Helper()
	h := newHouse(t)
	for _, show := range shows {
		for i := range show.Episodes {
			if e := &show.Episodes[i]; e.File != "" {
				h.write(strings.TrimPrefix(e.File, "/movies/"), "a video")
			}
		}
	}
	s := invented.NewSonarr(shows...)
	server := httptest.NewServer(s)
	t.Cleanup(server.Close)
	c, err := sonarr.New(server.URL, masked.NewSecret(invented.Key), server.Client(), httpclient.WithBaseDelay(time.Millisecond))
	h.must(err)
	h.lib.Set([]Source{{Name: "films", Reader: Sonarr(c, elsewhere{}, nil), Paths: []Mapping{{From: "/movies", To: h.media}}}},
		Rules{Languages: policy(t, "default: [{tag: fr}]")})
	return h, s
}

// show is a series with two episodes in one file, one without a file and a
// special.
func show() *invented.Show {
	const folder = "/movies/Show/"
	return &invented.Show{
		ID: 1, TVDB: 81189, Title: "Show", Language: "English", Folder: "/movies/Show", Year: 2008,
		Episodes: []invented.Episode{
			{Season: 1, Number: 1, Title: "Pilot", TVDB: 11, Absolute: 1, File: folder + "S01/Show - 1x01-02.mkv", Release: "Show.S01E01E02.1080p-GRP"},
			{Season: 1, Number: 2, Title: "After", TVDB: 12, Absolute: 2, File: folder + "S01/Show - 1x01-02.mkv", Release: "Show.S01E01E02.1080p-GRP"},
			{Season: 1, Number: 3, Title: "Not yet", TVDB: 13},
			{Season: 0, Number: 1, Title: "Behind", TVDB: 14, File: folder + "S00/Show - 0x01.mkv"},
		},
	}
}

func places(t *store.Title, path string) (out []string) {
	for _, o := range t.At(path) {
		out = append(out, fmt.Sprintf("%s %dx%02d %d", o.Title, o.Season, o.Number, o.TVDB))
	}
	return out
}

func TestASeriesFromSonarr(t *testing.T) {
	h, _ := newShows(t, show())
	h.read()
	titles, err := h.store.Titles(t.Context(), "films")
	h.must(err)
	got := &titles[0]
	if len(titles) != 1 || got.ID != "series-tvdb-81189" || !got.IsSeries() || got.Original != "en" || len(got.Episodes) != 4 || len(got.Files) != 2 {
		t.Fatalf("%+v", titles)
	}
	if got, want := places(got, filepath.Join(h.media, "Show/S01/Show - 1x01-02.mkv")), []string{"series-tvdb-81189 1x01 11", "series-tvdb-81189 1x02 12"}; !slices.Equal(got, want) {
		t.Errorf("one file holds %q, want %q", got, want)
	}
	h.want("Show - 0x01.mkv: fr missing", "Show - 1x01-02.mkv: fr missing")
}

func TestALockFollowsAnEpisodeToAnotherNumber(t *testing.T) {
	one := show()
	h, s := newShows(t, one)
	h.read()
	l := store.Lock{At: time.Now(), Lang: "fr", TVDB: 14, Title: store.SeriesID(81189), Number: 1}
	h.must(h.store.SetLocks(t.Context(), l))
	moved := *one
	moved.Episodes = slices.Clone(one.Episodes)
	moved.Episodes[3].Season, moved.Episodes[3].Number = 1, 4
	s.Put(&moved, time.Now())
	got, err := h.lib.ReadChanges(t.Context(), "films")
	h.must(err)
	locks, err := h.store.Locks(t.Context())
	h.must(err)
	if got.Moved != 1 || len(locks) != 1 || locks[0].Season != 1 || locks[0].Number != 4 {
		t.Errorf("moved %d, locks %+v", got.Moved, locks)
	}
}

// elsewhere knows the first order of the series 81189, but not all its episodes.
type elsewhere struct{}

func (elsewhere) Of(_ context.Context, tvdb uint64, _ []uint64) (store.Orders, bool, error) {
	if tvdb == 6 { // it has only the first of two in one file
		return store.Orders{TVDB: tvdb, Aired: []store.Numbered{{Season: 1, Number: 9, TVDB: 11}, {Season: 2, Number: 1, TVDB: 13}}}, true, nil
	}
	if tvdb != 81189 {
		return store.Orders{}, false, errors.New("nobody answers")
	}
	return store.Orders{TVDB: tvdb, Aired: []store.Numbered{{Season: 1, Number: 9, TVDB: 11, Absolute: 9}, {Season: 1, Number: 10, TVDB: 12, Absolute: 10}, {Season: 2, Number: 1, TVDB: 13, Absolute: 11}}}, true, nil
}

func TestASeriesOfTheDiscsGetsItsFirstNumbers(t *testing.T) {
	dvd := show()
	dvd.Order = "dvd"
	h, _ := newShows(t, dvd)
	h.read()
	titles, err := h.store.Titles(t.Context(), "films")
	h.must(err)
	got := &titles[0]
	if got.ID != "series-tvdb-81189" || len(got.Episodes) != 3 {
		t.Fatalf("%+v", got)
	}
	if got, want := places(got, filepath.Join(h.media, "Show/S01/Show - 1x01-02.mkv")), []string{"series-tvdb-81189 1x09 11", "series-tvdb-81189 1x10 12"}; !slices.Equal(got, want) {
		t.Errorf("one file holds %q, want %q", got, want)
	}
}

func TestAFileOfWhichOneEpisodeHasNoPlace(t *testing.T) {
	dvd := show()
	dvd.Order, dvd.TVDB = "dvd", 6
	h, _ := newShows(t, dvd)
	h.read()
	titles, err := h.store.Titles(t.Context(), "films")
	h.must(err)
	if got := titles[0]; len(got.Episodes) != 1 || got.Episodes[0].File != "" {
		t.Errorf("%+v; want only the one without a file", got.Episodes)
	}
}

// The numbers of another order would name other episodes.
func TestASeriesWhoseFirstOrderNobodyKnowsRests(t *testing.T) {
	dvd := show()
	dvd.Order, dvd.TVDB = "dvd", 5
	h, _ := newShows(t, dvd)
	h.read()
	titles, err := h.store.Titles(t.Context(), "films")
	h.must(err)
	if titles[0].ID != "" || len(titles[0].Files) != 2 {
		t.Errorf("%+v", titles[0])
	}
}
