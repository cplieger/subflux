package plex

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"

	"github.com/cplieger/plexapi/v4"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/mediaserver"
)

// TestLabelsSidecarsOnly: the labels are the subtitle streams of the asked
// part that carry a key, the sidecar files, never an embedded track, with
// File "" since a Plex stream names no file.
func TestLabelsSidecarsOnly(t *testing.T) {
	english, french := mediaserver.Label{LanguageTag: "en", Display: "English"}, mediaserver.Label{LanguageTag: "fr", Display: "Français"}
	t.Run("recorded hit", func(t *testing.T) {
		f := newFakePlex()
		f.replay(t, "search/movie-hit", "metadata/movie-hit-3")
		got, err := inProcess(t, f).Labels(t.Context(), movieTarget)
		if err != nil || !slices.Equal(got, []mediaserver.Label{english}) {
			t.Errorf("Labels = %+v %v, want the sidecar %+v", got, err, english)
		}
		wantLog(t, f, searchLine(t, "movie-hit"), metadataLine("3"))
	})
	t.Run("embedded track beside a sidecar", func(t *testing.T) {
		f := newFakePlex()
		f.addSection("1", plexapi.SectionTypeMovie, "/data/plexmedia/movies")
		f.put("1", row("2", "movie", probeMovie))
		f.replay(t, "metadata/embedded-and-sidecar-2")
		got, err := inProcess(t, f).Labels(t.Context(), movieTarget)
		if err != nil || !slices.Equal(got, []mediaserver.Label{french}) {
			t.Errorf("Labels = %+v %v, want the French sidecar alone", got, err)
		}
	})
	t.Run("many embedded tracks", func(t *testing.T) {
		f := newFakePlex()
		f.addSection("1", plexapi.SectionTypeMovie, "/media/movies")
		movie := recorded(t, "movie-two-sidecars")
		f.put("1", movie)
		got, err := inProcess(t, f).Labels(t.Context(), mediaserver.Target{Path: mediaserver.ServerText(files(movie)[0]), Owners: []mediaserver.Folder{{Path: "/media/movies", Library: "1/movie"}}})
		if err != nil || !slices.Equal(got, []mediaserver.Label{english, french}) {
			t.Errorf("Labels = %+v %v, want the two sidecar streams", got, err)
		}
	})
	t.Run("second part of two", func(t *testing.T) {
		// The recording's two parts each carry an English sidecar; the
		// first part's is relabelled so the asked part's labels show.
		f := newFakePlex()
		f.replay(t, "search/multipart")
		f.serve(loadAnswer(t, "metadata/multipart-2").edited(t, func(mc map[string]any) {
			first := mc["Metadata"].([]any)[0].(map[string]any)["Media"].([]any)[0].(map[string]any)["Part"].([]any)[0].(map[string]any)
			for _, s := range first["Stream"].([]any) {
				if s := s.(map[string]any); s["key"] != nil {
					s["languageTag"], s["displayTitle"] = "de", "Deutsch"
				}
			}
		}))
		target := mediaserver.Target{Path: "/data/plexmedia/movies/Part Film (2020)/Part Film (2020) - pt2.mkv", Owners: movieTarget.Owners}
		got, err := inProcess(t, f).Labels(t.Context(), target)
		if err != nil || !slices.Equal(got, []mediaserver.Label{english}) {
			t.Errorf("Labels = %+v %v, want the second part's sidecar %+v", got, err, english)
		}
	})
}

