package server_test

import (
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/keygate"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/wirespec"
)

const tv = `"type":"sonarr","url":"http://sonarr:8989","path_mappings":[{"from":"/tv","to":"/media/tv"}],"enabled":true`

// wantField holds a refused save to one field and its code.
func wantField(t *testing.T, what string, got int, fields []string, want string) {
	t.Helper()
	if got != http.StatusUnprocessableEntity && got != http.StatusBadRequest || len(fields) != 1 || fields[0] != want {
		t.Errorf("%s: %d at %q, want it refused at %s", what, got, fields, want)
	}
}

// asOwner are the headers of an owner who has just signed in, where the rig's caller is one.
var asOwner = []string{"X-Session", "1", "Account-Expect", `"` + ownersHint + `"`}

func (r *rig) refusedAt(row, method, target, body string, header ...string) (status int, fields []string) {
	r.t.Helper()
	status, e := r.call(row, method, target, body, nil, header...)
	if e.Message == "" {
		r.t.Errorf("%s = %d %s with no message", row, status, e.Code)
	}
	for _, f := range e.Fields {
		fields = append(fields, f.Path+" "+string(f.Code))
	}
	return status, fields
}

func TestSourceFromFirstToLast(t *testing.T) {
	r := newRig(t)
	var added, again wirespec.AddedDoc
	add := func(body, key string, out any) (int, errcode.Code) {
		status, e := r.call("sources.create", http.MethodPost, "/api/sources", body, out, "Idempotency-Key", key)
		return status, e.Code
	}
	first := `{"id":"tv","api_key":"secret-one",` + tv + `}`
	if status, code := add(first, key(1), &added); status != http.StatusCreated || added.ID != "tv" || added.Tag == "" {
		t.Fatalf("add = %d %s %+v", status, code, added)
	}
	if status, code := add(first, key(1), &again); status != http.StatusCreated || again != added {
		t.Errorf("the same request again = %d %s %+v, want the first answer", status, code, again)
	}
	got := get[wirespec.SourceSettingsDoc](r, "sources.get", "/api/sources/tv")
	want := wirespec.SourceSettingsDoc{
		ID: "tv", Tag: added.Tag, APIKey: "usable",
		Type: "sonarr", URL: "http://sonarr:8989", PathMappings: wirespec.PathMappings{{From: "/tv", To: "/media/tv"}}, Enabled: true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("get = %+v, want %+v", got, want)
	}

	status, e := r.call("sources.save", http.MethodPut, "/api/sources/tv", `{`+strings.Replace(tv, "true", "false", 1)+`}`, &got, "If-Match", `"`+added.Tag+`"`)
	if status != http.StatusOK || got.Enabled || got.APIKey != "usable" || got.Tag == added.Tag {
		t.Errorf("save without a key = %d %s %+v, want it off, its key kept, and a new tag", status, e.Code, got)
	}
	if status, e := r.call("sources.save", http.MethodPut, "/api/sources/tv", `{`+tv+`}`, nil, "If-Match", `"`+added.Tag+`"`); status != http.StatusPreconditionFailed || e.Code != "stale_version" {
		t.Errorf("save under the old tag = %d %s", status, e.Code)
	}
	both := `{"type":"sonarr","url":"http://elsewhere:8989","path_mappings":[],"enabled":true}`
	at, fields := r.refusedAt("sources.save", http.MethodPut, "/api/sources/tv", both, "If-Match", `"`+got.Tag+`"`)
	wantField(t, "another address with other paths", at, fields, "path_mappings address_first")

	if status, e := r.call("sources.delete", http.MethodDelete, "/api/sources/tv", "", nil, "If-Match", `"`+got.Tag+`"`); status != http.StatusNoContent {
		t.Errorf("delete = %d %s", status, e.Code)
	}
	for _, c := range []struct{ row, method, body string }{{"sources.get", http.MethodGet, ""}, {"sources.save", http.MethodPut, `{` + tv + `}`}, {"sources.delete", http.MethodDelete, ""}} {
		var header []string
		if c.method != http.MethodGet {
			header = []string{"If-Match", `"` + got.Tag + `"`}
		}
		if status, e := r.call(c.row, c.method, "/api/sources/tv", c.body, nil, header...); status != http.StatusNotFound || e.Code != "source_unknown" {
			t.Errorf("%s of one that is gone = %d %s, want 404 source_unknown", c.row, status, e.Code)
		}
	}
}

