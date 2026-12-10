package plex

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediaserver/servertest"
)

func TestPlexSpellingTable(t *testing.T) {
	servertest.SpellingTable(t, "testdata/spellings.json")
}

func TestContractOverPlex(t *testing.T) {
	servertest.Contract(t, &harness{})
}

// harness serves each case from the recorded answers of one Plex server,
// whose sections sit under /data/plexmedia, to subflux's roots of the same
// names under /mnt/media. Every answer is served on each request for its
// line, and a request no recording answers fails the test.
type harness struct {
	f *fakePlex
	// files are the part files of each item a served search lists.
	files map[string][]string
}

const (
	serverMedia = "/data/plexmedia"
	localMedia  = "/mnt/media"
)

func (*harness) Kind() mediaserver.AdapterKind { return Kind }

func (h *harness) Serve(t testing.TB, c servertest.Case) (mediaserver.Config, *servertest.Library) {
	t.Helper()
	h.f, h.files = newFakePlex(), map[string][]string{}
	h.f.hook = func(r *http.Request) int {
		line := r.Method + " " + r.URL.RequestURI()
		h.f.mu.Lock()
		_, ok := h.f.every[line]
		h.f.mu.Unlock()
		if !ok {
			t.Errorf("the server was asked %s, which no recording answers", line)
			return http.StatusInternalServerError
		}
		return 0
	}
	en, fr := mediaserver.Label{LanguageTag: "en", Display: "English"}, mediaserver.Label{LanguageTag: "fr", Display: "Français"}
	const (
		pilot    = "/tv/Probe Show/Season 01/Probe Show - S01E01.mkv"
		twoEps   = "/tv/Probe Show/Season 01/Probe Show - S01E03-E04.mkv"
		partOne  = "/movies/Part Film (2020)/Part Film (2020) - pt1.mkv"
		partTwo  = "/movies/Part Film (2020)/Part Film (2020) - pt2.mkv"
		noSuch   = "/movies/No Such Movie (1999)/No Such Movie (1999).mkv"
		xFilm    = "/x/Movies/Shared Film (2019)/Shared Film (2019).mkv"
		yFilm    = "/y/Movies/Shared Film (2019)/Shared Film (2019).mkv"
		shared   = "/movies/Probe Movie (2020)/Probe Movie (2020).mkv"
		kidsFilm = "/movies/Kids/Film (2020)/Film (2020).mkv"
	)
	sections := "sections-probe"
	var videos []servertest.Video
	switch c {
	case servertest.Episodes:
		h.search(t, loadAnswer(t, "search/show-hit"), "9")
		h.search(t, loadAnswer(t, "search/two-episode-file"), "11", "12")
		videos = []servertest.Video{video(pilot, en), video(twoEps, en)}
	case servertest.OneFile:
		h.search(t, loadAnswer(t, "search/two-episode-file"), "11", "12")
		videos = []servertest.Video{video(twoEps, en)}
	case servertest.Versions:
		// The recording's two parts each carry an English sidecar; the
		// first part's is relabelled so each part's own labels show.
		de := mediaserver.Label{LanguageTag: "de", Display: "Deutsch"}
		multipart := loadAnswer(t, "search/multipart")
		h.search(t, multipart, "2")
		h.search(t, multipart.as(searchFor("1", "1", serverMedia+partOne)))
		h.every(loadAnswer(t, "metadata/multipart-2").edited(t, func(mc map[string]any) {
			first := mc["Metadata"].([]any)[0].(map[string]any)["Media"].([]any)[0].(map[string]any)["Part"].([]any)[0].(map[string]any)
			for _, s := range first["Stream"].([]any) {
				if s := s.(map[string]any); s["key"] != nil {
					s["languageTag"], s["displayTitle"] = de.LanguageTag, de.Display
				}
			}
		}))
		videos = []servertest.Video{video(partOne, de), video(partTwo, en)}
	case servertest.Miss:
		h.search(t, loadAnswer(t, "search/counted-zero"))
		videos = []servertest.Video{missed(noSuch)}
	case servertest.Pair:
		h.search(t, loadAnswer(t, "search/xy-x"), "13")
		h.search(t, loadAnswer(t, "search/xy-y"), "15")
		videos = []servertest.Video{video(xFilm, en), video(yFilm, fr)}
	case servertest.Owners:
		sections = "sections-owners"
		h.search(t, loadAnswer(t, "search/shared-folder-a"), "3")
		h.search(t, loadAnswer(t, "search/shared-folder-b"), "18")
		// Kids, nested in the movies folder, holds nothing.
		zero := loadAnswer(t, "search/counted-zero")
		for _, section := range []string{"6", "1", "5"} {
			h.search(t, zero.as(searchFor(section, "1", serverMedia+kidsFilm)))
		}
		videos = []servertest.Video{video(shared, en), missed(kidsFilm)}
	default:
		t.Fatalf("no recording serves the case %q", c)
	}
	h.f.serveEvery(t, "sections/"+sections)
	srv := httptest.NewServer(h.f)
	t.Cleanup(srv.Close)
	lib := &servertest.Library{Videos: videos, Dirs: []string{localMedia + "/movies/Kids"}}
	for _, root := range []string{"movies", "tv", "x/Movies", "y/Movies"} {
		lib.Roots = append(lib.Roots, localMedia+"/"+root)
	}
	return plexConfig("", srv.URL, testToken), lib
}

