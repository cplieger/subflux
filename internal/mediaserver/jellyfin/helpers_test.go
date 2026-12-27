package jellyfin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/cplieger/go/masked"
	"github.com/cplieger/jellyapi"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediaserver/servertest"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
	"go.yaml.in/yaml/v4"
)

const testKey = "test-key"

// answer is one recorded Jellyfin answer in jellyapi's answer shape. Its
// request starts with the request line it answers.
type answer struct {
	Headers  map[string]string `json:"headers"`
	Request  string            `json:"request"`
	Jellyfin string            `json:"jellyfin"`
	Body     string            `json:"body"`
	Status   int               `json:"status"`
}

// loadAnswer reads the recorded answer testdata/<name>.json.
func loadAnswer(t testing.TB, name string) answer {
	t.Helper()
	var a answer
	decode(t, name, &a)
	return a
}

// loadChain reads the recorded chain testdata/chains/<name>.json: one
// lookup's answers in the order it asked for them.
func loadChain(t testing.TB, name string) []answer {
	t.Helper()
	var steps []answer
	decode(t, "chains/"+name, &steps)
	return steps
}

func decode(t testing.TB, name string, v any) {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}

// line is the request line a was recorded for: the method and the request
// URI, whatever text follows them.
func (a answer) line() string {
	method, rest, _ := strings.Cut(a.Request, " ")
	uri, _, _ := strings.Cut(rest, " ")
	return method + " " + strings.TrimRight(uri, ":;,")
}

// as is a served for another request line: the same answer to an id or a
// query the recording did not ask about.
func (a answer) as(line string) answer {
	a.Request = line + ": " + a.Request
	return a
}

// failing is an answer of code to line, with no body.
func failing(line string, code int) answer {
	return answer{Request: line, Status: code, Headers: map[string]string{"Server": "Kestrel"}}
}

// fakeJellyfin serves Jellyfin answers in process: every on each request
// for its line, steps strictly in turn. A request that is neither, or not
// the next step, is answered 500 and fails the test, and so does a step
// never asked for, so no test passes on a request that never matched.
type fakeJellyfin struct {
	every    map[string]answer
	steps    []answer
	requests []string
	bodies   []string
	stray    []string
	mu       sync.Mutex
}

func newFake(t testing.TB) *fakeJellyfin {
	f := &fakeJellyfin{every: map[string]answer{}}
	t.Cleanup(func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, line := range f.stray {
			t.Errorf("the fake was asked %s, which it was not given next", line)
		}
		for _, a := range f.steps {
			t.Errorf("the fake was never asked %s", a.line())
		}
	})
	return f
}

// serveEvery answers a on every request for its line.
func (f *fakeJellyfin) serveEvery(a answer) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.every[a.line()] = a
}

// serve queues each answer as the next steps.
func (f *fakeJellyfin) serve(as ...answer) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.steps = append(f.steps, as...)
}

func (f *fakeJellyfin) log() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

func (f *fakeJellyfin) sent() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.bodies)
}

func (f *fakeJellyfin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	line := r.Method + " " + r.URL.RequestURI()
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.requests = append(f.requests, line)
	if len(body) > 0 {
		f.bodies = append(f.bodies, string(body))
	}
	a, ok := f.every[line]
	if !ok && len(f.steps) > 0 && f.steps[0].line() == line {
		a, ok, f.steps = f.steps[0], true, f.steps[1:]
	}
	if !ok {
		f.stray = append(f.stray, line)
	}
	f.mu.Unlock()
	if r.Header.Get("Authorization") != `MediaBrowser Token="`+testKey+`"` {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if !ok {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	for k, v := range a.Headers {
		w.Header().Set(k, v)
	}
	w.WriteHeader(a.Status)
	_, _ = io.WriteString(w, a.Body)
}

// handlerTransport serves requests in process.
type handlerTransport struct{ h http.Handler }

func (t handlerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	t.h.ServeHTTP(rec, r)
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	return rec.Result(), nil
}

// inProcess is an adapter whose client reaches f in process, with one
// attempt per read so a fault answers at once.
func inProcess(t testing.TB, f *fakeJellyfin) *adapter {
	t.Helper()
	c, err := jellyapi.New("http://jellyfin.invalid:8096", masked.NewSecret(testKey),
		jellyapi.WithHTTPClient(&http.Client{Transport: handlerTransport{f}}), jellyapi.WithMaxAttempts(1),
		jellyapi.WithLogger(slog.New(slog.DiscardHandler)))
	if err != nil {
		t.Fatal(err)
	}
	return &adapter{c: c}
}

const serverID = "living-room"

// setOver is an active server Set holding a under serverID, over
// subflux's roots and the directory the nested Kids library is.
func setOver(t testing.TB, a *adapter, roots ...string) *mediaserver.Set {
	t.Helper()
	st, err := status.New(t.Context(), statustest.NewMemPersister())
	if err != nil {
		t.Fatal(err)
	}
	kind := mediaserver.AdapterKind{Type: "jellyfin", Schema: schema, New: func(mediaserver.Config, mediasource.Deps) (mediaserver.Adapter, error) { return a, nil }}
	read := func(context.Context) ([]string, []media.SourceID) { return slices.Clone(roots), nil }
	s, err := mediaserver.NewSet([]mediaserver.AdapterKind{kind}, []mediaserver.Config{{ID: serverID, Type: "jellyfin"}}, mediasource.Deps{}, st, read, servertest.Tree(append(slices.Clone(roots), "/media/movies/Kids/Film (2020)")...), nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Activate()
	t.Cleanup(func() { _ = s.Shutdown(context.Background()) })
	return s
}

func jellyfinConfig(id, url, key string) mediaserver.Config {
	vals, errs := schema.Decode(&yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Value: "url"},
		{Kind: yaml.ScalarNode, Value: url},
		{Kind: yaml.ScalarNode, Value: "api_key"},
		{Kind: yaml.ScalarNode, Value: key},
	}})
	if len(errs) > 0 {
		panic(fmt.Sprint(errs))
	}
	return mediaserver.Config{ID: id, Type: "jellyfin", Values: vals}
}