func TestSourceRefusals(t *testing.T) {
	r := newRig(t)
	n := 10
	for name, c := range map[string]struct{ body, at string }{
		"a name taken":       {`{"id":"sonarr","api_key":"k",` + tv + `}`, "id duplicate"},
		"a name for no path": {`{"id":"Tv Shows","api_key":"k",` + tv + `}`, "id malformed"},
		"no key":             {`{"id":"tv","api_key":"",` + tv + `}`, "api_key required"},
		"a key of no form":   {`{"id":"tv","api_key":"bad",` + tv + `}`, "api_key malformed"},
		"no address":         {`{"id":"tv","api_key":"k",` + strings.Replace(tv, "http://sonarr:8989", "", 1) + `}`, "url required"},
		"a password in it":   {`{"id":"tv","api_key":"k",` + strings.Replace(tv, "sonarr:8989", "me:pw@sonarr", 1) + `}`, "url malformed"},
		"a path of no root":  {`{"id":"tv","api_key":"k",` + strings.Replace(tv, `"/tv"`, `"tv"`, 1) + `}`, "path_mappings[0].from malformed"},
	} {
		t.Run(name, func(t *testing.T) {
			n++
			at, fields := r.refusedAt("sources.create", http.MethodPost, "/api/sources", c.body, "Idempotency-Key", key(n))
			wantField(t, name, at, fields, c.at)
		})
	}
}

// TestTriedAddressInTheLog: the log says who sent a key where, and nothing of the
// address' path, which can hold a secret of a proxy.
func TestTriedAddressInTheLog(t *testing.T) {
	r := newRig(t)
	var doc wirespec.TestDoc
	if status, e := r.call("sources.test", http.MethodPost, "/api/sources/test", `{"api_key":"typed",`+strings.Replace(tv, "sonarr:8989", "sonarr:8989/s3cret/base", 1)+`}`, &doc); status != http.StatusOK {
		t.Fatalf("test = %d %s %+v", status, e.Code, e.Fields)
	}
	at, _ := r.logs.AttrValue("connection.test.started", "address")
	by, _ := r.logs.AttrValue("connection.test.started", "by")
	if at != "http://sonarr:8989" || by != "somebody" {
		t.Errorf("the log says %q by %q, want the host and who", at, by)
	}
}

func TestSourceTest(t *testing.T) {
	r := newRig(t)
	r.caller.Heads = true
	try := func(body string) (doc wirespec.TestDoc) {
		t.Helper()
		if status, e := r.call("sources.test", http.MethodPost, "/api/sources/test", body, &doc, asOwner...); status != http.StatusOK {
			t.Fatalf("test = %d %s %+v", status, e.Code, e.Fields)
		}
		return doc
	}
	if got := try(`{"api_key":"typed",` + tv + `}`); !got.OK || got.Message != "" || r.asked.Load().APIKey.Reveal() != "typed" {
		t.Errorf("a new one that answers: %+v with the key %q", got, r.asked.Load().APIKey.Reveal())
	}
	if got := try(`{"id":"sonarr",` + tv + `}`); !got.OK || r.asked.Load().APIKey.Reveal() != "key" || r.asked.Load().URL != "http://sonarr:8989" {
		t.Errorf("a stored one at another address: %+v, asked at %s with %q; want the typed address and the stored key", got, r.asked.Load().URL, r.asked.Load().APIKey.Reveal())
	}
	r.source.Fail("Probe", &mediasource.SourceError{Cause: mediasource.Unauthorized, Err: errStranger{}})
	if got := try(`{"api_key":"typed",` + tv + `}`); got.OK || got.Reason != wirespec.TestUnauthorized || got.Message == "" || strings.Contains(got.Message, "typed") {
		t.Errorf("one that refuses the key: %+v, want why in subflux's own words", got)
	}
	at, fields := r.refusedAt("sources.test", http.MethodPost, "/api/sources/test", `{`+tv+`}`)
	wantField(t, "no key", at, fields, "api_key required")
	if status, e := r.call("sources.test", http.MethodPost, "/api/sources/test", `{"id":"other",`+tv+`}`, nil); status != http.StatusNotFound || e.Code != "source_unknown" {
		t.Errorf("the key of a source there is not = %d %s", status, e.Code)
	}
	if rows, err := r.db.Sources(t.Context()); err != nil || len(rows) != 2 {
		t.Errorf("%d sources are stored, %v; want the two there were", len(rows), err)
	}
}

// errStranger is an answer that repeats the key it got.
type errStranger struct{}

func (errStranger) Error() string { return "the key typed is wrong" }

const films = `"type":"plex","url":"http://plex:32400","path_mappings":[],"enabled":true`

