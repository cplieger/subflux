package jellyfin

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cplieger/jellyapi"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediaserver/servertest"
)

func TestJellyfinSpellingTable(t *testing.T) {
	servertest.SpellingTable(t, "testdata/spellings.json")
}

func TestContractOverJellyfin(t *testing.T) {
	servertest.Contract(t, &harness{})
}

// harness serves each case from the recorded answers of one Jellyfin
// server, whose libraries sit under /srv/jfmedia and /media, to subflux's
// roots of the same names under /mnt/media. Every answer is served on each
// request for its line, and a request no recording answers fails the test,
// so a miss's search asserts the SearchTerm it names.
type harness struct {
	f *fakeJellyfin
	// files are the source files of each item a served item read lists.
	files map[string][]string
}

const localMedia = "/mnt/media"

func (*harness) Kind() mediaserver.AdapterKind { return Kind }

func (h *harness) Serve(t testing.TB, c servertest.Case) (mediaserver.Config, *servertest.Library) {
	t.Helper()
	h.f, h.files = newFake(t), map[string][]string{}
	const (
		probe   = "/srv/jfmedia"
		pilot   = "/tv/Probe Show/Season 01/Probe Show - S01E01.mkv"
		second  = "/tv/Probe Show/Season 01/Probe Show - S01E02.mkv"
		twoEps  = "/tv/Probe Show/Season 01/Probe Show - S01E03-E04.mkv"
		hd      = "/movies/Film (2020)/Film (2020) - 1080p.mkv"
		uhd     = "/movies/Film (2020)/Film (2020) - 2160p.mkv"
		noSuch  = "/x/Movies/Nothing Here (2020)/Nothing Here (2020).mkv"
		xFilm   = "/x/Movies/Shared Film (2019)/Shared Film (2019).mkv"
		yFilm   = "/y/Movies/Shared Film (2019)/Shared Film (2019).mkv"
		kids    = "/movies/Kids/Film (2020)/Film (2020).mkv"
		shared  = "/shared/Film (2020)/Film (2020).mkv"
		kidsLib = "00000000000000000000000000000109"
		sharedB = "0000000000000000000000000000010a"
		sharedA = "0000000000000000000000000000010b"
	)
	held := func(server, rel string, labels ...mediaserver.Label) servertest.Video {
		return servertest.Video{Local: localMedia + rel, Server: server + rel, Labels: labels}
	}
	missed := func(server, rel, name string) servertest.Video {
		return servertest.Video{Local: localMedia + rel, Server: server + rel, Miss: &servertest.Missed{Err: "found no item named " + name + " at this path"}}
	}
	noHit := loadAnswer(t, "answers/items-by-name-no-hit")
	folders := "answers/virtual-folders-probe"
	roots := []string{"movies", "tv", "x/Movies", "y/Movies"}
	var videos []servertest.Video
	switch c {
	case servertest.Episodes:
		h.chain(t, "chain-episode", 3)
		videos = []servertest.Video{held(probe, pilot, english(pilot)), held(probe, second)}
	case servertest.OneFile:
		h.chain(t, "chain-two-episode-file", 3)
		videos = []servertest.Video{held(probe, twoEps, english(twoEps))}
	case servertest.Versions:
		h.chain(t, "chain-movie-versions", 2)
		h.f.serveEvery(loadAnswer(t, "answers/refresh-item").as(refreshLine("00000000000000000000000000000116")))
		videos = []servertest.Video{held(probe, hd, english(hd)), held(probe, uhd, english(uhd))}
	case servertest.Miss:
		h.f.serveEvery(noHit.as(searchLine(xLib, "Nothing Here", jellyapi.KindMovie)))
		videos = []servertest.Video{missed(probe, noSuch, "Nothing Here")}
	case servertest.Pair:
		h.chain(t, "chain-shared-name", 4)
		french := mediaserver.Label{File: "Shared Film (2019).fr.srt", LanguageTag: "fra", Display: "French - SUBRIP - External"}
		videos = []servertest.Video{held(probe, xFilm, english(xFilm)), held(probe, yFilm, french)}
	case servertest.Owners:
		folders = "answers/virtual-folders-owners"
		roots = append(roots, "mixed", "photos", "shared")
		// Shared A, Shared B and Kids hold nothing; Probe Movies answers
		// its recorded Film search, whose hits are in other folders.
		for _, lib := range []string{sharedB, sharedA, kidsLib} {
			h.f.serveEvery(noHit.as(searchLine(lib, "Film", jellyapi.KindMovie)))
		}
		h.f.serveEvery(loadChain(t, "chain-movie-versions")[0])
		videos = []servertest.Video{missed("/media", shared, "Film"), missed(probe, kids, "Film")}
	default:
		t.Fatalf("no recording serves the case %q", c)
	}
	h.f.serveEvery(loadAnswer(t, folders))
	h.f.serveEvery(loadAnswer(t, "answers/media-updated-videofile"))
	srv := httptest.NewServer(h.f)
	t.Cleanup(srv.Close)
	lib := &servertest.Library{Videos: videos, Dirs: []string{localMedia + "/movies/Kids"}}
	for _, root := range roots {
		lib.Roots = append(lib.Roots, localMedia+"/"+root)
	}
	return jellyfinConfig("", srv.URL, testKey), lib
}

// chain serves the recorded chain name, which must hold steps steps.
func (h *harness) chain(t testing.TB, name string, steps int) {
	t.Helper()
	chain := loadChain(t, name)
	if len(chain) < steps {
		t.Fatalf("%s holds %d steps, want %d", name, len(chain), steps)
	}
	for _, a := range chain[:steps] {
		h.f.serveEvery(a)
		var body struct {
			Items []struct {
				ID           string `json:"Id"`
				MediaSources []struct{ Path string }
			}
		}
		if strings.HasPrefix(a.line(), "GET /Items?Ids=") && json.Unmarshal([]byte(a.Body), &body) == nil {
			for _, it := range body.Items {
				for _, src := range it.MediaSources {
					h.files[it.ID] = append(h.files[it.ID], src.Path)
				}
			}
		}
	}
}

// Refreshed lists each path report's paths and each item refresh's
// item's source files.
func (h *harness) Refreshed() [][]string {
	var out [][]string
	bodies := h.f.sent()
	for _, line := range h.f.log() {
		switch {
		case line == updatedLine && len(bodies) > 0:
			var body struct{ Updates []struct{ Path string } }
			b := bodies[0]
			bodies = bodies[1:]
			if json.Unmarshal([]byte(b), &body) != nil {
				out = append(out, nil)
				continue
			}
			var paths []string
			for _, u := range body.Updates {
				paths = append(paths, u.Path)
			}
			out = append(out, paths)
		case strings.HasPrefix(line, "POST /Items/"):
			id, _, _ := strings.Cut(strings.TrimPrefix(line, "POST /Items/"), "/")
			out = append(out, h.files[id])
		}
	}
	return out
}