// search serves the search answer a and, for each key it lists, Plex's
// recorded 200 to its refresh and the item's recorded metadata, the
// multipart movie's being served edited by its case.
func (h *harness) search(t testing.TB, a answer, keys ...string) {
	t.Helper()
	h.every(a)
	var body struct {
		MediaContainer struct {
			Metadata []struct {
				RatingKey string `json:"ratingKey"`
				Media     []struct {
					Part []struct{ File string }
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(a.Body), &body); err != nil {
		t.Fatal(err)
	}
	for _, m := range body.MediaContainer.Metadata {
		var files []string
		for _, md := range m.Media {
			for _, p := range md.Part {
				files = append(files, p.File)
			}
		}
		h.files[m.RatingKey] = files
	}
	for _, key := range keys {
		h.every(loadAnswer(t, "refresh/refresh-held").as(putLine(key)))
		if name, ok := recordedItems[key]; ok {
			h.every(loadAnswer(t, "metadata/"+name))
		}
	}
}

// recordedItems names the recorded metadata answer of each key.
var recordedItems = map[string]string{
	"3": "shared-folder-a-3", "9": "show-hit-9", "11": "two-episode-file-11", "12": "two-episode-file-12",
	"13": "xy-x-13", "15": "xy-y-15", "18": "shared-folder-b-18",
}

func (h *harness) every(a answer) {
	h.f.mu.Lock()
	defer h.f.mu.Unlock()
	h.f.every[a.line()] = a
}

func (h *harness) Refreshed() [][]string {
	var out [][]string
	for _, r := range h.f.log() {
		if k, ok := strings.CutPrefix(r, "PUT /library/metadata/"); ok {
			out = append(out, h.files[strings.TrimSuffix(k, "/refresh")])
		}
	}
	return out
}

// searchFor is the file search plexapi sends for file in section, of the
// metadata type typ.
func searchFor(section, typ, file string) string {
	q := "type=" + typ + "&file=" + strings.ReplaceAll(url.QueryEscape(file), "+", "%20") + "&X-Plex-Container-Start=0&X-Plex-Container-Size=100"
	return "GET /library/sections/" + section + "/all?" + q
}

// video is the held video at rel under the media roots.
func video(rel string, labels ...mediaserver.Label) servertest.Video {
	return servertest.Video{Local: localMedia + rel, Server: serverMedia + rel, Labels: labels}
}

// missed is the video at rel under the media roots, which no item holds.
func missed(rel string) servertest.Video {
	return servertest.Video{Local: localMedia + rel, Server: serverMedia + rel, Miss: &servertest.Missed{NotHeld: true}}
}
