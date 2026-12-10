package jellyfin

import (
	"fmt"
	"slices"
	"testing"

	"github.com/cplieger/jellyapi"
	"github.com/cplieger/subflux/internal/mediaserver"
)

// TestLabelsExternalStreamsOnly: of a recorded movie's streams, only the
// external subtitle is a label, with its file's base name, its language as
// Jellyfin read it and its display title; the embedded subtitle is not.
func TestLabelsExternalStreamsOnly(t *testing.T) {
	const item = "00000000000000000000000000000901"
	f := newFake(t)
	search := searchLine(moviesLib, "Probe Movie", jellyapi.KindMovie)
	f.serve(
		listing(t, search, 1, row(item, "Probe Movie (2020)", jellyapi.KindMovie, probeMovie)),
		loadAnswer(t, "answers/items-by-id-streams").as(byIDLine(item)),
	)
	got, err := inProcess(t, f).Labels(t.Context(), movieTarget)
	want := []mediaserver.Label{{File: "Probe Movie (2020).fr.srt", LanguageTag: "fra", Display: "French - SUBRIP - External"}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Labels = %+v %v, want %+v", got, err, want)
	}
	wantLog(t, f, search, byIDLine(item))
}

// TestItemsByIDBatchCap: a series whose season folder holds more than 200
// episodes reads only the episode at the video's path, so the item read
// stays inside Jellyfin's request line; at 200 every kept id is read.
func TestItemsByIDBatchCap(t *testing.T) {
	const (
		show   = "/srv/jfmedia/tv/Big Show"
		series = "tvshows/00000000000000000000000000000104"
	)
	file := func(n int) string { return fmt.Sprintf("%s/Season 01/Big Show - S01E%03d.mkv", show, n) }
	for _, c := range []struct {
		name     string
		episodes int
		asked    []string
	}{
		{"over the cap", 201, []string{id(150)}},
		{"at the cap", 200, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			eps := make([]map[string]any, c.episodes)
			all := make([]string, c.episodes)
			for i := range eps {
				eps[i] = row(id(i+1), fmt.Sprintf("Episode %d", i+1), jellyapi.KindEpisode, file(i+1))
				all[i] = id(i + 1)
			}
			asked := c.asked
			if asked == nil {
				asked = all
			}
			f := newFake(t)
			search := searchLine("00000000000000000000000000000104", "Big Show", jellyapi.KindSeries)
			read := byIDLine(asked...)
			f.serve(
				listing(t, search, 1, row(id(0), "Big Show", jellyapi.KindSeries, show)),
				listing(t, underLine(id(0)), c.episodes, eps...),
				listing(t, read, 1, sourced(id(150), "Episode 150", jellyapi.KindEpisode, file(150), sidecar(0, file(150)[:len(file(150))-4]+".en.srt", "eng"))),
			)
			target := mediaserver.Target{Path: file(150), Owners: []mediaserver.Folder{{Path: "/srv/jfmedia/tv", Library: series}}}
			got, err := inProcess(t, f).Labels(t.Context(), target)
			want := []mediaserver.Label{{File: "Big Show - S01E150.en.srt", LanguageTag: "eng", Display: "eng"}}
			if err != nil || !slices.Equal(got, want) {
				t.Errorf("Labels = %+v %v, want %+v", got, err, want)
			}
			wantLog(t, f, search, underLine(id(0)), read)
		})
	}
}
