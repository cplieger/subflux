package tmdbcatalogue_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/seriesorder"
	"github.com/cplieger/subflux/internal/tmdbcatalogue"
)

const (
	series   = 1399
	dvdGroup = "5acf93efc3a368739a0000a9"
)

// evidenceStore holds the evidence each Join answered, as statedb stores it
// with the root.
type evidenceStore struct {
	ev *mediasource.RootEvidence
	mu sync.Mutex
}

func (s *evidenceStore) RootEvidence(context.Context, media.SourceID, mediasource.NativeRef) (mediasource.RootEvidence, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ev == nil {
		return mediasource.RootEvidence{}, false, nil
	}
	return *s.ev, true, nil
}

func (*evidenceStore) Policy() language.Policy { return language.Policy{} }

func (s *evidenceStore) keep(ev *mediasource.RootEvidence) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ev != nil {
		s.ev = ev
	}
}

// fakeSeries is a special and a season of four episodes; the DVD group
// swaps the first two.
func fakeSeries() *tmdbcatalogue.FakeTMDB {
	return &tmdbcatalogue.FakeTMDB{
		Series: map[uint64]tmdbcatalogue.FakeSeries{series: {
			Seasons: map[int][]tmdbcatalogue.FakeEpisode{
				0: {{ID: 90, Number: 1, Title: "Special"}},
				1: {
					{ID: 11, Number: 1, AirDate: "2011-04-17", Title: "One"},
					{ID: 12, Number: 2, AirDate: "2011-04-24", Title: "Two"},
					{ID: 13, Number: 3, AirDate: "2011-05-01", Title: "Three"},
					{ID: 14, Number: 4, AirDate: "2011-05-08", Title: "Four"},
				},
			},
			Groups: []string{dvdGroup},
		}},
		Groups: map[string]tmdbcatalogue.FakeGroup{dvdGroup: {Name: "DVD", Groups: [][]uint64{{90}, {12, 11, 13, 14}}}},
	}
}

// dvdQuery is the series as a source lists it in the DVD group's order.
func dvdQuery(catalogue string) mediasource.JoinQuery {
	return mediasource.JoinQuery{
		Source: "src", Root: mediasource.NativeRef{ID: "s", Kind: media.Episode}, ID: series, Display: "Fake",
		Order: mediasource.Order{ID: "dvd", Label: "DVD", Catalogue: catalogue},
		Episodes: []mediasource.Listed{
			{Season: 0, Episode: 1, Title: "Special", ID: 90},
			{Season: 1, Episode: 1, AirDate: "2011-04-24", Title: "Two", ID: 12},
			{Season: 1, Episode: 2, AirDate: "2011-04-17", Title: "One", ID: 11},
			{Season: 1, Episode: 3, AirDate: "2011-05-01", Title: "Three", ID: 13},
			{Season: 1, Episode: 4, AirDate: "2011-05-08", Title: "Four", ID: 14},
		},
	}
}

// keyPlaces are dvdQuery's episodes at their key-order places.
var keyPlaces = []mediasource.Joined{
	{Season: 0, Episode: 1, OK: true},
	{Season: 1, Episode: 2, OK: true},
	{Season: 1, Episode: 1, OK: true},
	{Season: 1, Episode: 3, OK: true},
	{Season: 1, Episode: 4, OK: true},
}

type joinRig struct {
	f     *tmdbcatalogue.FakeTMDB
	store *evidenceStore
	svc   *seriesorder.Service
}

func newJoinRig() *joinRig {
	r := &joinRig{f: fakeSeries(), store: &evidenceStore{}}
	r.svc = seriesorder.New(tmdbcatalogue.NewOver(r.f, "test-token"), r.store, slog.New(slog.DiscardHandler))
	return r
}

func (r *joinRig) join(t *testing.T, q *mediasource.JoinQuery) ([]mediasource.Joined, *mediasource.RootEvidence, error) {
	t.Helper()
	joined, ev, err := r.svc.Join(t.Context(), *q)
	r.store.keep(ev)
	return joined, ev, err
}

func wantRefused(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, mediasource.ErrOrderUnavailable) || !errors.Is(err, mediasource.ErrCatalogueRefused) {
		t.Errorf("error %v, want the order unavailable, the token refused", err)
	}
	if line := errtext.Line(err); !strings.Contains(line, "TMDB refused the token in subflux's settings") {
		t.Errorf("reason %q, want it to name TMDB refusing the token in subflux's settings", line)
	}
}

