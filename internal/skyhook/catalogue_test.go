package skyhook_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
	"github.com/cplieger/subflux/internal/seriesorder"
	"github.com/cplieger/subflux/internal/skyhook"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/statedb/statedbtest"
	"go.yaml.in/yaml/v4"
)

const (
	firefly    = 78874
	officialAt = "/v2/tvdb/shows/eng/78874/official"
	dvdAt      = "/v2/tvdb/shows/eng/78874/dvd"
)

// skyHookServer answers each path from bodies, 404 for any other, or
// refuse's status for every request while it is set.
type skyHookServer struct {
	bodies map[string][]byte
	seen   []int
	refuse int
	mu     sync.Mutex
}

func (s *skyHookServer) RoundTrip(r *http.Request) (*http.Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	code, body := s.refuse, []byte(nil)
	if code == 0 {
		var ok bool
		if body, ok = s.bodies[r.URL.Path]; ok {
			code = http.StatusOK
		} else {
			code = http.StatusNotFound
		}
	}
	s.seen = append(s.seen, code)
	return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: -1, Request: r}, nil
}

// set runs f under the lock, then returns and forgets the statuses
// answered since the last set.
func (s *skyHookServer) set(f func(*skyHookServer)) []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(s)
	seen := s.seen
	s.seen = nil
	return seen
}

// wireEpisode is the part of a recorded episode the source lists.
type wireEpisode struct {
	Title   string `json:"title"`
	AirDate string `json:"airDate"`
	ID      uint64 `json:"tvdbId"`
	Season  int    `json:"seasonNumber"`
	Number  int    `json:"episodeNumber"`
}

func recordedEpisodes(t *testing.T, body []byte) []wireEpisode {
	t.Helper()
	var show struct {
		Episodes []wireEpisode `json:"episodes"`
	}
	if err := json.Unmarshal(body, &show); err != nil {
		t.Fatal(err)
	}
	return show.Episodes
}

// swapRecorded swaps two episodes' places in a recorded answer, as a TVDB
// edit does.
func swapRecorded(t *testing.T, body []byte, a, b uint64) []byte {
	t.Helper()
	var show map[string]any
	if err := json.Unmarshal(body, &show); err != nil {
		t.Fatal(err)
	}
	var at []map[string]any
	for _, e := range show["episodes"].([]any) {
		if m := e.(map[string]any); m["tvdbId"] == float64(a) || m["tvdbId"] == float64(b) {
			at = append(at, m)
		}
	}
	if len(at) != 2 {
		t.Fatalf("the recording lists %d of episodes %d and %d", len(at), a, b)
	}
	for _, k := range []string{"seasonNumber", "episodeNumber"} {
		at[0][k], at[1][k] = at[1][k], at[0][k]
	}
	out, err := json.Marshal(show)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// fireflyRoot is the series as a source lists it in DVD order, one file per
// episode, each item's native id its TVDB episode id, which withIDs also
// lists as the episode's own id, as Sonarr does.
func fireflyRoot(eps []wireEpisode, withIDs bool) sourcetest.LibRoot {
	ids := media.ExternalIDs{TVDB: firefly}
	r := sourcetest.LibRoot{Root: mediasource.Root{
		Native: mediasource.NativeRef{ID: "ff", Kind: media.Episode}, Title: "Firefly", External: ids, Scheme: media.TVDB,
		Order: mediasource.Order{ID: "dvd", Label: "DVD Order", Catalogue: "dvd"},
	}}
	for _, e := range eps {
		r.Items = append(r.Items, mediasource.Item{
			Native: mediasource.NativeID(fmt.Sprint(e.ID)), External: ids, Title: e.Title, AirDate: e.AirDate,
			VideoPath:       fmt.Sprintf("/tv/firefly/%d.mkv", e.ID),
			SeriesNumbering: media.Numbering{Scheme: media.TVDB, Season: e.Season, Episode: e.Number},
		})
		if withIDs {
			r.Items[len(r.Items)-1].SchemeEpisodeID = e.ID
		}
	}
	return r
}

type catalogueRig struct {
	sky *skyHookServer
	lib *sourcetest.Library
	set *mediasource.Set
	db  *statedb.Store
	dvd []byte
}

// newCatalogueRig is a source over a Set whose TVDB catalogue is seriesorder
// over skyhook's client and the fake server, and the store the scan loop
// observes each walk into.
func newCatalogueRig(t *testing.T) *catalogueRig {
	t.Helper()
	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	r := &catalogueRig{lib: &sourcetest.Library{}, dvd: read("78874-eng-dvd.json")}
	r.sky = &skyHookServer{bodies: map[string][]byte{officialAt: read("78874-eng-official.json"), dvdAt: r.dvd}}
	db := statedbtest.Open(t)
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte("default:\n  - tag: en\n"), &doc); err != nil {
		t.Fatal(err)
	}
	p, errs := language.ParsePolicy(doc.Content[0])
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	if err := db.Activate(t.Context(), statedb.Activation{Sources: []media.SourceID{"src"}, Languages: p}); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	caps := mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Episode: {Orders: true}}}
	cat := seriesorder.New(seriesorder.SkyHook(skyhook.NewOver(r.sky)), db, log)
	var err error
	r.set, err = mediasource.NewSet([]mediasource.AdapterKind{sourcetest.FakeKind("fake", sourcetest.NewFake(r.lib, caps))},
		[]mediasource.Config{{ID: "src", Type: "fake"}}, mediasource.Deps{Logger: log}, []mediasource.OrderCatalogue{cat})
	if err != nil {
		t.Fatal(err)
	}
	r.db = db
	return r
}

