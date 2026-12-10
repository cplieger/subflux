package plex

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/cplieger/go/masked"
	"github.com/cplieger/plexapi/v4"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
	"go.yaml.in/yaml/v4"
)

const testToken = "test-token"

// fakePlex is a Plex library served in process: its sections, each one's
// items as raw answer rows, recorded bodies answered for exact routes, and
// the request log. hook, when set, runs first and may answer a status of
// its own (0 lets the request through).
type fakePlex struct {
	hook     func(r *http.Request) int
	sections []plexapi.Section
	rows     map[string][]map[string]any // section key -> items
	bodies   map[string]string           // "METHOD path?query" -> testdata file
	mu       sync.Mutex
	requests []string
}

func newFakePlex() *fakePlex {
	return &fakePlex{rows: map[string][]map[string]any{}, bodies: map[string]string{}}
}

// addSection adds a section of typ over the folders locations.
func (f *fakePlex) addSection(key, typ string, locations ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := plexapi.Section{Key: key, Type: typ, Title: "Section " + key, Locations: []plexapi.Location{}}
	for i, l := range locations {
		s.Locations = append(s.Locations, plexapi.Location{Path: l, ID: plexapi.FlexInt(i + 1)})
	}
	f.sections = append(f.sections, s)
}

// put adds row to section, replacing a row with the same ratingKey.
func (f *fakePlex) put(section string, row map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rows := slices.DeleteFunc(f.rows[section], func(r map[string]any) bool { return r["ratingKey"] == row["ratingKey"] })
	f.rows[section] = append(rows, row)
}

func (f *fakePlex) log() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

func (f *fakePlex) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r.Method+" "+r.URL.RequestURI())
	body, recorded := f.bodies[r.Method+" "+r.URL.RequestURI()]
	f.mu.Unlock()
	if r.Header.Get("X-Plex-Token") != testToken {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if f.hook != nil {
		if code := f.hook(r); code != 0 {
			w.WriteHeader(code)
			return
		}
	}
	if recorded {
		b, err := os.ReadFile("testdata/" + body)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Plex-Protocol", "1.0")
		_, _ = w.Write(b)
		return
	}
	p := r.URL.Path
	switch {
	case r.Method == http.MethodGet && p == "/library/sections":
		f.mu.Lock()
		writeMC(w, map[string]any{"size": len(f.sections), "Directory": f.sections})
		f.mu.Unlock()
	case r.Method == http.MethodGet && strings.HasPrefix(p, "/library/sections/") && strings.HasSuffix(p, "/all"):
		f.search(w, r, strings.TrimSuffix(strings.TrimPrefix(p, "/library/sections/"), "/all"))
	case r.Method == http.MethodPut && strings.HasPrefix(p, "/library/metadata/") && strings.HasSuffix(p, "/refresh"):
		if f.item(strings.TrimSuffix(strings.TrimPrefix(p, "/library/metadata/"), "/refresh")) == nil {
			notFound(w)
		}
	case r.Method == http.MethodGet && strings.HasPrefix(p, "/library/metadata/"):
		f.metadata(w, strings.TrimPrefix(p, "/library/metadata/"))
	default:
		notFound(w)
	}
}

// notFound is the 404 Plex itself writes, carrying its protocol marker.
func notFound(w http.ResponseWriter) {
	w.Header().Set("X-Plex-Protocol", "1.0")
	w.WriteHeader(http.StatusNotFound)
}

// search answers a section's file search as Plex does: the rows of the
// asked type with a part whose file holds the asked one as a substring,
// case-insensitively, counted, in the asked window.
func (f *fakePlex) search(w http.ResponseWriter, r *http.Request, section string) {
	q := r.URL.Query()
	f.mu.Lock()
	rows, held := slices.Clone(f.rows[section]), slices.ContainsFunc(f.sections, func(s plexapi.Section) bool { return s.Key == section })
	f.mu.Unlock()
	if !held {
		notFound(w)
		return
	}
	typ := map[string]string{"1": "movie", "4": "episode"}[q.Get("type")]
	file := strings.ToLower(q.Get("file"))
	rows = slices.DeleteFunc(rows, func(row map[string]any) bool {
		return row["type"] != typ || !slices.ContainsFunc(files(row), func(p string) bool { return strings.Contains(strings.ToLower(p), file) })
	})
	slices.SortStableFunc(rows, func(a, b map[string]any) int { return cmp.Compare(a["ratingKey"].(string), b["ratingKey"].(string)) })
	total := len(rows)
	start, _ := strconv.Atoi(q.Get("X-Plex-Container-Start"))
	size, _ := strconv.Atoi(q.Get("X-Plex-Container-Size"))
	rows = rows[min(start, len(rows)):min(start+size, len(rows))]
	writeMC(w, map[string]any{"offset": start, "totalSize": total, "size": len(rows), "Metadata": rows})
}

