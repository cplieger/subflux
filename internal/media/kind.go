// Package media is what names a film or an episode to the sites: its external
// ids (TVDB, TMDB or IMDb) and an episode's numbering.
package media

import (
	"math"

	"github.com/cplieger/go/jsonx/v2"
)

// Kind is a film or an episode.
type Kind uint8

// The kinds, from 1, so the zero Kind is none.
const (
	Episode Kind = iota + 1
	Movie
)

// Scheme is whose id an external id is; None is nobody's.
type Scheme uint8

// The schemes.
const (
	None Scheme = iota
	TVDB
	TMDB
	IMDb
)

// ExternalIDs are an item's ids per scheme; 0 is unknown. IMDb's is numeric:
// tt0111161 is 111161.
type ExternalIDs struct{ TVDB, TMDB, IMDb uint64 }

// Of is e's id for s, false when s is None or the id is unknown or refused
// by ValidExternalID.
func (e ExternalIDs) Of(s Scheme) (uint64, bool) {
	var id uint64
	switch s {
	case TVDB:
		id = e.TVDB
	case TMDB:
		id = e.TMDB
	case IMDb:
		id = e.IMDb
	default:
		return 0, false
	}
	return id, ValidExternalID(id)
}

// ValidExternalID reports whether id lies in 1 to 2^53-1, the ids subflux
// takes, so every id survives a round trip through a JavaScript number on the
// wire.
func ValidExternalID(id uint64) bool { return id >= 1 && id <= jsonx.MaxSafeInteger }

// Numbering is an episode's season and episode; each number passes
// ValidEpisodeNumber. A movie's is zero.
type Numbering struct{ Season, Episode int }

// ValidEpisodeNumber reports whether n lies in 0 to 65,535, the seasons and
// episodes there can be; season 0 holds specials.
func ValidEpisodeNumber(n int) bool { return n >= 0 && n <= math.MaxUint16 }