// walk is one complete whole pass, as the scan loop runs it, answering the
// one root the Set yields.
func (r *catalogueRig) walk(t *testing.T) (mediasource.Root, []mediasource.Item) {
	t.Helper()
	ctx := t.Context()
	pass := r.db.BeginRead("src", statedb.Scope{Kinds: []media.Kind{media.Episode}})
	var root mediasource.Root
	var items []mediasource.Item
	n := 0
	err := r.set.Items(ctx, "src", []media.Kind{media.Episode}, func(rt mediasource.Root, it []mediasource.Item) error {
		root, items, n = rt, it, n+1
		_, err := pass.Report(ctx, &rt, it)
		return err
	}, mediasource.Unread{
		Root: func(ref mediasource.NativeRef, se *mediasource.SourceError) error {
			return fmt.Errorf("root %s unread: %w", ref.ID, se)
		},
		Kind: func(k media.Kind, se *mediasource.SourceError) error { return fmt.Errorf("kind %d unread: %w", k, se) },
	})
	if err != nil || n != 1 {
		t.Fatalf("Items = %v after %d roots; want the series yielded", err, n)
	}
	if err := pass.End(ctx, statedb.End{Whole: true}); err != nil {
		t.Fatal(err)
	}
	return root, items
}

// airedKey is the key of TVDB episode id in the recorded aired order.
func airedKey(t *testing.T, aired []wireEpisode, id uint64) media.Key {
	t.Helper()
	for _, e := range aired {
		if e.ID == id {
			k, ok := media.Choose(media.Episode, media.ExternalIDs{TVDB: firefly}, media.Numbering{Scheme: media.TVDB, Season: e.Season, Episode: e.Number})
			if !ok {
				t.Fatalf("no key for episode %d", id)
			}
			return k
		}
	}
	t.Fatalf("the aired recording lacks episode %d", id)
	return media.Key{}
}

// wantKeyed fails unless every listed episode is keyed at its aired place,
// in the Set's answer and in the store, under a root read, not preserved.
func (r *catalogueRig) wantKeyed(t *testing.T, aired []wireEpisode, root *mediasource.Root, items []mediasource.Item) {
	t.Helper()
	if root.Outcome != (mediasource.Outcome{}) {
		t.Errorf("outcome %+v; want a reading", root.Outcome)
	}
	for _, it := range items {
		var id uint64
		_, _ = fmt.Sscan(string(it.Native), &id)
		k := airedKey(t, aired, id)
		if got, ok := media.Choose(media.Episode, it.External, it.Numbering); !ok || got != k || it.Unidentified != mediasource.ReasonNone {
			t.Errorf("episode %d keyed %v (%v, reason %d); want its aired %v", id, got, ok, it.Unidentified, k)
		}
		item, found, err := statedbtest.ItemRow(t.Context(), r.db, k)
		stored := item.Item
		series, _, _ := r.db.Root(t.Context(), k.Root())
		sr := series.Root
		if err != nil || !found || stored.Native != it.Native || sr.Outcome.Preserved {
			t.Errorf("store holds %v: %q, found %v, err %v, root preserved %v; want episode %d, its root not preserved", k, stored.Native, found, err, sr.Outcome.Preserved, id)
		}
	}
}

func evidenceOf(t *testing.T, db *statedb.Store) (mediasource.RootEvidence, bool) {
	t.Helper()
	ev, found, err := db.RootEvidence(t.Context(), "src", mediasource.NativeRef{ID: "ff", Kind: media.Episode})
	if err != nil {
		t.Fatal(err)
	}
	return ev, found
}

// The real TVDB catalogue through a refused request, recovery and an order
// SkyHook stops listing, with episode ids listed and without: each pass
// keys the episodes, preserves the root or marks the order unknown, and a
// refused pass changes nothing stored.
func TestRealCatalogueOutcomes(t *testing.T) {
	for _, withIDs := range []bool{true, false} {
		t.Run(fmt.Sprintf("episode ids %v", withIDs), func(t *testing.T) { realCatalogueOutcomes(t, withIDs) })
	}
}