// metadata answers the item, or the marked 404 Plex answers for a key it
// no longer holds.
func (f *fakePlex) metadata(w http.ResponseWriter, key string) {
	row := f.item(key)
	if row == nil {
		notFound(w)
		return
	}
	writeMC(w, map[string]any{"size": 1, "Metadata": []any{row}})
}

func (f *fakePlex) item(key string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, rows := range f.rows {
		for _, row := range rows {
			if row["ratingKey"] == key {
				return row
			}
		}
	}
	return nil
}

func writeMC(w http.ResponseWriter, body map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Plex-Protocol", "1.0")
	_ = json.NewEncoder(w).Encode(map[string]any{"MediaContainer": body})
}

// row is an item answer row holding files as its parts.
func row(key, typ string, files ...string) map[string]any {
	parts := make([]any, len(files))
	for i, f := range files {
		parts[i] = map[string]any{"id": i + 1, "file": f}
	}
	return map[string]any{
		"ratingKey": key, "key": "/library/metadata/" + key, "type": typ,
		"Media": []any{map[string]any{"id": 1, "Part": parts}},
	}
}

// recorded answers the first Metadata row of a recorded answer in testdata.
func recorded(t testing.TB, name string) map[string]any {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var mc struct {
		MediaContainer struct{ Metadata []map[string]any } `json:"MediaContainer"`
	}
	if err := json.Unmarshal(b, &mc); err != nil {
		t.Fatal(err)
	}
	return mc.MediaContainer.Metadata[0]
}

func files(row map[string]any) []string {
	var out []string
	for _, m := range row["Media"].([]any) {
		for _, p := range m.(map[string]any)["Part"].([]any) {
			out = append(out, p.(map[string]any)["file"].(string))
		}
	}
	return out
}

// handlerTransport serves requests in process, so a fake Plex runs inside a
// synctest bubble, where a socket would block it.
type handlerTransport struct{ h http.Handler }

func (t handlerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	t.h.ServeHTTP(rec, r)
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	return rec.Result(), nil
}

func plexConfig(id, url, token string) mediaserver.Config {
	vals, errs := schema.Decode(&yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Value: "url"},
		{Kind: yaml.ScalarNode, Value: url},
		{Kind: yaml.ScalarNode, Value: "token"},
		{Kind: yaml.ScalarNode, Value: token},
	}})
	if len(errs) > 0 {
		panic(fmt.Sprint(errs))
	}
	return mediaserver.Config{ID: id, Type: "plex", Values: vals}
}

// inProcess is an adapter whose client reaches f in process, with
// plexapi's retries left at one attempt so a fault answers at once.
func inProcess(t testing.TB, f *fakePlex) *adapter {
	t.Helper()
	c, err := plexapi.New("http://localhost:32400", masked.NewSecret(testToken),
		plexapi.WithHTTPClient(&http.Client{Transport: handlerTransport{f}}), plexapi.WithMaxAttempts(1))
	if err != nil {
		t.Fatal(err)
	}
	return &adapter{c: c}
}

// setOver is an active server Set holding a under id plex, over subflux's
// roots.
func setOver(t testing.TB, a *adapter, roots ...string) (*mediaserver.Set, *status.Store) {
	t.Helper()
	st, err := status.New(t.Context(), statustest.NewMemPersister())
	if err != nil {
		t.Fatal(err)
	}
	kind := mediaserver.AdapterKind{Type: "plex", Schema: schema, New: func(mediaserver.Config, mediasource.Deps) (mediaserver.Adapter, error) { return a, nil }}
	read := func(context.Context) ([]string, []media.SourceID) { return slices.Clone(roots), nil }
	s, err := mediaserver.NewSet([]mediaserver.AdapterKind{kind}, []mediaserver.Config{{ID: "plex", Type: "plex"}}, mediasource.Deps{}, st, read, mediaserver.OSDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Activate()
	t.Cleanup(func() { _ = s.Shutdown(context.Background()) })
	return s, st
}
