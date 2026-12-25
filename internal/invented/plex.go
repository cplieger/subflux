package invented

import (
	"net/http"
	"slices"
	"strings"
	"sync"
)

// Plex answers what a Plex answers, as far as subflux asks.
type Plex struct {
	libraries []plexLibrary
	items     []plexItem
	read      []string
	away      bool
	mu        sync.Mutex
}

type plexLibrary struct {
	Key      string         `json:"key"`
	Type     string         `json:"type"`
	Title    string         `json:"title"`
	Location []plexLocation `json:"Location"`
}

type plexLocation struct {
	Path string `json:"path"`
	ID   int    `json:"id"`
}

type plexItem struct {
	library string
	key     string
	file    string
}

// NewPlex is one without a library.
func NewPlex() *Plex { return &Plex{} }

// Library adds one, of Plex's type "movie" or "show", with one folder.
func (p *Plex) Library(key, kind, folder string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.libraries = append(p.libraries, plexLibrary{key, kind, kind, []plexLocation{{folder, len(p.libraries) + 1}}})
}

// Item adds a film or an episode to a library.
func (p *Plex) Item(library, key, file string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.items = append(p.items, plexItem{library, key, file})
}

// Read are the items it was told to read again since the last call.
func (p *Plex) Read() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := p.read
	p.read = nil
	return out
}

// Away makes it answer nothing useful, or lets it answer again.
func (p *Plex) Away(away bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.away = away
}

// ServeHTTP answers.
func (p *Plex) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	w.Header().Set("X-Plex-Protocol", "1.0")
	if p.away {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if q.Header.Get("X-Plex-Token") != Key {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	section, listing := strings.CutPrefix(q.URL.Path, "/library/sections/")
	item, reading := strings.CutPrefix(q.URL.Path, "/library/metadata/")
	switch {
	case q.URL.Path == "/library/sections":
		answer(w, container{plexAnswer{Size: len(p.libraries), Libraries: p.libraries}})
	case listing:
		p.search(w, strings.TrimSuffix(section, "/all"), q.URL.Query().Get("file"))
	case reading && q.Method == http.MethodPut:
		p.again(w, strings.TrimSuffix(item, "/refresh"))
	default:
		missing(w)
	}
}

type container struct {
	MediaContainer plexAnswer
}

type plexAnswer struct {
	Total     *int          `json:"totalSize,omitempty"`
	Libraries []plexLibrary `json:"Directory,omitempty"`
	Items     []plexRow     `json:"Metadata,omitempty"`
	Size      int           `json:"size"`
}

type plexRow struct {
	Key   string `json:"ratingKey"`
	Media []plexMedia
}

type plexMedia struct {
	Part []plexPart
}

type plexPart struct {
	File string `json:"file"`
}

func (p *Plex) search(w http.ResponseWriter, library, file string) {
	rows := []plexRow{}
	for _, i := range p.items {
		if i.library == library && i.file == file {
			rows = append(rows, plexRow{i.key, []plexMedia{{[]plexPart{{i.file}}}}})
		}
	}
	total := len(rows)
	answer(w, container{plexAnswer{Size: total, Total: &total, Items: rows}})
}

func (p *Plex) again(w http.ResponseWriter, key string) {
	if !slices.ContainsFunc(p.items, func(i plexItem) bool { return i.key == key }) {
		missing(w)
		return
	}
	p.read = append(p.read, key)
}
