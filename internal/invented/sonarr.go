package invented

import (
	"cmp"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Show is a series in an invented [Sonarr].
type Show struct {
	Title    string
	Language string // as Sonarr names it, such as "English"
	Folder   string
	Order    string // Sonarr's word, "official" when empty
	Episodes []Episode
	Tags     []int
	ID       int
	TVDB     int
	Year     int
}

// Episode is one of a [Show]. Episodes with one File are in one file.
type Episode struct {
	Title    string
	File     string // its path, empty for none
	Release  string
	Season   int
	Number   int
	Absolute int
	TVDB     int
}

// Sonarr answers what a Sonarr 5 answers, as far as subflux asks.
type Sonarr struct {
	started time.Time
	shows   map[int]*Show
	events  []happening
	mu      sync.Mutex
}

type happening struct {
	Date     time.Time `json:"date"`
	Type     string    `json:"eventType"`
	ID       int       `json:"id"`
	SeriesID int       `json:"seriesId"`
}

// NewSonarr is one with shows in it, started at a time of its own.
func NewSonarr(shows ...*Show) *Sonarr {
	s := &Sonarr{started: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), shows: map[int]*Show{}}
	for _, one := range shows {
		s.shows[one.ID] = one
	}
	return s
}

// Put adds or changes a show and writes it into the history as a download that
// came at the time at.
func (s *Sonarr) Put(show *Show, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.shows[show.ID] = show
	s.events = append(s.events, happening{Date: at, Type: "downloadFolderImported", ID: len(s.events) + 1, SeriesID: show.ID})
}

// ServeHTTP answers.
func (s *Sonarr) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if q.Header.Get("X-Api-Key") != Key {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	path, ours := strings.CutPrefix(q.URL.Path, "/api/v5/")
	number, one := strings.CutPrefix(path, "series/")
	id, _ := strconv.Atoi(number)
	switch {
	case !ours:
		missing(w)
	case path == "system/status":
		answer(w, map[string]any{"appName": "Sonarr", "instanceName": "Sonarr", "version": "5.0.0.3041", "startTime": s.started, "appData": "/config"})
	case path == "tag":
		answer(w, []tag{})
	case path == "series":
		list := []showRow{}
		for _, show := range s.shows {
			list = append(list, show.row())
		}
		answer(w, list)
	case one && s.shows[id] != nil:
		answer(w, s.shows[id].row())
	case path == "episode":
		id, _ = strconv.Atoi(q.URL.Query().Get("seriesId"))
		list := []episodeRow{}
		if show := s.shows[id]; show != nil {
			list = show.episodes()
		}
		answer(w, list)
	case path == "history/since":
		s.since(w, q.URL.Query().Get("date"))
	default:
		missing(w)
	}
}

func (s *Sonarr) since(w http.ResponseWriter, date string) {
	from, err := time.Parse(time.RFC3339, date)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	list := []happening{}
	for _, e := range s.events {
		if !e.Date.Before(from) {
			list = append(list, e)
		}
	}
	answer(w, list)
}

type showRow struct {
	Title    string `json:"title"`
	Path     string `json:"path"`
	Order    string `json:"seasonType"`
	Tags     []int  `json:"tags"`
	Orders   []int  `json:"seasonTypes"`
	Others   []int  `json:"alternateTitles"`
	Language named  `json:"originalLanguage"`
	ID       int    `json:"id"`
	Year     int    `json:"year"`
	TVDB     int    `json:"tvdbId"`
}

type named struct {
	Name string `json:"name"`
}

func (s *Show) row() showRow {
	return showRow{
		ID: s.ID, Title: s.Title, Path: s.Folder, Year: s.Year, TVDB: s.TVDB, Order: cmp.Or(s.Order, "official"),
		Tags: append([]int{}, s.Tags...), Orders: []int{}, Others: []int{}, Language: named{s.Language},
	}
}

type episodeRow struct {
	File     *fileRow `json:"episodeFile,omitempty"`
	Title    string   `json:"title"`
	ID       int      `json:"id"`
	Show     int      `json:"seriesId"`
	Season   int      `json:"seasonNumber"`
	Number   int      `json:"episodeNumber"`
	Absolute int      `json:"absoluteEpisodeNumber,omitempty"`
	TVDB     int      `json:"tvdbId"`
	FileID   int      `json:"episodeFileId"`
	Has      bool     `json:"hasFile"`
}

type fileRow struct {
	Path     string `json:"path"`
	Relative string `json:"relativePath"`
	Release  string `json:"sceneName,omitempty"`
	ID       int    `json:"id"`
	Show     int    `json:"seriesId"`
	Season   int    `json:"seasonNumber"`
	Size     int    `json:"size"`
}

func (s *Show) episodes() []episodeRow {
	out, files := make([]episodeRow, len(s.Episodes)), map[string]int{}
	for i := range s.Episodes {
		e := &s.Episodes[i]
		out[i] = episodeRow{ID: 1000*s.ID + i + 1, Show: s.ID, Title: e.Title, Season: e.Season, Number: e.Number, Absolute: e.Absolute, TVDB: e.TVDB, Has: e.File != ""}
		if e.File == "" {
			continue
		}
		if files[e.File] == 0 {
			files[e.File] = 10000*s.ID + i + 1
		}
		out[i].FileID = files[e.File]
		out[i].File = &fileRow{Path: e.File, Relative: e.File, Release: e.Release, ID: files[e.File], Show: s.ID, Season: e.Season, Size: 7}
	}
	return out
}
