package mediaserver_test

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"sync"
	"testing"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
	"go.yaml.in/yaml/v4"
)

var fakeSchema = formschema.Schema{Fields: []formschema.Field{
	{Key: "url", Kind: formschema.String, Required: true},
	{Key: "token", Kind: formschema.Secret},
}}

// The default layout: subflux's one root /m/movies, which the server's one
// library folder /srv/movies pairs with.
const (
	localMovie  = "/m/movies/Film/Film.mkv"
	serverMovie = "/srv/movies/Film/Film.mkv"
)

// fake is a scripted server: its library folders, labels by server path,
// and the targets it was asked to refresh. A nil func answers from libs
// (one library at /srv/movies when nil) and byPath, or success.
type fake struct {
	folders func(ctx context.Context) ([]mediaserver.Folder, error)
	refresh func(ctx context.Context, t mediaserver.Target) error
	labels  func(ctx context.Context, t mediaserver.Target) ([]mediaserver.Label, error)
	byPath  map[string][]mediaserver.Label

	mu        sync.Mutex
	libs      []mediaserver.Folder
	refreshed []string
	reads     int
}

var _ mediaserver.Adapter = (*fake)(nil)

// setLibs makes the server's library folders paths, each its own library.
func (f *fake) setLibs(paths ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.libs = nil
	for i, p := range paths {
		f.libs = append(f.libs, mediaserver.Folder{Path: mediaserver.ServerText(p), Library: "lib" + string(rune('a'+i))})
	}
}

func (f *fake) Folders(ctx context.Context) ([]mediaserver.Folder, error) {
	f.mu.Lock()
	f.reads++
	libs := slices.Clone(f.libs)
	f.mu.Unlock()
	if f.folders != nil {
		return f.folders(ctx)
	}
	if libs == nil {
		libs = []mediaserver.Folder{{Path: "/srv/movies", Library: "liba"}}
	}
	return libs, nil
}

func (f *fake) Refresh(ctx context.Context, t mediaserver.Target) error {
	f.mu.Lock()
	f.refreshed = append(f.refreshed, t.Path.Unredacted())
	f.mu.Unlock()
	if f.refresh != nil {
		return f.refresh(ctx, t)
	}
	return nil
}

func (f *fake) Labels(ctx context.Context, t mediaserver.Target) ([]mediaserver.Label, error) {
	if f.labels != nil {
		return f.labels(ctx, t)
	}
	return slices.Clone(f.byPath[t.Path.Unredacted()]), nil
}

// calls lists the server paths Refresh was asked for.
func (f *fake) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.refreshed)
}

// folderReads counts the Folders reads.
func (f *fake) folderReads() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads
}

var errBadURL = errtext.New("the url must be an absolute http or https URL")

// fakeKind answers adapters[cfg.ID] from New, refusing a url of "bad".
func fakeKind(adapters map[string]*fake) mediaserver.AdapterKind {
	return mediaserver.AdapterKind{Type: "fake", Schema: fakeSchema, New: func(cfg mediaserver.Config, _ mediasource.Deps) (mediaserver.Adapter, error) {
		if cfg.Values.String("url") == "bad" {
			return nil, errBadURL
		}
		if a, ok := adapters[cfg.ID]; ok {
			return a, nil
		}
		return &fake{}, nil
	}}
}

func newStore(t testing.TB) *status.Store {
	t.Helper()
	st, err := status.New(t.Context(), statustest.NewMemPersister())
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func cfg(id, url string, maps ...mediasource.PathMapping) mediaserver.Config {
	return cfgToken(id, url, "", maps...)
}

// cfgToken is cfg with token as its Secret value.
func cfgToken(id, url, token string, maps ...mediasource.PathMapping) mediaserver.Config {
	vals, errs := fakeSchema.Decode(&yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Value: "url"},
		{Kind: yaml.ScalarNode, Value: url},
		{Kind: yaml.ScalarNode, Value: "token"},
		{Kind: yaml.ScalarNode, Value: token},
	}})
	if len(errs) > 0 {
		panic(errs)
	}
	return mediaserver.Config{ID: id, Type: "fake", Values: vals, PathMappings: maps}
}

