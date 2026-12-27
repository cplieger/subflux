package server_test

import (
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/wirespec"
)

func TestCandidates(t *testing.T) {
	r := newRig(t)
	r.report(sonarr, series("7", "Ex", 1), episode(1, r.file("Ex.S01E01.1080p.WEB-DL-GRP.mkv", "video")))
	rows, err := r.db.Copies(t.Context(), keyOf(t, "tvdb-1-s01e01"))
	r.must(err)
	at := media.Numbering{Scheme: media.TVDB, Season: 1, Episode: 1}
	r.found = []provider.Candidate{{Ref: provider.NewRef("1"), Lang: english(t), Release: "Ex.S01E01.1080p.WEB-DL-GRP", Title: "Ex", MatchedBy: rank.ID, MatchedID: media.TVDB, Covers: []media.Numbering{at}}}
	target := "/api/instances/" + rows[0].Inst.String() + "/candidates"
	var got wirespec.CandidateList
	before := time.Now()
	if status, e := r.call("instances.candidates", http.MethodPost, target, `{"target":"en"}`, &got); status != http.StatusOK {
		t.Fatalf("the search: %d %s %q", status, e.Code, e.Message)
	}
	if len(got.Items) != 1 || got.Items[0].Handle == "" || got.Items[0].Release != r.found[0].Release || got.Items[0].LangName != "English" || got.Items[0].Fit != rank.SameRelease || got.Items[0].Provider != "asite" {
		t.Errorf("what it found: %+v", got.Items)
	}
	if want := []wirespec.ProviderAnswerDoc{{Provider: "asite", Answer: search.Answered, Count: 1, Credit: &wirespec.CreditDoc{Text: "Found by A Site", URL: "https://example.test/"}}}; !reflect.DeepEqual(got.Providers, want) {
		t.Errorf("who answered: %+v, want %+v", got.Providers, want)
	}
	if left := got.Until.Sub(before); left < 15*time.Minute-time.Second || left > 16*time.Minute {
		t.Errorf("the handles end in %v, want 15 minutes", left)
	}
	for _, c := range []struct {
		target, body, code string
		status             int
	}{
		{"/api/instances/99/candidates", `{"target":"en"}`, "instance_unknown", http.StatusNotFound}, {target, `{"target":"fr"}`, "target_unconfigured", http.StatusUnprocessableEntity},
	} {
		if status, e := r.call("instances.candidates", http.MethodPost, c.target, c.body, nil); status != c.status || string(e.Code) != c.code {
			t.Errorf("%s %s = %d %s, want %d %s", c.target, c.body, status, e.Code, c.status, c.code)
		}
	}
	r.active = nil
	if status, e := r.call("instances.candidates", http.MethodPost, target, `{"target":"en"}`, nil); status != http.StatusServiceUnavailable || e.Code != "not_configured" {
		t.Errorf("before the setup: %d %s, want 503 not_configured", status, e.Code)
	}
}

func TestMediaServers(t *testing.T) {
	r := newRig(t)
	want := []wirespec.MediaServerDoc{{ID: "plex", Type: "holds"}, {ID: "jellyfin", Type: "empty"}}
	if got := get[[]wirespec.MediaServerDoc](r, "media_servers.all", "/api/media-servers/all"); !reflect.DeepEqual(got, want) {
		t.Errorf("the servers: %+v, want %+v", got, want)
	}
}