// The four outcomes of a TMDB root in an episode group's order: the group
// places each episode, an outage or a refused token leaves the order
// unavailable, and a group TMDB lacks leaves it unknown.
func TestJoinOutcomes(t *testing.T) {
	t.Run("a group places each episode", func(t *testing.T) {
		r := newJoinRig()
		q := dvdQuery(dvdGroup)
		joined, ev, err := r.join(t, &q)
		if err != nil || !slices.Equal(joined, keyPlaces) {
			t.Errorf("Join = %+v, %v; want %+v", joined, err, keyPlaces)
		}
		if ev == nil || ev.Bound.Catalogue.Scheme != media.TMDB || ev.Bound.Catalogue.ID != series {
			t.Errorf("evidence %+v, want TMDB's reading of series %d", ev, series)
		}
	})
	for _, code := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(code)+" is unavailable", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newJoinRig()
				r.f.Status = code
				q := dvdQuery(dvdGroup)
				_, ev, err := r.join(t, &q)
				if !errors.Is(err, mediasource.ErrOrderUnavailable) || errors.Is(err, mediasource.ErrCatalogueRefused) || ev != nil {
					t.Errorf("Join = %v, %v; want the order unavailable, no evidence", ev, err)
				}
			})
		})
	}
	t.Run("a 401 is unavailable, the token refused", func(t *testing.T) {
		r := newJoinRig()
		r.f.Status = http.StatusUnauthorized
		q := dvdQuery(dvdGroup)
		_, ev, err := r.join(t, &q)
		wantRefused(t, err)
		if ev != nil {
			t.Errorf("evidence %+v, want none", ev)
		}
	})
	t.Run("no group with the id is unknown", func(t *testing.T) {
		r := newJoinRig()
		q := dvdQuery("5acf93efc3a368739a0000ff")
		_, ev, err := r.join(t, &q)
		if !errors.Is(err, mediasource.ErrOrderUnknown) || ev != nil {
			t.Errorf("Join = %v, %v; want the order unknown, no evidence", ev, err)
		}
	})
}

// A refused token never moves a key: from the first join TMDB refuses, each
// join of a root in a group's order asks TMDB and is unavailable, its stored
// evidence standing, until a join answers.
func TestJoinRefusalPreservesRoots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newJoinRig()
		q := dvdQuery(dvdGroup)
		if _, _, err := r.join(t, &q); err != nil {
			t.Fatal(err)
		}
		first, _, _ := r.store.RootEvidence(t.Context(), q.Source, q.Root)
		r.f.Set(func(f *tmdbcatalogue.FakeTMDB) { f.Status = http.StatusUnauthorized })
		swapped := dvdQuery(dvdGroup)
		swapped.Episodes[1].ID, swapped.Episodes[2].ID = 11, 12
		other := dvdQuery(dvdGroup)
		other.Root.ID = "other"
		for _, step := range []struct {
			q     *mediasource.JoinQuery
			name  string
			after time.Duration
		}{
			{&swapped, "a list the kept reading disagrees with", time.Hour},
			{&other, "another root's list the kept reading agrees with", time.Hour},
			{&q, "an agreeing list 400 days on", 400 * 24 * time.Hour},
		} {
			time.Sleep(step.after)
			_, ev, err := r.join(t, step.q)
			wantRefused(t, err)
			if stored, found, _ := r.store.RootEvidence(t.Context(), q.Source, q.Root); ev != nil || !found || !stored.Bound.Catalogue.Fetched.Equal(first.Bound.Catalogue.Fetched) {
				t.Errorf("%s: evidence %+v answered, %v stored; want none answered and the first reading kept", step.name, ev, stored.Bound.Catalogue.Fetched)
			}
			if seen := r.f.Set(func(*tmdbcatalogue.FakeTMDB) {}); len(seen) == 0 {
				t.Errorf("%s: TMDB not asked; want a new reading asked", step.name)
			}
		}
		r.f.Set(func(f *tmdbcatalogue.FakeTMDB) { f.Status = 0 })
		joined, ev, err := r.join(t, &other)
		if err != nil || !slices.Equal(joined, keyPlaces) || ev == nil || !ev.Bound.Catalogue.Fetched.After(first.Bound.Catalogue.Fetched) {
			t.Errorf("token accepted again: Join = %+v, %v; want a new reading's places", joined, err)
		}
	})
}

// A Service built for a token asks TMDB at its first join of a root in a
// group's order however fresh the kept reading, so a token edit TMDB refuses
// preserves the root at once; an answer proves the token for later joins.
func TestNewTokenAskedAtFirstJoin(t *testing.T) {
	r := newJoinRig()
	q := dvdQuery(dvdGroup)
	if _, _, err := r.join(t, &q); err != nil {
		t.Fatal(err)
	}
	other := dvdQuery(dvdGroup)
	other.Root.ID = "other"
	rebuild := func() {
		r.svc = seriesorder.New(tmdbcatalogue.NewOver(r.f, "new-token"), r.store, slog.New(slog.DiscardHandler))
		r.f.Set(func(*tmdbcatalogue.FakeTMDB) {})
	}
	rebuild()
	for _, step := range []struct {
		q    *mediasource.JoinQuery
		name string
		asks bool
	}{
		{&q, "the first join", true},
		{&other, "a join after an answer", false},
	} {
		if _, _, err := r.join(t, step.q); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if asked := len(r.f.Set(func(*tmdbcatalogue.FakeTMDB) {})) > 0; asked != step.asks {
			t.Errorf("%s: TMDB asked %v; want %v", step.name, asked, step.asks)
		}
	}
	rebuild()
	r.f.Set(func(f *tmdbcatalogue.FakeTMDB) { f.Status = http.StatusUnauthorized })
	_, ev, err := r.join(t, &q)
	wantRefused(t, err)
	if ev != nil {
		t.Errorf("evidence %+v answered for a refused token; want none", ev)
	}
}