// TestLabelsVersionsInTwoMedia: two versions of one movie, each its own
// Media entry with its own sidecar, as Plex lists a movie with two files;
// each version's labels come from its own entry's part.
func TestLabelsVersionsInTwoMedia(t *testing.T) {
	const dir = "/data/plexmedia/movies/Part Film (2020)/"
	split := loadAnswer(t, "metadata/multipart-2").edited(t, func(mc map[string]any) {
		item := mc["Metadata"].([]any)[0].(map[string]any)
		media := item["Media"].([]any)[0].(map[string]any)
		parts := media["Part"].([]any)
		for _, st := range parts[0].(map[string]any)["Stream"].([]any) {
			if st := st.(map[string]any); st["key"] != nil {
				st["languageTag"], st["displayTitle"] = "de", "Deutsch"
			}
		}
		second := maps.Clone(media)
		media["Part"], second["Part"] = parts[:1], parts[1:]
		item["Media"] = []any{media, second}
	})
	for _, c := range []struct {
		file string
		want mediaserver.Label
	}{
		{"Part Film (2020) - pt1.mkv", mediaserver.Label{LanguageTag: "de", Display: "Deutsch"}},
		{"Part Film (2020) - pt2.mkv", mediaserver.Label{LanguageTag: "en", Display: "English"}},
	} {
		t.Run(c.file, func(t *testing.T) {
			f := newFakePlex()
			f.serve(loadAnswer(t, "search/multipart").as(searchFor("1", "1", dir+c.file)))
			f.serve(split)
			got, err := inProcess(t, f).Labels(t.Context(), mediaserver.Target{Path: mediaserver.ServerText(dir + c.file), Owners: movieTarget.Owners})
			if err != nil || !slices.Equal(got, []mediaserver.Label{c.want}) {
				t.Errorf("Labels = %+v %v, want %+v", got, err, c.want)
			}
		})
	}
}

// TestLabelsNotHeld: an empty search in every owning section is not held;
// a 404 on the item's metadata, the item gone between the two reads, is an
// error.
func TestLabelsNotHeld(t *testing.T) {
	t.Run("every owner empty", func(t *testing.T) {
		b := searchLine(t, "shared-folder-b")
		f, s, _ := recordedServer(t, "sections-owners", "search/replacement-gone")
		f.serve(loadAnswer(t, "search/replacement-gone").as(b))
		labels, err := s.Labels(t.Context(), localProbe)
		if err != nil || len(labels) != 1 || !labels[0].NotHeld || labels[0].Err != "" {
			t.Errorf("Labels = %+v %v, want not held", labels, err)
		}
		wantLog(t, f, sectionsLine, searchLine(t, "replacement-gone"), b)
	})
	t.Run("metadata 404", func(t *testing.T) {
		f, s, _ := recordedServer(t, "sections-probe", "search/movie-hit")
		f.serve(loadAnswer(t, "refresh/refresh-removed").as(metadataLine("3")))
		labels, err := s.Labels(t.Context(), localProbe)
		if want := "media server plex: labels failed: the server answered 404 Not Found"; err != nil || len(labels) != 1 || labels[0].NotHeld || labels[0].Err != want {
			t.Errorf("Labels = %+v %v, want %q", labels, err, want)
		}
	})
}

// TestLabelsChangedAnswer: when the first listed item's metadata no longer
// holds the part, the next listed item's is read; none holding it is the
// answer changing while it was read.
func TestLabelsChangedAnswer(t *testing.T) {
	moved := func(t *testing.T, key string) answer {
		return loadAnswer(t, "metadata/two-episode-file-"+key).edited(t, func(mc map[string]any) {
			p := mc["Metadata"].([]any)[0].(map[string]any)["Media"].([]any)[0].(map[string]any)["Part"].([]any)[0].(map[string]any)
			p["file"] = "/data/plexmedia/tv/Probe Show/Season 01/Probe Show - S01E05.mkv"
		})
	}
	t.Run("second holds it", func(t *testing.T) {
		f, s, _ := recordedServer(t, "sections-probe", "search/two-episode-file")
		f.serve(moved(t, "11"))
		f.replay(t, "metadata/two-episode-file-12")
		labels, err := s.Labels(t.Context(), localTwoEpisodes)
		want := []mediaserver.Label{{LanguageTag: "en", Display: "English"}}
		if err != nil || len(labels) != 1 || labels[0].Err != "" || !slices.Equal(labels[0].Labels, want) {
			t.Errorf("Labels = %+v %v, want the second item's %+v", labels, err, want)
		}
		wantLog(t, f, sectionsLine, searchLine(t, "two-episode-file"), metadataLine("11"), metadataLine("12"))
	})
	t.Run("none holds it", func(t *testing.T) {
		f, s, _ := recordedServer(t, "sections-probe", "search/two-episode-file")
		f.serve(moved(t, "11"))
		f.serve(moved(t, "12"))
		labels, err := s.Labels(t.Context(), localTwoEpisodes)
		if want := "media server plex: labels failed: the server's answer changed while it was read"; err != nil || len(labels) != 1 || labels[0].Err != want {
			t.Errorf("Labels = %+v %v, want %q", labels, err, want)
		}
	})
}

