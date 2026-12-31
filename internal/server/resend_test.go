package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/cplieger/go/httpwire/httpwiretest"
	"github.com/cplieger/subflux/internal/wirespec"
)

const (
	aSite     = `{"value":{"options":{"use_hash":false,"include_ai_translated":false,"include_machine_translated":false},"username":"me","languages":[],"priority":1,"enabled":true}}`
	there     = `"type":"sonarr","url":"http://sonarr","path_mappings":[],"enabled":true` // the source sonarr as it is stored
	otherSite = `{"value":{"options":{"use_hash":false,"include_ai_translated":false,"include_machine_translated":false},"username":"me","languages":[],"priority":2,"enabled":true}}`
)

// TestSentAgain: a write whose answer was lost and that comes a second time has
// one effect, and nobody else's write passes for it.
func TestSentAgain(t *testing.T) {
	off := func(body string) string { return strings.Replace(body, `"enabled":true`, `"enabled":false`, 1) }
	for name, c := range map[string]struct {
		method, target, body, change string
		reads                        []string
		remake                       string
	}{
		"save a source":         {method: http.MethodPut, target: "/api/sources/sonarr", body: `{` + there + `}`, change: `{` + off(there) + `}`, reads: []string{"/api/sources/sonarr"}},
		"save a site":           {method: http.MethodPut, target: "/api/sites/asite", body: aSite, change: otherSite, reads: []string{"/api/sites/asite"}},
		"save a media server":   {method: http.MethodPut, target: "/api/media-servers/home", body: `{` + films + `}`, change: `{` + off(films) + `}`, reads: []string{"/api/media-servers/home"}},
		"remove a source":       {method: http.MethodDelete, target: "/api/sources/sonarr", change: `{` + off(there) + `}`, reads: []string{"/api/sources/sonarr"}, remake: `{"id":"sonarr","api_key":"k",` + there + `}`},
		"remove a server":       {method: http.MethodDelete, target: "/api/media-servers/home", change: `{` + off(films) + `}`, reads: []string{"/api/media-servers/home"}, remake: `{"id":"home","api_key":"k",` + films + `}`},
		"create a source":       {method: http.MethodPost, target: "/api/sources", body: `{"id":"tv","api_key":"k",` + tv + `}`, change: `{"id":"tv","api_key":"k",` + off(tv) + `}`, reads: []string{"/api/sources"}},
		"create a media server": {method: http.MethodPost, target: "/api/media-servers", body: `{"id":"more","api_key":"k",` + films + `}`, change: `{"id":"more","api_key":"k",` + off(films) + `}`, reads: []string{"/api/media-servers"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			if status, e := r.call("media_servers.create", http.MethodPost, "/api/media-servers", `{"id":"home","api_key":"k",`+films+`}`, nil, "Idempotency-Key", key(1)); status != http.StatusCreated {
				t.Fatalf("a media server = %d %s", status, e.Code)
			}
			w := &httpwiretest.Rewrite{
				Start: r.start, Write: request(t, c.method, c.target, c.body),
				Other: func(q *http.Request) *http.Request {
					q = q.Clone(q.Context())
					q.Header.Set("X-Caller", "key-2")
					return q
				},
			}
			for _, at := range c.reads {
				w.Reads = append(w.Reads, request(t, http.MethodGet, at, ""))
			}
			change := c.method
			if change == http.MethodDelete {
				change = http.MethodPut
				w.Remake = request(t, http.MethodPost, c.target[:strings.LastIndex(c.target, "/")], c.remake)
			}
			w.Change = request(t, change, c.target, c.change)
			httpwiretest.Resend(t, w)
		})
	}
}

// TestTimingSentAgain is TestSentAgain for the timing of a file, whose tag stands
// in its version.
func TestTimingSentAgain(t *testing.T) {
	r := newRig(t)
	target := "/api/instances/" + r.beside().String() + "/files/1.en.srt/timing"
	seen := r.version()
	save := func(body, version, caller string) (doc wirespec.FileDoc, status int) {
		status, _ = r.call("files.timing.save", http.MethodPut, target, `{"timing":`+body+`}`, &doc, "If-Match", `"`+version+`"`, "X-Caller", caller)
		return doc, status
	}
	const later, more = `{"kind":"shift","ms":1500}`, `{"kind":"shift","ms":2500}`
	first, status := save(later, seen, "key-1")
	if status != http.StatusOK {
		t.Fatalf("the save = %d", status)
	}
	if again, status := save(later, seen, "key-1"); status != http.StatusOK || again.Version != first.Version {
		t.Errorf("sent again = %d %+v, want what the first one left", status, again)
	}
	if _, status := save(more, seen, "key-1"); status != http.StatusPreconditionFailed {
		t.Errorf("another timing under the old version = %d, want 412", status)
	}
	if _, status := save(later, seen, "key-2"); status != http.StatusPreconditionFailed {
		t.Errorf("the same from another caller = %d, want 412", status)
	}
	if _, status := save(more, string(first.Version), "key-2"); status != http.StatusOK {
		t.Fatalf("the next save = %d", status)
	}
	if _, status := save(later, seen, "key-1"); status != http.StatusPreconditionFailed {
		t.Errorf("sent again after somebody else's = %d, want 412", status)
	}
}