const (
	foldersLine = "GET /Library/VirtualFolders"
	updatedLine = "POST /Library/Media/Updated"
)

// refreshLine is the item refresh jellyapi sends for id.
func refreshLine(id string) string {
	return "POST /Items/" + id + "/Refresh?metadataRefreshMode=Default&imageRefreshMode=None&replaceAllMetadata=false&replaceAllImages=false"
}

// searchLine is the name search jellyapi sends for name in library lib.
func searchLine(lib, name string, kind jellyapi.ItemKind) string {
	return "GET /Items?Recursive=true&ParentId=" + lib + "&SearchTerm=" + strings.ReplaceAll(url.QueryEscape(name), "+", "%20") +
		"&IncludeItemTypes=" + string(kind) + "&Fields=Path&IsMissing=false&CollapseBoxSetItems=false"
}

// underLine is the episode listing jellyapi sends under the series id.
func underLine(id string) string {
	return "GET /Items?Recursive=true&ParentId=" + id + "&IncludeItemTypes=Episode&Fields=Path&IsMissing=false&CollapseBoxSetItems=false"
}

// byIDLine is the item read jellyapi sends for ids.
func byIDLine(ids ...string) string {
	return "GET /Items?Ids=" + strings.Join(ids, ",") + "&Fields=MediaStreams,MediaSources,Path&IsMissing=false&CollapseBoxSetItems=false"
}

// listing is a 200 listing answer to line holding rows, counted total.
func listing(t testing.TB, line string, total int, rows ...map[string]any) answer {
	t.Helper()
	if rows == nil {
		rows = []map[string]any{}
	}
	b, err := json.Marshal(map[string]any{"Items": rows, "TotalRecordCount": total, "StartIndex": 0})
	if err != nil {
		t.Fatal(err)
	}
	return answer{Request: line, Status: http.StatusOK, Headers: map[string]string{"Content-Type": "application/json; charset=utf-8"}, Body: string(b)}
}

// row is a listing row of an item of kind at p; a series is a folder.
func row(id, name string, kind jellyapi.ItemKind, p string) map[string]any {
	return map[string]any{"Id": id, "Name": name, "Type": string(kind), "Path": p, "IsFolder": kind == jellyapi.KindSeries}
}

// sourced is row with one media source at p holding streams.
func sourced(id, name string, kind jellyapi.ItemKind, p string, streams ...map[string]any) map[string]any {
	r := row(id, name, kind, p)
	r["MediaSources"] = []any{map[string]any{"Id": id, "Path": p, "MediaStreams": streams}}
	return r
}

// sidecar is an external subtitle stream at p.
func sidecar(index int, p, lang string) map[string]any {
	return map[string]any{"Type": "Subtitle", "Index": index, "IsExternal": true, "IsForced": false, "IsHearingImpaired": false, "Language": lang, "DisplayTitle": lang, "Path": p}
}

// id is the n-th test id, in Jellyfin's 32-hex form.
func id(n int) string { return fmt.Sprintf("%032x", 0xa00+n) }

func wantLog(t *testing.T, f *fakeJellyfin, want ...string) {
	t.Helper()
	if got := f.log(); !slices.Equal(got, want) {
		t.Errorf("requests\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
