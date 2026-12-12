package tmdbcatalogue

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// FakeTMDB answers TMDB's series reads, their season appends and episode
// groups from Series and Groups, 404 for any other, or Status for every
// request while it is set, and GroupStatus[id] for episode group id; it
// records each request.
type FakeTMDB struct {
	Series      map[uint64]FakeSeries
	Groups      map[string]FakeGroup
	GroupStatus map[string]int
	seen        []*http.Request
	Status      int
	mu          sync.Mutex
}

// FakeSeries is a series' seasons by number and the episode groups it lists.
type FakeSeries struct {
	Seasons map[int][]FakeEpisode
	Groups  []string
}

// FakeEpisode is a season's episode; its name in a language other than
// English is the language code, a colon and Title.
type FakeEpisode struct {
	AirDate, Title string
	ID             uint64
	Number         int
}

// FakeGroup is an episode group: Groups[i] lists, in order, the episode ids
// of its group whose order is i.
type FakeGroup struct {
	Name   string
	Groups [][]uint64
}

// NewOver is New's reader over f in place of the network.
func NewOver(f http.RoundTripper, token string) *Reader {
	r := New(nil, nil, token, slog.New(slog.DiscardHandler))
	r.c.http.Transport = f
	return r
}

// Set runs change under the lock, then returns and forgets the requests
// made since the last Set.
func (f *FakeTMDB) Set(change func(*FakeTMDB)) []*http.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
	seen := f.seen
	f.seen = nil
	return seen
}

func (f *FakeTMDB) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen = append(f.seen, r)
	code, body := f.Status, any(nil)
	if gid, ok := strings.CutPrefix(r.URL.Path, "/3/tv/episode_group/"); ok && code == 0 {
		code = f.GroupStatus[gid]
	}
	if code == 0 {
		code = http.StatusNotFound
		if v, ok := f.answer(r); ok {
			code, body = http.StatusOK, v
		}
	}
	var b []byte
	if body != nil {
		var err error
		if b, err = json.Marshal(body); err != nil {
			return nil, err
		}
	}
	return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(b)), ContentLength: -1, Request: r}, nil
}

func (f *FakeTMDB) answer(r *http.Request) (any, bool) {
	if gid, ok := strings.CutPrefix(r.URL.Path, "/3/tv/episode_group/"); ok {
		g, ok := f.Groups[gid]
		return g.wire(gid, f), ok
	}
	id, err := strconv.ParseUint(strings.TrimPrefix(r.URL.Path, "/3/tv/"), 10, 64)
	s, ok := f.Series[id]
	if err != nil || !ok {
		return nil, false
	}
	lang := r.URL.Query().Get("language")
	numbers := slices.Sorted(maps.Keys(s.Seasons))
	out := map[string]any{"id": id}
	var seasons []map[string]any
	for _, n := range numbers {
		seasons = append(seasons, map[string]any{"season_number": n})
	}
	out["seasons"] = seasons
	for a := range strings.SplitSeq(r.URL.Query().Get("append_to_response"), ",") {
		if a == "episode_groups" {
			var results []map[string]any
			for _, gid := range s.Groups {
				results = append(results, map[string]any{"id": gid, "name": f.Groups[gid].Name})
			}
			out[a] = map[string]any{"results": results}
		}
		n, err := strconv.Atoi(strings.TrimPrefix(a, "season/"))
		if eps, ok := s.Seasons[n]; err == nil && ok && strings.HasPrefix(a, "season/") {
			var wire []map[string]any
			for _, e := range eps {
				wire = append(wire, e.wire(n, lang))
			}
			out[a] = map[string]any{"season_number": n, "episodes": wire}
		}
	}
	return out, true
}

func (e *FakeEpisode) wire(season int, lang string) map[string]any {
	name := e.Title
	if lang != english {
		name = lang + ": " + e.Title
	}
	return map[string]any{"id": e.ID, "season_number": season, "episode_number": e.Number, "air_date": e.AirDate, "name": name}
}

// wire places each episode at its season's place; an id no season holds is
// placed undated.
func (g *FakeGroup) wire(gid string, f *FakeTMDB) map[string]any {
	byID := map[uint64]FakeEpisode{}
	for _, s := range f.Series {
		for _, eps := range s.Seasons {
			for _, e := range eps {
				byID[e.ID] = e
			}
		}
	}
	var groups []map[string]any
	for order, ids := range g.Groups {
		var eps []map[string]any
		for i, id := range ids {
			eps = append(eps, map[string]any{"id": id, "order": i, "air_date": byID[id].AirDate, "name": byID[id].Title})
		}
		groups = append(groups, map[string]any{"order": order, "episodes": eps})
	}
	return map[string]any{"id": gid, "name": g.Name, "groups": groups}
}
