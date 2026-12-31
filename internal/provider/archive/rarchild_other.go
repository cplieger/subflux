//go:build !linux

package archive

import "github.com/cplieger/subflux/internal/epmarker"

// extractRAR reads data in this process, since only Linux has the limits for one
// of its own.
func extractRAR(data []byte, want epmarker.Target) ([]byte, error) {
	return extractWith(rarMembers, data, want)
}
