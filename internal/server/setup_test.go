package server_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/clientaddr"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/server"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/wirespec"
)

func TestReadiness(t *testing.T) {
	r := newRig(t)
	r.status.Configure(status.SubjectSource, []string{string(sonarr), string(radarr)})
	r.status.Configure(status.SubjectProvider, []string{"subdl"})
	source := func(id media.SourceID, on bool) statedb.SourceRow { return statedb.SourceRow{ID: id, Enabled: on} }
	for _, c := range []struct {
		name   string
		set    func()
		source wirespec.Readiness
		folder wirespec.Readiness
		site   wirespec.Readiness
	}{
		{"nothing", func() { r.stored.Sources, r.stored.Sites = nil, nil }, wirespec.Missing, wirespec.Missing, wirespec.Missing},
		{"a source and a site that are off", func() {
			r.stored.Sources, r.stored.Sites = []statedb.SourceRow{source(sonarr, false)}, []provider.Config{{ID: "subdl"}}
		}, wirespec.Off, wirespec.Missing, wirespec.Missing},
		{"a source nobody has asked", func() { r.stored.Sources = []statedb.SourceRow{source(radarr, true)} }, wirespec.Waiting, wirespec.Missing, wirespec.Missing},
		{"both refuse", func() {
			r.status.Report(status.CodeSource, string(radarr), true, nil)
			r.status.Report(status.CodeProvider, "subdl", true, nil)
			r.stored.Sites = []provider.Config{{ID: "subdl", Enabled: true}}
		}, wirespec.Refused, wirespec.Missing, wirespec.Refused},
		{"one of two sources works", func() {
			r.stored.Sources = append(r.stored.Sources, source(sonarr, true))
			r.status.Report(status.CodeProvider, "subdl", false, nil)
			r.library.SetFolders([]string{"/elsewhere"})
		}, wirespec.Ready, wirespec.Refused, wirespec.Ready},
		{"one of two folders takes a subtitle", func() {
			r.library.SetFolders([]string{"/elsewhere", r.media})
		}, wirespec.Ready, wirespec.Ready, wirespec.Ready},
	} {
		c.set()
		want := wirespec.ReadinessDoc{Languages: wirespec.Ready, Sources: c.source, Folders: c.folder, Sites: c.site, Address: wirespec.Missing}
		if got := get[wirespec.ReadinessDoc](r, "readiness.get", "/api/readiness"); got != want {
			t.Errorf("%s: %+v, want %+v", c.name, got, want)
		}
	}
	r.stored = server.Stored{Address: "https://subflux.example"}
	if got := get[wirespec.ReadinessDoc](r, "readiness.get", "/api/readiness"); got.Languages != wirespec.Missing || got.Address != wirespec.Ready {
		t.Errorf("an address and no language: %+v", got)
	}
}

func TestExposure(t *testing.T) {
	r := newRig(t)
	if got := get[wirespec.ExposureDoc](r, "reach.exposure", "/api/reach/exposure"); len(got.Reasons) != 0 || !got.Since.IsZero() {
		t.Errorf("nobody seen: %+v", got)
	}
	at := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	r.danger = &clientaddr.Exposure{Since: at, LastSeen: at.Add(time.Hour), Reasons: []clientaddr.Reason{clientaddr.PlainHTTP}}
	want := wirespec.ExposureDoc{Since: at, LastSeen: at.Add(time.Hour), Reasons: []clientaddr.Reason{clientaddr.PlainHTTP}}
	if got := get[wirespec.ExposureDoc](r, "reach.exposure", "/api/reach/exposure"); !reflect.DeepEqual(got, want) {
		t.Errorf("a stranger over plain HTTP: %+v, want %+v", got, want)
	}
}
