package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/go/errcode"
	"github.com/cplieger/go/httpserver/v3"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/httpwire/httpwiretest"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/server"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/statedb/statedbtest"
	"github.com/cplieger/subflux/internal/wirespec"
	"go.yaml.in/yaml/v4"
)

const sonarr, radarr media.SourceID = "sonarr", "radarr"

// everyone admits each request as one API key.
type everyone struct{}

func (everyone) Admit(r *http.Request, _ string, _ httpwire.Access, _ bool) httpwire.Admission {
	return httpwire.Admitted(r.Context(), httpwire.KeyPrincipal("key-1", nil), "api_key")
}

func (everyone) Codes(httpwire.Access) []errcode.Code { return nil }

// unhurried lets every key call as often as it likes.
type unhurried struct{}

func (unhurried) Take(string) (time.Duration, bool) { return 0, true }

// rig serves the bound calls over a real store.
type rig struct {
	t   *testing.T
	db  *statedb.Store
	api *httpwire.API
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{t: t, db: statedbtest.Open(t)}
	api, err := httpwire.New(served(), server.Bindings(server.Deps{Store: r.db}), httpwire.WithSchema([]byte("{}")), httpwire.WithGuard(everyone{}),
		httpwire.WithCursorOwner(func(httpwire.Principal) string { return "1" }), httpwire.WithKeyRate(unhurried{}))
	if err != nil {
		t.Fatal(err)
	}
	r.api = api
	r.must(r.db.Activate(t.Context(), statedb.Activation{Languages: wanted(t, "en"), Sources: []media.SourceID{radarr, sonarr}}))
	return r
}

// bound are the rows that have a call, until the server serves the whole table.
var bound = []string{"library.roots", "library.root.get", "library.items", "library.unidentified", "history.list", "instances.set_lock"}

// served is the table with the bound rows alone.
func served() *httpwire.Table {
	tbl := wirespec.Table()
	tbl.Adapters = nil
	tbl.Endpoints = slices.DeleteFunc(tbl.Endpoints, func(ep httpwire.Endpoint) bool { return !slices.Contains(bound, ep.Name) })
	tbl.Areas = slices.DeleteFunc(tbl.Areas, func(a httpwire.Area) bool {
		return !slices.ContainsFunc(tbl.Endpoints, func(ep httpwire.Endpoint) bool { return strings.HasPrefix(ep.Name, a.Name+".") })
	})
	return tbl
}

func (r *rig) must(err error) {
	r.t.Helper()
	if err != nil {
		r.t.Fatal(err)
	}
}

// report is a whole read of src that finds root with items.
func (r *rig) report(src media.SourceID, root mediasource.Root, items ...mediasource.Item) {
	r.t.Helper()
	read := r.db.BeginRead(src, statedb.Scope{})
	_, err := read.Report(r.t.Context(), &root, items)
	r.must(err)
	r.must(read.End(r.t.Context(), statedb.End{}))
}

// call sends one request, holds the answer to the row's declared shape and
// decodes a success into out.
func (r *rig) call(row, method, target, body string, out any) (status int, e httpwire.Envelope) {
	r.t.Helper()
	req := func() *http.Request {
		q := httptest.NewRequestWithContext(r.t.Context(), method, target, strings.NewReader(body))
		if body != "" {
			q.Header.Set("Content-Type", "application/json")
		}
		if method != http.MethodGet {
			tbl := wirespec.Table()
			q.Header.Set("Wire-Version", tbl.Version.String())
			q = q.WithContext(httpserver.WithTestAuthorityCovering(q.Context(), q.Host, tbl.CredentialNames()))
		}
		return q
	}
	httpwiretest.Contract(r.t, r.api, []httpwiretest.Case{{Row: row, Request: req()}})
	rec := httptest.NewRecorder()
	r.api.ServeHTTP(rec, req())
	if rec.Code >= http.StatusBadRequest {
		e, err := httpwire.DecodeEnvelope(rec.Body.Bytes())
		r.must(err)
		return rec.Code, e
	}
	if out != nil {
		r.must(json.Unmarshal(rec.Body.Bytes(), out))
	}
	return rec.Code, e
}

// get is a call that must succeed.
func get[D any](r *rig, row, target string) (doc D) {
	r.t.Helper()
	if status, e := r.call(row, http.MethodGet, target, "", &doc); status != http.StatusOK {
		r.t.Fatalf("GET %s = %d %s %q", target, status, e.Code, e.Message)
	}
	return doc
}

func wanted(t *testing.T, langs ...string) language.Policy {
	t.Helper()
	var n yaml.Node
	if err := yaml.Unmarshal([]byte("default:\n  - tag: "+strings.Join(langs, "\n  - tag: ")+"\n"), &n); err != nil {
		t.Fatal(err)
	}
	p, faults := language.ParsePolicy(n.Content[0])
	if len(faults) > 0 {
		t.Fatal(faults)
	}
	return p
}

func series(native, title string, tvdb uint64) mediasource.Root {
	return mediasource.Root{
		Native: mediasource.NativeRef{ID: mediasource.NativeID(native), Kind: media.Episode}, Title: title, Year: 2020, Link: "https://sonarr.example/series/" + native,
		External: media.ExternalIDs{TVDB: tvdb}, Scheme: media.TVDB,
	}
}

// episode is number e of season 1, in a file at video unless that is "".
func episode(e int, video string) mediasource.Item {
	n := media.Numbering{Scheme: media.TVDB, Season: 1, Episode: e}
	it := mediasource.Item{Native: mediasource.NativeID(fmt.Sprint(e)), Title: fmt.Sprintf("Episode %d", e), AirDate: "2020-01-02", VideoPath: video, Numbering: n, SeriesNumbering: n}
	if video != "" {
		it.Variant, it.ReleaseName = mediasource.NativeID("f"+fmt.Sprint(e)), path.Base(video)
	}
	return it
}

func english(t *testing.T) language.Tag {
	t.Helper()
	tag, ok := language.Parse("en")
	if !ok {
		t.Fatal("en is no tag")
	}
	return tag
}

func keyOf(t *testing.T, text string) media.Key {
	t.Helper()
	k, err := media.ParseKey(text)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

var _ httpwire.Guard = everyone{}
