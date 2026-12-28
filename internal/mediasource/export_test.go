package mediasource

import (
	"github.com/cplieger/subflux/internal/media"
)

// ReadStarted reports whether a folder read of id ever started.
func ReadStarted(s *Set, id media.SourceID) bool {
	src := s.byID[id]
	src.roots.mu.Lock()
	defer src.roots.mu.Unlock()
	return src.roots.fill != nil
}

// RefreshFolders runs the refresh a good probe that changed the snapshot
// starts once it has published, for a test to order it after a read.
func RefreshFolders(s *Set, id media.SourceID) { s.refreshFolders(s.byID[id], true) }
