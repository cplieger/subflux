package server_test

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/cplieger/go/httpwire"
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
	quiet := wirespec.SourceDoc{ID: radarr, Type: "sonarr", Enabled: true, Kinds: []wirespec.SourceKindDoc{}, Held: []string{}}
	want := []wirespec.SourceDoc{quiet, {ID: sonarr, Type: "sonarr", Enabled: true, Probed: true, Tags: true, Kinds: []wirespec.SourceKindDoc{{Kind: media.Episode, Changes: true, Rescan: true, Posters: true}}, Held: []string{}}}
	list := func(query string) httpwire.List[wirespec.SourceDoc] {
		t.Helper()
		return get[httpwire.List[wirespec.SourceDoc]](r, "sources.list", "/api/sources"+query)
	}
	if got := list("").Items; !reflect.DeepEqual(got, want) {
		t.Errorf("one that nobody has asked yet and one that answered: %+v, want %+v", got, want)
	}
	first := list("?limit=1")
	next := list("?limit=1&cursor=" + first.NextCursor)
	back := list("?limit=1&cursor=" + next.PrevCursor)
	if len(first.Items) != 1 || len(next.Items) != 1 || first.Items[0].ID != radarr || next.Items[0].ID != sonarr || !reflect.DeepEqual(back.Items, first.Items) || next.NextCursor != "" || next.Total != 2 {
		t.Errorf("a page of one each: %+v, %+v and back %+v", first, next, back)
	}
	r.status.Configure(status.SubjectSource, []string{string(sonarr)})
	r.status.Report(status.CodeSource, string(sonarr), true, nil)
	if got := list("").Items; len(got) != 2 || got[1].Condition == nil || got[1].Condition.ID != string(sonarr) {
		t.Errorf("a source in trouble: %+v, want its condition with it", got)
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
	if status, e := r.call("sources.root_folders", http.MethodGet, "/api/sources/other/root-folders", "", nil); status != http.StatusNotFound || e.Code != "source_unknown" {
		t.Errorf("%d %s, want 404 source_unknown", status, e.Code)
	}
}
