package mediaserver

import "github.com/cplieger/subflux/internal/mediasource"

// swapped turns each mapping around: From local, To the server's path.
func swapped(ms []mediasource.PathMapping) []mediasource.PathMapping {
	out := make([]mediasource.PathMapping, len(ms))
	for i, m := range ms {
		out[i] = mediasource.PathMapping{From: m.To, To: m.From}
	}
	return out
}