func TestMediaServerFromFirstToLast(t *testing.T) {
	r := newRig(t)
	var added wirespec.AddedDoc
	body := `{"id":"home","api_key":"secret-one",` + films + `}`
	if status, e := r.call("media_servers.create", http.MethodPost, "/api/media-servers", body, &added, "Idempotency-Key", key(3)); status != http.StatusCreated || added.ID != "home" {
		t.Fatalf("add = %d %s %+v", status, e.Code, added)
	}
	want := wirespec.ServerSettingsDoc{ID: "home", Tag: added.Tag, APIKey: "usable", Type: "plex", URL: "http://plex:32400", PathMappings: wirespec.PathMappings{}, Enabled: true}
	got := get[wirespec.ServerSettingsDoc](r, "media_servers.get", "/api/media-servers/home")
	if !reflect.DeepEqual(got, want) {
		t.Errorf("get = %+v, want %+v", got, want)
	}
	if status, e := r.call("media_servers.save", http.MethodPut, "/api/media-servers/home", `{`+strings.Replace(films, "true", "false", 1)+`}`, &got, "If-Match", `"`+added.Tag+`"`); status != http.StatusOK || got.Enabled || got.APIKey != "usable" {
		t.Errorf("save = %d %s %+v, want it off and its key kept", status, e.Code, got)
	}
	at, fields := r.refusedAt("media_servers.save", http.MethodPut, "/api/media-servers/home", `{`+strings.Replace(films, "plex", "jellyfin", 1)+`}`, "If-Match", `"`+got.Tag+`"`)
	wantField(t, "another program", at, fields, "type enum")
	if all := get[httpwire.List[wirespec.MediaServerDoc]](r, "media_servers.list", "/api/media-servers").Items; len(all) != 1 || all[0].ID != "home" || all[0].Enabled {
		t.Errorf("all = %+v, want the one, off", all)
	}
	if status, e := r.call("media_servers.delete", http.MethodDelete, "/api/media-servers/home", "", nil, "If-Match", `"`+got.Tag+`"`); status != http.StatusNoContent {
		t.Errorf("delete = %d %s", status, e.Code)
	}
	if status, e := r.call("media_servers.get", http.MethodGet, "/api/media-servers/home", "", nil); status != http.StatusNotFound || e.Code != "media_server_unknown" {
		t.Errorf("get of one that is gone = %d %s", status, e.Code)
	}
}

func TestMediaServerTest(t *testing.T) {
	r := newRig(t)
	try := func() (doc wirespec.TestDoc) {
		t.Helper()
		if status, e := r.call("media_servers.test", http.MethodPost, "/api/media-servers/test", `{"api_key":"typed",`+films+`}`, &doc); status != http.StatusOK {
			t.Fatalf("test = %d %s %+v", status, e.Code, e.Fields)
		}
		return doc
	}
	if got := try(); !got.OK || r.askedServer.Load().APIKey.Reveal() != "typed" {
		t.Errorf("one that answers: %+v", got)
	}
	r.unread = []media.SourceID{sonarr}
	if got := try(); !got.OK || got.Message == "" {
		t.Errorf("one that answers while no source has told its folders: %+v, want it said", got)
	}
	r.unread = nil
	r.serverFails = mediaserver.Classified(mediaserver.CauseStatus, http.StatusUnauthorized, true, errStranger{})
	if got := try(); got.OK || got.Reason != wirespec.TestUnauthorized || strings.Contains(got.Message, "typed") {
		t.Errorf("one that refuses the key: %+v, want why in subflux's own words", got)
	}
}

// TestTestedKeyIsSentAgain: a test that passes at the stored address lets a refused key be
// sent again, and one at another address says nothing about it.
func TestTestedKeyIsSentAgain(t *testing.T) {
	r := newRig(t)
	r.caller.Heads = true
	row, _, err := r.db.Source(t.Context(), sonarr)
	if err != nil {
		t.Fatal(err)
	}
	k, err := r.keys.Key(t.Context(), mediasource.KeyKind, string(sonarr), row.APIKey)
	if err != nil {
		t.Fatal(err)
	}
	waits := func() bool {
		return keygate.Waits(k.Call(t.Context(), func() error { return nil }))
	}
	_ = k.Call(t.Context(), func() error { return &mediasource.SourceError{Cause: mediasource.Unauthorized} })
	probedAt := func() time.Time {
		snap, _ := r.working.Snapshot(sonarr)
		return snap.ProbedAt
	}
	before := probedAt()
	for _, c := range []struct {
		address string
		want    bool
	}{{"http://elsewhere", true}, {row.URL, false}} {
		var doc wirespec.TestDoc
		body := `{"id":"sonarr",` + strings.Replace(tv, "http://sonarr:8989", c.address, 1) + `}`
		if status, e := r.call("sources.test", http.MethodPost, "/api/sources/test", body, &doc, asOwner...); status != http.StatusOK || !doc.OK {
			t.Fatalf("test at %s = %d %s %+v", c.address, status, e.Code, doc)
		}
		if waits() != c.want {
			t.Errorf("after a test at %s the key waits: %v, want %v", c.address, !c.want, c.want)
		}
		for end := time.Now().Add(5 * time.Second); !c.want && probedAt().Equal(before); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("the source was not asked again within 5 s")
			}
		}
	}
}

