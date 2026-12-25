// invented is a Radarr, a Sonarr, a Plex and a subtitle site that do not exist, with films
// and episodes of a few kilobytes, to try subflux without anybody's library.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cplieger/subflux/internal/invented"
)

// There is what the invented site has, as it says it.
type there struct {
	Lang    string `json:"lang"`
	Release string `json:"release"`
	Title   string `json:"title"`
	Year    int    `json:"year"`
	TMDB    int    `json:"tmdb"`
	TVDB    int    `json:"tvdb"`
	Episode int    `json:"episode"`
	N       int    `json:"n"`
	text    string
}

type house struct {
	radarr *invented.Radarr
	sonarr *invented.Sonarr
	plex   *invented.Plex
	media  string
	site   []there
	log    []string
	mode   string // what the site answers: "", "refuses" or "tired"
	mu     sync.Mutex
}

var names = []string{"The Lantern Keeper", "Nine Rivers North", "A Quiet Meridian", "Salt and Copper", "The Last Orchard", "Paper Harbour", "Winter Cartography", "The Glass Ferry"}

// inPlex is the folder of the films as Plex sees it.
const inPlex = "/data/films"

func main() {
	media := flag.String("media", "", "an empty folder for the films")
	listen := flag.String("listen", "127.0.0.1:7979", "where Radarr (/api), the site (/site) and the control (/control) answer")
	n := flag.Int("films", 6, "how many films there are")
	flag.Parse()
	h := &house{radarr: invented.NewRadarr(), sonarr: invented.NewSonarr(), plex: invented.NewPlex(), media: *media}
	h.plex.Library("1", "movie", inPlex)
	h.plex.Library("2", "show", inPlex+"/The Salt Road")
	for i := range *n {
		if err := h.add(context.Background(), i+1, time.Now().Add(-48*time.Hour)); err != nil {
			log.Fatal(err)
		}
	}
	if err := h.show(context.Background(), 0, time.Now().Add(-48*time.Hour)); err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/api/", h.radarr)
	mux.Handle("/api/v5/", h.sonarr)
	mux.Handle("/library/", h.plex)
	mux.HandleFunc("GET /control/plex", func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(h.plex.Read()) })
	mux.HandleFunc("POST /control/plex/{how}", func(_ http.ResponseWriter, r *http.Request) { h.plex.Away(r.PathValue("how") == "away") })
	mux.HandleFunc("POST /control/renumber", func(w http.ResponseWriter, r *http.Request) {
		if err := h.show(r.Context(), 10, time.Now()); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
	mux.HandleFunc("GET /site/search", h.search)
	mux.HandleFunc("GET /site/get/{n}", h.get)
	mux.HandleFunc("GET /site/log", func(w http.ResponseWriter, _ *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		_ = json.NewEncoder(w).Encode(h.log)
	})
	mux.HandleFunc("POST /control/film/{n}", func(w http.ResponseWriter, r *http.Request) {
		i, _ := strconv.Atoi(r.PathValue("n"))
		if err := h.add(r.Context(), i, time.Now()); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
	mux.HandleFunc("POST /control/site/{mode}", func(_ http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.mode = strings.TrimSuffix(r.PathValue("mode"), "well")
	})
	log.Print("invented: ", *n, " films in ", *media, ", answering at ", *listen)
	log.Fatal((&http.Server{Addr: *listen, Handler: mux, ReadHeaderTimeout: 5 * time.Second}).ListenAndServe())
}

// add makes film i: a video of black pictures with an English text track, and what
// the site has for it.
func (h *house) add(ctx context.Context, i int, at time.Time) error {
	name := names[(i-1)%len(names)]
	year := 1980 + i
	title := fmt.Sprintf("%s (%d)", name, year)
	folder := filepath.Join(h.media, title)
	video := filepath.Join(folder, title+".mkv")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(video); errors.Is(err, os.ErrNotExist) {
		if err := film(ctx, video); err != nil {
			return err
		}
	}
	info, err := os.Stat(video)
	if err != nil {
		return err
	}
	dots := strings.ReplaceAll(name, " ", ".")
	release := fmt.Sprintf("%s.%d.1080p.BluRay.x264-GRP", dots, year)
	f := &invented.Film{
		ID: i, TMDB: 900000 + i, IMDb: fmt.Sprintf("tt99%05d", i), Title: name, Year: year, Language: "English",
		Folder: "/movies/" + title, File: "/movies/" + title + "/" + title + ".mkv", Size: info.Size(), Release: release,
	}
	h.radarr.Put(f, at)
	h.plex.Item("1", strconv.Itoa(100+i), inPlex+"/"+title+"/"+title+".mkv")
	h.mu.Lock()
	defer h.mu.Unlock()
	offer := func(lang, release, title, text string) {
		h.site = append(h.site, there{Lang: lang, Release: release, Title: title, Year: year, TMDB: f.TMDB, N: len(h.site), text: text})
	}
	offer("fr", fmt.Sprintf("%s.%d.720p.WEB-DL-OTHER", dots, year), name, invented.Lines("loin", 300, 0))
	if i%3 != 0 { // each third film has no good one
		offer("fr", fmt.Sprintf("%s.%d.1080p.BluRay-SAME", dots, year), name, invented.Lines("ligne", 300, 1700*time.Millisecond))
	}
	offer("fr", release, "Another Film", invented.Lines("faux", 300, 0))
	if i%2 == 0 {
		offer("de", release, name, invented.Lines("Zeile", 300, 0))
	}
	return nil
}

// show makes the one series: two episodes in files of their own and two in one
// file. What Sonarr calls the first ones is moved on by so many numbers.
func (h *house) show(ctx context.Context, moved int, at time.Time) error {
	const name, season = "The Salt Road", "/movies/The Salt Road/Season 1/"
	out := &invented.Show{ID: 1, TVDB: 990001, Title: name, Year: 2010, Language: "English", Folder: "/movies/" + name}
	files := []string{"S01E01", "S01E02", "S01E03E04", "S01E03E04"}
	for i, title := range []string{"The Well", "A Caravan Leaves", "Two Moons", "What the Wind Took"} {
		number := i + 1
		if i < 2 {
			number += moved
		}
		out.Episodes = append(out.Episodes, invented.Episode{
			Season: 1, Number: number, Title: title, TVDB: 70001 + i, Release: "The.Salt.Road." + files[i] + ".1080p.WEB.x264-GRP", File: season + name + " - " + files[i] + ".mkv",
		})
	}
	folder := filepath.Join(h.media, name, "Season 1")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	for i, f := range slices.Compact(slices.Clone(files)) {
		if moved == 0 {
			h.plex.Item("2", strconv.Itoa(200+i), inPlex+"/"+name+"/Season 1/"+name+" - "+f+".mkv")
		}
		video := filepath.Join(folder, name+" - "+f+".mkv")
		if _, err := os.Stat(video); errors.Is(err, os.ErrNotExist) {
			if err := film(ctx, video); err != nil {
				return err
			}
		}
	}
	h.sonarr.Put(out, at)
	if moved != 0 {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	offer := func(episode int, release string, late time.Duration) {
		h.site = append(h.site, there{
			Lang: "fr", Title: name, Release: "The.Salt.Road." + release, TVDB: out.TVDB, Episode: episode, N: len(h.site), text: invented.Lines("sel", 300, late),
		})
	}
	offer(1, "S01E02.1080p.WEB.x264-GRP", 0) // of another episode, although it lies here
	offer(1, "S01E01.720p.HDTV-OTHER", 900*time.Millisecond)
	offer(2, "S01E02.1080p.WEB.x264-GRP", 0)
	offer(3, "S01E03.1080p.WEB.x264-GRP", 0) // of a file with two episodes only the first
	return nil
}

func film(ctx context.Context, video string) error {
	text := video + ".srt"
	if err := os.WriteFile(text, []byte(invented.Lines("line", 300, 0)), 0o600); err != nil {
		return err
	}
	defer os.Remove(text)
	out, err := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "color=black:s=64x36:r=24:d=1200", "-i", text, "-c:v", "libx264", "-preset", "ultrafast", //nolint:gosec // our own names
		"-c:s", "srt", "-metadata:s:s:0", "language=eng", video).CombinedOutput()
	if err != nil {
		return fmt.Errorf("make a film: %w: %s", err, out)
	}
	return nil
}

func (h *house) search(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.log = append(h.log, "search "+r.URL.RawQuery)
	switch h.mode {
	case "refuses":
		w.WriteHeader(http.StatusUnauthorized)
		return
	case "tired":
		w.Header().Set("Retry-After", "600")
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	langs := strings.Split(r.URL.Query().Get("langs"), ",")
	out := []there{}
	for _, t := range h.site {
		q := r.URL.Query()
		wanted := t.TVDB != 0 && strconv.Itoa(t.TVDB) == q.Get("tvdb") && strconv.Itoa(t.Episode) == q.Get("episode") ||
			t.TMDB != 0 && strconv.Itoa(t.TMDB) == q.Get("tmdb")
		if wanted && slices.Contains(langs, t.Lang) {
			out = append(out, t)
		}
	}
	_ = json.NewEncoder(w).Encode(out)
}

func (h *house) get(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 0 || n >= len(h.site) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	h.log = append(h.log, fmt.Sprintf("get %d %s %s", n, h.site[n].Lang, h.site[n].Release))
	_, _ = w.Write([]byte(h.site[n].text))
}
