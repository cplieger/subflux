package jellyfin

import (
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/cplieger/jellyapi"
)

// search is one name search for a video in one library: the item kind, the
// name Jellyfin gives that kind of item, and for a series the folder its
// hit names.
type search struct {
	kind   jellyapi.ItemKind
	name   string
	folder string
}

// searches answers the name searches for the video at file inside the
// library folder lib of content type collection, in the order they are
// tried. Jellyfin names a movie after the folder holding its file, or after
// the file when it sits loose in the library folder; a series after its top
// folder below the library folder; a home video after its file stem,
// uncleaned. A library with no content type, or a mixed one, is searched
// for each kind in turn. A kind with no usable name is left out.
func searches(lib, collection, file string) []search {
	stem := strings.TrimSuffix(path.Base(file), path.Ext(file))
	dir := path.Dir(file)
	movie := search{kind: jellyapi.KindMovie, name: clean(stem)}
	if dir != lib {
		movie.name = clean(path.Base(dir))
	}
	video := search{kind: jellyapi.KindVideo, name: stem}
	var series search
	if top, _, nested := strings.Cut(strings.TrimPrefix(file, strings.TrimSuffix(lib, "/")+"/"), "/"); nested {
		series = search{kind: jellyapi.KindSeries, name: clean(top), folder: path.Join(lib, top)}
	}
	var order []search
	switch collection {
	case "movies":
		order = []search{movie}
	case "tvshows":
		order = []search{series}
	case "homevideos":
		order = []search{video}
	case "mixed", "":
		order = []search{movie, video, series}
	}
	out := order[:0]
	for _, s := range order {
		if usable(s.name) {
			out = append(out, s)
		}
	}
	return out
}

var (
	// trailingGroup is a trailing [...] or {...} group, such as the
	// [imdbid-tt0123456] and {edition-Director} tags of Jellyfin's naming.
	trailingGroup = regexp.MustCompile(`\s*(\[[^\[\]]*\]|\{[^{}]*\})$`)
	trailingYear  = regexp.MustCompile(`\s*\(\d{4}\)$`)
)

// clean strips the tags and the year Jellyfin leaves out of a movie or
// series name: every trailing [...] or {...} group, then one (yyyy).
func clean(name string) string {
	for {
		loc := trailingGroup.FindStringIndex(name)
		if loc == nil {
			break
		}
		name = name[:loc[0]]
	}
	return trailingYear.ReplaceAllString(name, "")
}

// usable is jellyapi's rule for a searchable name: valid UTF-8 holding a
// letter or a digit, since Jellyfin lists the whole library for any other
// term. Checking it here skips such a name instead of failing the line.
func usable(name string) bool {
	return utf8.ValidString(name) && strings.ContainsFunc(name, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) })
}
