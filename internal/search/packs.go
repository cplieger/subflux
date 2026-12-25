package search

import (
	"slices"
	"sync"
	"time"
)

const (
	// packFor is how long what a site sent for an episode is kept for the others:
	// a whole season is often one archive, and each fetch counts at the site.
	packFor = time.Hour
	// packBytes bounds all of them together.
	packBytes = 48 << 20
)

// packs are the last things the sites sent for episodes.
type packs struct {
	list []pack // the oldest first
	busy [16]sync.Mutex
	mu   sync.Mutex
}

// alone waits until nobody else fetches what key names, or by chance something else.
func (p *packs) alone(key string) (done func()) {
	m := &p.busy[key[len(key)-1]%16]
	m.Lock()
	return m.Unlock
}

type pack struct {
	at   time.Time
	key  string
	text []byte
}

func (p *packs) get(key string) []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.trim(0)
	for i := range p.list {
		if p.list[i].key == key {
			return p.list[i].text
		}
	}
	return nil
}

func (p *packs) put(key string, text []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.trim(len(text))
	p.list = append(p.list, pack{time.Now(), key, text})
}

// trim drops what is too old, and the oldest until there is room for so many bytes
// more.
func (p *packs) trim(room int) {
	for i := range p.list {
		room += len(p.list[i].text)
	}
	drop := 0
	for drop < len(p.list) && (room > packBytes || time.Since(p.list[drop].at) > packFor) {
		room -= len(p.list[drop].text)
		drop++
	}
	p.list = slices.Delete(p.list, 0, drop)
}
