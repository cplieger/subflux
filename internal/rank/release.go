package rank

import (
	"unicode/utf8"

	"github.com/cplieger/arrapi/v4/releasename"
	"github.com/cplieger/arrapi/v4/releasename/upstream"
	"github.com/cplieger/subflux/internal/epmarker"
	"github.com/cplieger/subflux/internal/media"
)

// Release is one release or subtitle name as Compare reads it: the
// library's facts and, for an episode, whether the name is a season pack.
type Release struct {
	facts      releasename.Parsed
	seasonPack bool
}

// Read reads Bound(name) with the episode grammar for an Episode and the
// movie grammar for a Movie; any other Kind reads as nothing. An episode
// name is a season pack when epmarker.Season finds a season in the bounded
// name and epmarker.StatesEpisode finds no episode. A caller holding a path
// passes its base name.
func Read(name string, k media.Kind) Release {
	name = Bound(name)
	switch k {
	case media.Episode:
		_, season := epmarker.Season(name)
		return Release{facts: upstream.Parse(name, releasename.Episode), seasonPack: season && !epmarker.StatesEpisode(name)}
	case media.Movie:
		return Release{facts: upstream.Parse(name, releasename.Movie)}
	}
	return Release{}
}

// Bound is name cut to at most releasename.MaxNameLen bytes at a rune
// boundary, the part of it Read reads.
func Bound(name string) string {
	if len(name) <= releasename.MaxNameLen {
		return name
	}
	end := releasename.MaxNameLen
	for end > 0 && !utf8.RuneStart(name[end]) {
		end--
	}
	return name[:end]
}

type sourceFamily uint8

const (
	familyUnknown sourceFamily = iota
	disc
	web
	tv
	dvd
	preRelease
)

// familyOf is rank's own mapping of the library's source facts.
func familyOf(p releasename.Parsed) sourceFamily {
	switch p.Source {
	case releasename.BluRay, releasename.BDRip, releasename.BRRip:
		return disc
	case releasename.WebDL, releasename.WebRip:
		return web
	case releasename.HDTV, releasename.SDTV, releasename.PDTV, releasename.DSR, releasename.TVRip, releasename.RawHD:
		return tv
	case releasename.DVDSource, releasename.DVDR:
		return dvd
	case releasename.Cam, releasename.Telesync, releasename.Telecine, releasename.Screener, releasename.Regional, releasename.Workprint:
		return preRelease
	case releasename.SourceUnknown:
		if p.Remux {
			return disc
		}
	}
	return familyUnknown
}
