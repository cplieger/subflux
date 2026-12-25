// Package invented holds servers that do not exist, for tests and for trying the
// app without anybody's library.
package invented

import (
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// Key is the API key every invented server takes.
const Key = "invented"

// Film is one in an invented [Radarr].
type Film struct {
	Title    string
	Language string // as Radarr names it, such as "English"
	Folder   string
	File     string // its path, empty for none
	Release  string
	IMDb     string
	Others   []string
	Tags     []int
	ID       int
	TMDB     int
	Year     int
	Size     int64
}

// Radarr answers what a Radarr answers, as far as subflux asks.
type Radarr struct {
	started time.Time
	films   map[int]Film
	events  []event
	tags    []tag
	asked   []string
	mu      sync.Mutex
}

type tag struct {
	Label string `json:"label"`
	ID    int    `json:"id"`
}

type event struct {
	Date    time.Time `json:"date"`
	Type    string    `json:"eventType"`
	ID      int       `json:"id"`
	MovieID int       `json:"movieId"`
}

// NewRadarr is one with films in it, started at a time of its own.
func NewRadarr(films ...Film) *Radarr {
	r := &Radarr{started: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), films: map[int]Film{}}
	for i := range films {
		r.films[films[i].ID] = films[i]
	}
	return r
}

// Put adds or changes a film and writes it into the history as a download that
// came at the time at.
func (r *Radarr) Put(f *Film, at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.films[f.ID] = *f
	r.events = append(r.events, event{Date: at, Type: "downloadFolderImported", ID: len(r.events) + 1, MovieID: f.ID})
}

// Drop removes a film, which the history does not tell.
func (r *Radarr) Drop(id int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.films, id)
}

// Restart makes it a server that was started just now.
func (r *Radarr) Restart() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.started = r.started.Add(time.Hour)
}

// Tag gives it a tag.
func (r *Radarr) Tag(id int, label string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tags = append(r.tags, tag{label, id})
}

// Asked is every path it was asked for since the last call.
func (r *Radarr) Asked() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.asked
	r.asked = nil
	return out
}

// ServeHTTP answers.
func (r *Radarr) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.asked = append(r.asked, q.URL.Path)
	if q.Header.Get("X-Api-Key") != Key {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch q.URL.Path {
	case "/api/v3/system/status":
		answer(w, map[string]any{"appName": "Radarr", "instanceName": "Radarr", "version": "6.0.4", "startTime": r.started, "appData": "/config"})
	case "/api/v3/tag":
		answer(w, append([]tag{}, r.tags...))
	case "/api/v3/movie":
		list := []map[string]any{}
		for _, f := range r.films {
			list = append(list, f.row())
		}
		answer(w, list)
	case "/api/v3/history/since":
		r.since(w, q.URL.Query().Get("date"))
	default:
		r.film(w, q.URL.Path)
	}
}

func (r *Radarr) since(w http.ResponseWriter, date string) {
	from, err := time.Parse(time.RFC3339, date)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	list := []event{}
	for _, e := range r.events {
		if !e.Date.Before(from) {
			list = append(list, e)
		}
	}
	answer(w, list)
}

func (r *Radarr) film(w http.ResponseWriter, path string) {
	const under = "/api/v3/movie/"
	if len(path) > len(under) && path[:len(under)] == under {
		if id, err := strconv.Atoi(path[len(under):]); err == nil {
			if f, there := r.films[id]; there {
				answer(w, f.row())
				return
			}
		}
	}
	missing(w)
}

func (f *Film) row() map[string]any {
	others := make([]map[string]any, 0, len(f.Others))
	for _, t := range f.Others {
		others = append(others, map[string]any{"title": t})
	}
	out := map[string]any{
		"id": f.ID, "title": f.Title, "originalLanguage": map[string]any{"id": 1, "name": f.Language}, "alternateTitles": others,
		"year": f.Year, "path": f.Folder, "imdbId": f.IMDb, "tmdbId": f.TMDB, "tags": append([]int{}, f.Tags...), "hasFile": f.File != "",
	}
	if f.File != "" {
		out["movieFile"] = map[string]any{"id": 1000 + f.ID, "movieId": f.ID, "path": f.File, "relativePath": f.File, "size": f.Size, "sceneName": f.Release}
	}
	return out
}

func missing(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte(`{"message": "NotFound"}`))
}

func answer(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}