func realCatalogueOutcomes(t *testing.T, withIDs bool) {
	r := newCatalogueRig(t)
	aired := recordedEpisodes(t, r.sky.bodies[officialAt])
	dvd := recordedEpisodes(t, r.dvd)
	r.lib.Put(fireflyRoot(dvd, withIDs))

	root, items := r.walk(t)
	r.wantKeyed(t, aired, &root, items)
	first, found := evidenceOf(t, r.db)
	if !found || first.Bound.Catalogue.ID != firefly {
		t.Fatalf("evidence %+v, %v after the first walk; want series %d's reading", first.Bound.Catalogue, found, firefly)
	}

	// Sonarr refreshed a TVDB edit swapping Shindig and Safe on the DVD,
	// while SkyHook answers 401: the stored reading places the new list
	// wrongly, so the root is preserved and nothing stored moves.
	const shindig, safe = 297994, 297995
	swapped := swapRecorded(t, r.dvd, shindig, safe)
	r.lib.Put(fireflyRoot(recordedEpisodes(t, swapped), withIDs))
	r.sky.set(func(s *skyHookServer) { s.refuse, s.bodies[dvdAt] = http.StatusUnauthorized, swapped })
	t.Run("a 401 preserves the root", func(t *testing.T) {
		root, items := r.walk(t)
		if se := root.Outcome.Cause; !root.Outcome.Preserved || se == nil || !errors.Is(se, mediasource.ErrOrderUnavailable) {
			t.Errorf("outcome %+v; want preserved for an unavailable catalogue", root.Outcome)
		}
		if seen := r.sky.set(func(*skyHookServer) {}); len(seen) == 0 || seen[0] != http.StatusUnauthorized {
			t.Errorf("SkyHook answered %v; want the walk refused with 401", seen)
		}
		for _, e := range dvd {
			k := airedKey(t, aired, e.ID)
			item, found, err := statedbtest.ItemRow(t.Context(), r.db, k)
			stored := item.Item
			series, _, _ := r.db.Root(t.Context(), k.Root())
			sr := series.Root
			if err != nil || !found || stored.Native != mediasource.NativeID(fmt.Sprint(e.ID)) || !sr.Outcome.Preserved {
				t.Errorf("store holds %v: %q, found %v, err %v, root preserved %v; want episode %d kept under a preserved root", k, stored.Native, found, err, sr.Outcome.Preserved, e.ID)
			}
		}
		if ev, found := evidenceOf(t, r.db); !found || !ev.Bound.Catalogue.Fetched.Equal(first.Bound.Catalogue.Fetched) || ev.Held != nil {
			t.Errorf("evidence fetched %v (held %v, found %v); want the first reading %v kept", ev.Bound.Catalogue.Fetched, ev.Held, found, first.Bound.Catalogue.Fetched)
		}
		if len(items) != len(dvd) {
			t.Errorf("%d items yielded; want %d", len(items), len(dvd))
		}
	})

	r.sky.set(func(s *skyHookServer) { s.refuse = 0 })
	t.Run("recovery keys the new list", func(t *testing.T) {
		root, items := r.walk(t)
		r.wantKeyed(t, aired, &root, items)
		if ev, found := evidenceOf(t, r.db); !found || !ev.Bound.Catalogue.Fetched.After(first.Bound.Catalogue.Fetched) {
			t.Errorf("evidence fetched %v, found %v; want a reading newer than %v", ev.Bound.Catalogue.Fetched, found, first.Bound.Catalogue.Fetched)
		}
	})

	// SkyHook stops serving the DVD order while Sonarr swaps the episodes
	// back: the catalogue answered and lacks the order.
	r.lib.Put(fireflyRoot(dvd, withIDs))
	r.sky.set(func(s *skyHookServer) { delete(s.bodies, dvdAt) })
	t.Run("an absent order is order_unknown", func(t *testing.T) {
		root, items := r.walk(t)
		if root.Outcome != (mediasource.Outcome{}) {
			t.Errorf("outcome %+v; want a reading", root.Outcome)
		}
		for _, it := range items {
			if it.Numbering != (media.Numbering{}) || it.Unidentified != mediasource.ReasonOrderUnknown {
				t.Errorf("episode %s numbered %+v, reason %d; want none, order_unknown", it.Native, it.Numbering, it.Unidentified)
			}
		}
		if ev, found := evidenceOf(t, r.db); found {
			t.Errorf("usable evidence %v after the order went; want none", ev.Bound.Catalogue.Fetched)
		}
	})
}
