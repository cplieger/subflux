package mediasource

import (
	"context"

	"github.com/cplieger/subflux/internal/media"
)

// Folders lets the package's external tests read a source's folders the
// way MediaRoots' fill and a good probe's refresh do.
func (s *Set) Folders(ctx context.Context, id media.SourceID) ([]string, error) {
	out, _, err := s.folders(ctx, id, false)
	return out, err
}