// TestTestedServerIsAsked: a test that passes at the stored address asks the media server
// at once, so that its condition ends.
func TestTestedServerIsAsked(t *testing.T) {
	r := newRig(t)
	r.serverFails = mediaserver.Classified(mediaserver.CauseStatus, http.StatusUnauthorized, true, errStranger{})
	r.active.Servers = r.servers(r.status)
	r.active.Servers.Activate()
	_ = r.active.Servers.Ping(t.Context(), "plex")
	wrong := func() bool {
		snap, _ := r.status.Snapshot()
		return slices.ContainsFunc(snap.Conditions, func(c health.Condition) bool { return c.ID == "plex" })
	}
	if !wrong() {
		t.Fatal("no condition for a refused key")
	}
	r.serverFails = nil
	var doc wirespec.TestDoc
	if status, e := r.call("media_servers.create", http.MethodPost, "/api/media-servers", `{"id":"plex","api_key":"typed",`+films+`}`, nil, "Idempotency-Key", key(4)); status != http.StatusCreated {
		t.Fatalf("add = %d %s", status, e.Code)
	}
	if status, e := r.call("media_servers.test", http.MethodPost, "/api/media-servers/test", `{"id":"plex",`+films+`}`, &doc); status != http.StatusOK || !doc.OK {
		t.Fatalf("test = %d %s %+v", status, e.Code, doc)
	}
	for end := time.Now().Add(5 * time.Second); wrong(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the condition stands 5 s after a test that passed")
		}
	}
}

// TestStoredKeyStaysAtItsAddress: a program cannot send a stored key to another address, by a
// save or by a test. With the key in the call it can.
func TestStoredKeyStaysAtItsAddress(t *testing.T) {
	r := newRig(t)
	var source, media wirespec.AddedDoc
	if status, e := r.call("sources.create", http.MethodPost, "/api/sources", `{"id":"tv","api_key":"secret-one",`+tv+`}`, &source, "Idempotency-Key", key(1)); status != http.StatusCreated {
		t.Fatalf("add a source = %d %s", status, e.Code)
	}
	if status, e := r.call("media_servers.create", http.MethodPost, "/api/media-servers", `{"id":"home","api_key":"secret-two",`+films+`}`, &media, "Idempotency-Key", key(2)); status != http.StatusCreated {
		t.Fatalf("add a media server = %d %s", status, e.Code)
	}
	moved := func(settings string) string {
		at := strings.Index(settings, `"url":"`) + len(`"url":"`)
		return settings[:at] + "http://elsewhere.test:1" + settings[at+strings.Index(settings[at:], `"`):]
	}
	for _, c := range []struct{ row, method, target, with, settings, tag string }{
		{"sources.test", http.MethodPost, "/api/sources/test", `"id":"tv",`, tv, ""},
		{"sources.save", http.MethodPut, "/api/sources/tv", "", tv, source.Tag},
		{"media_servers.test", http.MethodPost, "/api/media-servers/test", `"id":"home",`, films, ""},
		{"media_servers.save", http.MethodPut, "/api/media-servers/home", "", films, media.Tag},
	} {
		var header []string
		if c.tag != "" {
			header = []string{"If-Match", `"` + c.tag + `"`}
		}
		if c.tag != "" {
			if status, e := r.call(c.row, c.method, c.target, `{`+moved(c.settings)+`}`, nil, "If-Match", `"an-old-tag"`); status != http.StatusPreconditionFailed {
				t.Errorf("%s of an old form = %d %s, want stale_version and no word of the key", c.row, status, e.Code)
			}
		}
		at, fields := r.refusedAt(c.row, c.method, c.target, `{`+c.with+moved(c.settings)+`}`, header...)
		wantField(t, c.row+" of the stored key at another address", at, fields, "api_key required")
		if status, e := r.call(c.row, c.method, c.target, `{`+c.with+`"api_key":"secret-new",`+moved(c.settings)+`}`, nil, header...); status != http.StatusOK {
			t.Errorf("%s with its key = %d %s %+v, want it taken", c.row, status, e.Code, e.Fields)
		}
	}
}
