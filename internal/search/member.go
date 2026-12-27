package search

import (
	"cmp"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/titlenorm"
)

// member is one gated file of an archive as 8.12 reads it: each fact comes
// from its base name, else from the nearest folder that states it.
type member struct {
	path    string   // the folders that are read, and name
	name    string   // the bounded base name
	folders []string // nearest first
	flags   language.Flags
	speaks  speech
	fit     rank.Fit // of its release to the video
}

// maxFolders and maxFolderBytes bound the folders of a member that are read,
// the nearest kept.
const (
	maxFolders     = 8
	maxFolderBytes = 512
)

func readMember(titles []string, c *provider.Candidate, path string) member {
	m := member{name: boundedBase(path)}
	dir := path[:strings.LastIndexAny(path, `/\`)+1]
	if len(dir) > maxFolderBytes {
		dir = dir[len(dir)-maxFolderBytes:]
		dir = dir[strings.IndexAny(dir, `/\`):] // less the folder the bound cut
	}
	m.path = dir + m.name
	m.folders = strings.FieldsFunc(dir, func(r rune) bool { return r == '/' || r == '\\' })
	slices.Reverse(m.folders)
	m.folders = m.folders[:min(maxFolders, len(m.folders))]
	texts := m.texts()
	for _, text := range texts {
		if m.flags = provider.Flags(c.Flags, titles, text); language.MentionsFlags(titles, text) {
			break
		}
	}
	m.speaks = readSpeech(titles, texts, c.Lang)
	return m
}

// texts are m's base name, its extension dropped, then its folders.
func (m *member) texts() []string {
	return append([]string{strings.TrimSuffix(m.name, filepath.Ext(m.name))}, m.folders...)
}

// titleHolds reports whether one of titles holds word as a word of its own.
func titleHolds(titles []string, word string) bool {
	return slices.ContainsFunc(titles, func(t string) bool {
		return slices.ContainsFunc(words(t), func(w string) bool { return strings.EqualFold(w, word) })
	})
}

// sideTracks are the words of a text that is not the film's or episode's own.
var sideTracks = []string{"commentary", "extras", "lyrics"}

// sideTrack reports whether m's name holds the word for a side track, or a
// folder of it nothing else but labels ("Commentary (English)", while
// "Season 2 + Extras" holds the episodes too), the word being none of
// titles'.
func (m *member) sideTrack(titles []string) bool {
	side := func(w string) bool { return slices.Contains(sideTracks, strings.ToLower(w)) && !titleHolds(titles, w) }
	return slices.ContainsFunc(words(m.name), side) || slices.ContainsFunc(m.folders, func(f string) bool {
		w := words(f)
		return slices.ContainsFunc(w, side) && !slices.ContainsFunc(w, func(w string) bool { return !side(w) && !isLabel(w) })
	})
}

var discPart = regexp.MustCompile(`(?i)(?:^|[ ._\-\[(])(?:(?:cd|dis[ck])[ ._-]?0?([1-9])(?: ?of ?0?[2-9])?|0?([1-9]) ?of ?0?[2-9])(?:[ ._\-\])]|$)|[a-z]cd([1-9])(?:\.\w{2,4})?$`)

// discOf is the number of the disc name states ("CD1", "disc 2", "1of2",
// "filmcd1.srt"), as
// a release cut into parts to fit on discs does, "" for none.
func discOf(name string) string {
	m := discPart.FindStringSubmatch(name)
	if m == nil {
		return ""
	}
	return m[1] + m[2] + m[3]
}

// disc is the disc the nearest of m's texts states, "" for none.
func (m *member) disc() string {
	for _, text := range m.texts() {
		if d := discOf(text); d != "" {
			return d
		}
	}
	return ""
}

var partRe = regexp.MustCompile(`(?:^|[^\p{L}\p{N}])(?:\p{L}{1,5}0?)?([1-9])$`)

// part is the digit m's name ends in before any language or flag, as the
// parts of a text cut in several do ("Dune.2021.1.en", "Dune.Part2"), ""
// for none and for one of titles' own ("Saw 2").
func (m *member) part(titles []string) string {
	name := m.texts()[0]
	for {
		if p := partRe.FindStringSubmatch(name); len(p) == 2 && !titleHolds(titles, p[1]) {
			return p[1]
		}
		i := strings.LastIndexByte(name, '.')
		if i < 0 || !slices.ContainsFunc(words(name[i+1:]), func(w string) bool { return isLabel(w) && w[0] > '9' }) {
			return ""
		}
		name = name[:i]
	}
}

// filmClass is how surely a member says that it is the subject's film.
type filmClass uint8

const (
	filmOther     filmClass = iota // a year more than one from the film's, or a sequel's number
	filmUnsaid                     // nothing
	filmYear                       // the film's year alone
	filmTitle                      // a title alone
	filmNearYear                   // a title and a year one off
	filmTitleYear                  // a title and the film's year
)

// film is what m says of the film s: a title in any of its texts, and the
// year of its name, else of the nearest folder holding a title too, the one
// right after the title first ("Dune.1984.Remastered.2021"). own reports that
// m's own name holds the title.
func (s *subject) film(m *member) (class filmClass, own bool) {
	titled, sequel, year := false, false, 0
	for i, text := range m.texts() {
		fit, after := fitRelease(s.titles, text)
		names := fit == fitNamed || fit == fitGrouped
		if names && s.sequel(text) {
			sequel = true
		}
		if year == 0 && (i == 0 || names) {
			year = cmp.Or(after, s.statedYear(text))
		}
		titled, own = titled || names, own || names && i == 0
	}
	class = s.classOf(titled, year)
	if sequel && class < filmTitleYear {
		class = filmOther
	}
	return class, own
}

// sequel reports whether a number from 2 follows a title of s in text, which
// is then of a later film than the title's ("Saw 2").
func (s *subject) sequel(text string) bool {
	text = titlenorm.Normalize(text)
	return slices.ContainsFunc(s.titles, func(t string) bool {
		next, _ := follows(text, titlenorm.Normalize(t))
		return t != "" && len(next) == 1 && next >= "2" && next <= "9"
	})
}

// classOf is a member's class by whether it holds a title and by its year, 0
// for none.
func (s *subject) classOf(titled bool, year int) filmClass {
	off := max(year-s.year, s.year-year)
	if year == 0 || s.year == 0 {
		off = -1
	}
	switch {
	case off > 1:
		return filmOther
	case titled && off == 0:
		return filmTitleYear
	case titled && off == 1:
		return filmNearYear
	case titled:
		return filmTitle
	case off == 0:
		return filmYear
	}
	return filmUnsaid
}

// statedYear is the one year text states that no title of s holds ("Blade
// Runner 2049" does), 0 for none and for several.
func (s *subject) statedYear(text string) int {
	year := 0
	for _, w := range words(text) {
		if !yearWord.MatchString(w) || titleHolds(s.titles, w) {
			continue
		}
		y, _ := strconv.Atoi(w)
		if year != 0 && year != y {
			return 0
		}
		year = y
	}
	return year
}

var wordRe = regexp.MustCompile(`[\p{L}\p{M}\p{N}]+`)

func words(s string) []string { return wordRe.FindAllString(s, -1) }
