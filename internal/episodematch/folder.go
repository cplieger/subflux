package episodematch

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/cplieger/subflux/internal/epmarker"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/mediasource"
)

// maxFolders bounds the bytes of a name's folders that are read, the nearest
// kept.
const maxFolders = 512

const seasonWord = `(?:seasons?|series|staffeln?|saisons?|temporadas?|stagion[ei]|seizoen|sezon(?:ul)?)`

var (
	// spanRe is a folder of several seasons ("S01-S02", "S01.S02", "Staffel
	// 1-3", "Season 1 and 2"), which says of no file in it which one it is of.
	spanRe = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])(?:s|` + seasonWord + `[ ._-]*)\d{1,3}(?: ?[-+&~,] ?s?|[ ._]+(?:and|und|et|y|e|to|bis)[ ._]+s?|[ ._]s)\d{1,2}(?:[^\p{L}\p{N}]|$)`)
	// wordRe and ordinalRe are a season in words ("Staffel 2", "2. Sezon",
	// "2nd Season"). The word comes first: "SG-1 Staffel 4" is season 4.
	wordRe    = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])` + seasonWord + `[ ._-]*(\d{1,2})(?:[^\p{L}\p{N}]|$)`)
	ordinalRe = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])(\d{1,2})(?:ª|a|st|nd|rd|th|e|[eè]re|[eè]me)?[ ._-]*` + seasonWord + `(?:[^\p{L}\p{N}]|$)`)
	extrasRe  = regexp.MustCompile(`(?i)^specials?$`)
	// labelRe is a folder that sorts files by format or size and tells none
	// apart from another's.
	labelRe = regexp.MustCompile(`(?i)^(?:subs?|subtitles?|srt|ass|ssa|vtt|\d{3,4}[pi]|[48]k|uhd|fhd|hd|sd|sdh|hi|cc|forced)$`)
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
		if season, ok = seasonIn(f); ok {
			return season, true
		}
	}
	return 0, false
}

// seasonIn is the single season folder f states.
func seasonIn(f string) (season int, ok bool) {
	switch {
	case extrasRe.MatchString(f):
		return 0, true
	case spanRe.MatchString(f):
		return 0, false
	}
	for _, re := range []*regexp.Regexp{wordRe, ordinalRe} {
		if m := re.FindStringSubmatch(f); len(m) == 2 {
			season, _ = strconv.Atoi(m[1]) // one or two digits
			return season, true
		}
	}
	return epmarker.Season(f)
}

// apart is what sets name apart from a file with the same number: its
// folders less those that are labels, "" when the nearest of them states a
// season.
func apart(name string) string {
	f := slices.DeleteFunc(nearest(name), isLabel)
	if len(f) == 0 {
		return ""
	}
	if _, ok := seasonIn(f[0]); ok {
		return ""
	}
	return strings.Join(f, "/")
}

func isLabel(folder string) bool {
	if labelRe.MatchString(folder) {
		return true
	}
	_, ok := language.FromName(folder)
	return ok
}

// InOtherFolder reports whether name states no episode itself and lies in a
// folder that states another episode than it, or a season that it is in by
// neither of its numberings.
func InOtherFolder(it *mediasource.Item, name string) bool {
	if epmarker.Present(baseName(name)) {
		return false
	}
	if claims := folderClaims(name, it.SeriesNumbering.Season); claims != nil {
		return !numbersFit(it, &Name{Claims: claims}, "")
	}
	season, ok := folderSeason(name)
	return ok && season != it.Numbering.Season && season != it.SeriesNumbering.Season
}

var numberRe = regexp.MustCompile(`\d{1,3}`)

// Seasons are the first and the last season name states as a span of several
// ("S01-S03", "Seasons 1 and 2"), ok false for none.
func Seasons(name string) (first, last int, ok bool) {
	n := numberRe.FindAllString(spanRe.FindString(name), 2)
	if len(n) != 2 {
		return 0, 0, false
	}
	first, _ = strconv.Atoi(n[0]) // at most three digits
	last, _ = strconv.Atoi(n[1])
	return first, last, first < last
}

// loose reports whether name states no season, neither itself nor by a
// folder.
func loose(name string) bool {
	_, ok := folderSeason(name)
	return !ok && !epmarker.Present(baseName(name)) && folderClaims(name, 0) == nil
}

// Count is how many episodes name states, or else the nearest folder that
// states any.
func Count(name string) int {
	if n := epmarker.Count(baseName(name)); n > 0 {
		return n
	}
	return len(folderClaims(name, 0))
}
