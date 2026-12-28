package server_test

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/server"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/wirespec"
)

func TestLanguages(t *testing.T) {
	r := newRig(t)
	got := get[wirespec.LanguagesDoc](r, "languages.get", "/api/languages")
	if want := []wirespec.TargetDoc{{Tag: english(t), Name: "English", Variants: []language.Variant{language.Standard}}}; !reflect.DeepEqual(got.Targets, want) {
		t.Errorf("the targets: %+v, want %+v", got.Targets, want)
	}
	if len(got.Names) != len(language.Names()) {
		t.Errorf("%d languages to pick from, want %d", len(got.Names), len(language.Names()))
	}
	r.active, r.stored = nil, server.Stored{}
	if got := get[wirespec.LanguagesDoc](r, "languages.get", "/api/languages"); len(got.Targets) != 0 || len(got.Names) == 0 {
		t.Errorf("before the setup: %d targets and %d names, want none and all", len(got.Targets), len(got.Names))
	}
}

func TestSources(t *testing.T) {
	r := newRig(t)
	want := []wirespec.SourceDoc{{ID: sonarr, Type: "fake", Probed: true, Tags: true, Kinds: []wirespec.SourceKindDoc{{Kind: media.Episode, Changes: true, Rescan: true, Posters: true}}}}
	if got := get[[]wirespec.SourceDoc](r, "sources.all", "/api/sources/all"); !reflect.DeepEqual(got, want) {
		t.Errorf("the sources: %+v, want %+v", got, want)
	}
	r.status.Configure(status.SubjectSource, []string{string(sonarr)})
	r.status.Report(status.CodeSource, string(sonarr), true, nil)
	if got := get[[]wirespec.SourceDoc](r, "sources.all", "/api/sources/all"); len(got) != 1 || got[0].Condition == nil || got[0].Condition.ID != string(sonarr) {
		t.Errorf("a source in trouble: %+v, want its condition with it", got)
	}
	r.active = nil
	if got := get[[]wirespec.SourceDoc](r, "sources.all", "/api/sources/all"); len(got) != 1 || got[0].Probed {
		t.Errorf("a source nobody has asked yet: %+v, want it with nothing known of it", got)
	}
	r.stored = server.Stored{}
	if got := get[[]wirespec.SourceDoc](r, "sources.all", "/api/sources/all"); len(got) != 0 {
		t.Errorf("before the setup: %+v, want none", got)
	}
}

func TestSourceHealth(t *testing.T) {
	r := newRig(t)
	if got := get[wirespec.SourceHealthDoc](r, "sources.health", "/api/sources/sonarr/health"); !got.OK || got.Message != "" {
		t.Errorf("a source that answers: %+v", got)
	}
	r.source.Fail("Probe", &mediasource.SourceError{Cause: mediasource.Unauthorized, Detail: "the key was refused"})
	if got := get[wirespec.SourceHealthDoc](r, "sources.health", "/api/sources/sonarr/health"); got.OK || got.Message == "" {
		t.Errorf("a source that refuses the key: %+v, want why", got)
	}
}

func TestRootFolders(t *testing.T) {
	r := newRig(t)
	r.library.SetFolders([]string{r.media, "/elsewhere"})
	got := get[wirespec.RootFoldersDoc](r, "sources.root_folders", "/api/sources/sonarr/root-folders")
	want := map[string]string{r.media: "found", "/elsewhere": "outside"}
	if len(got.Folders) != 2 {
		t.Fatalf("the folders: %+v, want two", got.Folders)
	}
	for _, f := range got.Folders {
		if state, _ := f.State.MarshalText(); string(state) != want[f.Remote] || f.Local != f.Remote {
			t.Errorf("%+v, want it %s", f, want[f.Remote])
		}
	}
	r.source.Fail("Folders", &mediasource.SourceError{Cause: mediasource.Unreachable, Detail: "no answer"})
	if status, e := r.call("sources.root_folders", http.MethodGet, "/api/sources/sonarr/root-folders", "", nil); status != http.StatusBadGateway || e.Code != "source_failed" || e.Reason != "unreachable" {
		t.Errorf("a source that is down: %d %s %s, want 502 source_failed unreachable", status, e.Code, e.Reason)
	}
}

func TestSourceNobodyConfigured(t *testing.T) {
	r := newRig(t)
	for row, target := range map[string]string{"sources.health": "/api/sources/other/health", "sources.root_folders": "/api/sources/other/root-folders"} {
		if status, e := r.call(row, http.MethodGet, target, "", nil); status != http.StatusNotFound || e.Code != "source_unknown" {
			t.Errorf("%s = %d %s, want 404 source_unknown", target, status, e.Code)
		}
	}
	r.active = nil
	if status, e := r.call("sources.health", http.MethodGet, "/api/sources/sonarr/health", "", nil); status != http.StatusServiceUnavailable || e.Code != "not_configured" {
		t.Errorf("before the setup: %d %s, want 503 not_configured", status, e.Code)
	}
}