// roots is subflux's media roots as the Set reads them, changeable while it
// runs.
type roots struct {
	mu      sync.Mutex
	list    []string
	unknown []media.SourceID
}

func rootsOf(list ...string) *roots { return &roots{list: list} }

func (r *roots) set(list []string, unknown ...media.SourceID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.list, r.unknown = list, unknown
}

func (r *roots) read(context.Context) ([]string, []media.SourceID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.list), slices.Clone(r.unknown)
}

// env is what a test Set is built over.
type env struct {
	st    *status.Store
	roots *roots
	dir   mediaserver.Dir
}

func newEnv(t testing.TB, list ...string) *env {
	t.Helper()
	if len(list) == 0 {
		list = []string{"/m/movies"}
	}
	return &env{st: newStore(t), roots: rootsOf(list...), dir: mediaserver.OSDir}
}

// set builds a Set over e with prev as its predecessor, unactivated.
func (e *env) set(t testing.TB, adapters map[string]*fake, prev *mediaserver.Set, cfgs ...mediaserver.Config) *mediaserver.Set {
	t.Helper()
	s, err := mediaserver.NewSet([]mediaserver.AdapterKind{fakeKind(adapters)}, cfgs, mediasource.Deps{}, e.st, e.roots.read, e.dir, prev)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Shutdown(context.Background()) })
	return s
}

// active builds and activates a Set over e.
func (e *env) active(t testing.TB, adapters map[string]*fake, prev *mediaserver.Set, cfgs ...mediaserver.Config) *mediaserver.Set {
	t.Helper()
	s := e.set(t, adapters, prev, cfgs...)
	s.Activate()
	return s
}

// newSet is an active Set over the default layout.
func newSet(t testing.TB, st *status.Store, adapters map[string]*fake, cfgs ...mediaserver.Config) *mediaserver.Set {
	t.Helper()
	e := newEnv(t)
	e.st = st
	return e.active(t, adapters, nil, cfgs...)
}

// alert answers the server's media_server state and whether it is raised.
func alert(st *status.Store, id string) (string, bool) {
	snap, _ := st.Snapshot()
	i := slices.IndexFunc(snap.Conditions, func(c health.Condition) bool {
		return c.Code == string(status.CodeMediaServer) && c.ID == id
	})
	if i < 0 {
		return "", false
	}
	state, _ := snap.Conditions[i].Facts.Text(status.FactState)
	return state, true
}

// serverErr answers err's *ServerError, failing the test when it is none.
func serverErr(t testing.TB, err error) *mediaserver.ServerError {
	t.Helper()
	se, ok := errors.AsType[*mediaserver.ServerError](err)
	if !ok {
		t.Fatalf("error %v (%T), want a *mediaserver.ServerError", err, err)
	}
	return se
}

// errDir is Dir over the local file system, with the errors in errs
// answered for their paths.
type errDir struct{ errs map[string]error }

func (d errDir) ReadDir(name string) ([]fs.DirEntry, error) {
	if err := d.errs[name]; err != nil {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: err}
	}
	return mediaserver.OSDir.ReadDir(name)
}

func (errDir) Stat(name string) (fs.FileInfo, error) { return mediaserver.OSDir.Stat(name) }

func parseYAML(t testing.TB, doc string) *yaml.Node {
	t.Helper()
	var n yaml.Node
	if err := yaml.Unmarshal([]byte(doc), &n); err != nil {
		t.Fatal(err)
	}
	if len(n.Content) == 0 {
		return nil
	}
	return n.Content[0]
}

func errorAt(errs []formschema.FieldError, path string) (string, bool) {
	i := slices.IndexFunc(errs, func(e formschema.FieldError) bool { return e.Path == path })
	if i < 0 {
		return "", false
	}
	return errs[i].Message, true
}
