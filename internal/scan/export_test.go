package scan

import "github.com/cplieger/subflux/internal/media"

// MaxHints is maxHints, for a test filling the queue to its bound.
const MaxHints = maxHints

// CloseQueue leaves src's queue as a Reload does while it replaces the loop.
func (s *Scanner) CloseQueue(src media.SourceID) {
	l, _, _ := s.source(src)
	l.q.takeQueued()
}
