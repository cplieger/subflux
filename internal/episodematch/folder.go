package episodematch

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/cplieger/subflux/internal/epmarker"
	"github.com/cplieger/subflux/internal/mediasource"
)

// maxFolders bounds the bytes of a name's folders that are read, the nearest
// kept.
const maxFolders = 512

const seasonWord = `(?:staffel|saison|temporada|stagione|seizoen|sezon)`

var (
	// spanRe is a folder of several seasons ("S01-S02", "Season 1-3"), which
	// says of no file in it which one it is of.
	spanRe = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:s|seasons? ?)\d{1,3} ?[-+&~] ?s?\d{1,2}(?:[^a-z0-9]|$)`)
	// wordRe is a season in another language ("Staffel 2", "2. Sezon").
	wordRe   = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])(?:` + seasonWord + `[ ._-]*(\d{1,2})|(\d{1,2})[ ._-]*` + seasonWord + `)(?:[^\p{L}\p{N}]|$)`)
	extrasRe = regexp.MustCompile(`(?i)^specials?$`)
)

// episodeRe is a folder of one episode with no season ("Episode 03", "E03").
var episodeRe = regexp.MustCompile(`(?i)^(?:e|ep|episode)[ ._-]*(\d{1,3})$`)

// folders is a name's path less its base name.
func folders(name string) string { return name[:len(name)-len(baseName(name))] }

// nearest are the folders of name that are read, the nearest first.
func nearest(name string) []string {
	dir := folders(name)
	dir = dir[max(0, len(dir)-maxFolders):]
	parts := strings.FieldsFunc(dir, func(r rune) bool { return r == '/' || r == '\\' })
	slices.Reverse(parts)
	return parts
}

// folderClaims are the episodes the nearest of name's folders to state any
// states, one with no season being of its folder's, else of season.
func folderClaims(name string, season int) []epmarker.Marker {
	for _, f := range nearest(name) {
		if c := epmarker.Claims(f); c != nil {
			return c
		}
		if m := episodeRe.FindStringSubmatch(f); m != nil {
			if in, ok := folderSeason(name); ok {
				season = in
			}
			episode, _ := strconv.Atoi(m[1]) // at most three digits
			return []epmarker.Marker{{Season: season, Episode: episode}}
		}
	}
	return nil
}

// folderSeason is the season the nearest of name's folders to state a single
// one states.
func folderSeason(name string) (season int, ok bool) {
	for _, f := range nearest(name) {
		switch m := wordRe.FindStringSubmatch(f); {
		case extrasRe.MatchString(f):
			return 0, true
		case spanRe.MatchString(f):
		case m != nil:
			season, _ = strconv.Atoi(m[1] + m[2]) // one or two digits
			return season, true
		default:
			if season, ok = epmarker.Season(f); ok {
				return season, true
			}
		}
	}
	return 0, false
}

// InOtherSeason reports whether name states no episode's season itself and
// lies in a folder of a season that it is in by neither of its numberings.
func InOtherSeason(it *mediasource.Item, name string) bool {
	season, ok := folderSeason(name)
	return ok && !epmarker.Present(baseName(name)) && season != it.Numbering.Season && season != it.SeriesNumbering.Season
}