func TestLabelsFlagsAndCap(t *testing.T) {
	streams := make([]any, 0, 70)
	for i := range 70 {
		streams = append(streams, map[string]any{
			"id": i, "streamType": 3, "key": "/library/streams/" + string(rune('a'+i%26)),
			"languageTag": "en", "displayTitle": "English", "hearingImpaired": i == 0, "forced": i == 1,
		})
	}
	streams = append(streams, map[string]any{"id": 99, "streamType": 2, "key": "/library/streams/audio", "languageTag": "en"})
	item := row("301", "movie", "/media/movies/Many.mkv")
	item["Media"].([]any)[0].(map[string]any)["Part"].([]any)[0].(map[string]any)["Stream"] = streams
	f := newFakePlex()
	f.addSection("1", plexapi.SectionTypeMovie, "/media/movies")
	f.put("1", item)
	a := inProcess(t, f)
	got, err := a.Labels(t.Context(), mediaserver.Target{Path: "/media/movies/Many.mkv", Owners: []mediaserver.Folder{{Path: "/media/movies", Library: "1/movie"}}})
	if err != nil || len(got) != maxLabels {
		t.Fatalf("Labels = %d labels %v, want the first %d", len(got), err, maxLabels)
	}
	if got[0].Flags != (language.Flags{HI: true}) || got[1].Flags != (language.Flags{Forced: true}) || got[2].Flags != (language.Flags{}) {
		t.Errorf("flags %+v %+v %+v, want HI, Forced, none", got[0].Flags, got[1].Flags, got[2].Flags)
	}
}

// TestLabelsSpellingStreams: for the item the server answered after a
// sidecar per spelling was written beside a movie, the labels are the
// part's subtitle rows that carry a key, tag for tag in the server's order,
// with the forced and hearing-impaired flags the server set.
func TestLabelsSpellingStreams(t *testing.T) {
	a := loadAnswer(t, "metadata/spelling-streams-2")
	var body struct {
		MediaContainer struct {
			Metadata []struct {
				Media []struct {
					Part []struct {
						Stream []struct {
							Key, LanguageTag, DisplayTitle string
							StreamType                     int
							Forced, HearingImpaired        bool
						}
					}
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(a.Body), &body); err != nil {
		t.Fatal(err)
	}
	var want []mediaserver.Label
	for _, s := range body.MediaContainer.Metadata[0].Media[0].Part[0].Stream {
		if s.StreamType == 3 && s.Key != "" {
			want = append(want, mediaserver.Label{LanguageTag: s.LanguageTag, Display: s.DisplayTitle, Flags: language.Flags{HI: s.HearingImpaired, Forced: s.Forced}})
		}
	}
	forced := mediaserver.Label{LanguageTag: "en", Display: "English Forced", Flags: language.Flags{Forced: true}}
	sdh := mediaserver.Label{LanguageTag: "en", Display: "English SDH", Flags: language.Flags{HI: true}}
	if len(want) != 12 || !slices.Contains(want, forced) || !slices.Contains(want, sdh) {
		t.Fatalf("the recording holds %d sidecars %+v, want the 12 spellings with %+v and %+v", len(want), want, forced, sdh)
	}
	f := newFakePlex()
	f.addSection("1", plexapi.SectionTypeMovie, "/data/plexmedia/movies")
	f.put("1", row("2", "movie", probeMovie))
	f.serve(a)
	got, err := inProcess(t, f).Labels(t.Context(), movieTarget)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Labels = %+v %v, want %+v", got, err, want)
	}
}
