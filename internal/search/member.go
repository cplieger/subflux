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
)

// member is one gated file of an archive as 8.12 reads it: each fact comes
// from its base name, else from the nearest folder that states it.
type member struct {
	path    string   // the folders that are read, and name
	name    string   // the bounded base name
	folders []string // nearest first
	flags   language.Flags
	speaks  speech
}

// speech is what a member says of the candidate's language.
type speech uint8

const (
	speaksOther speech = iota // another language, script or country
	speaksNone
	speaksIt
)

// maxFolders bounds the bytes of a member's folders that are read, the
// nearest kept.
const maxFolders = 512

func readMember(titles []string, c *provider.Candidate, path string) member {
	m := member{name: boundedBase(path)}
	dir := path[:strings.LastIndexAny(path, `/\`)+1]
	if len(dir) > maxFolders {
		dir = dir[len(dir)-maxFolders:]
		dir = dir[strings.IndexAny(dir, `/\`):] // less the folder the bound cut
	}
	m.path = dir + m.name
	m.folders = strings.FieldsFunc(dir, func(r rune) bool { return r == '/' || r == '\\' })
	slices.Reverse(m.folders)
	texts := m.texts()
	for _, text := range texts {
		if m.flags = provider.Flags(c.Flags, titles, text); m.flags != c.Flags {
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

// readSpeech is what the first of texts, a base name and then its folders,
// to state a language says of lang.
func readSpeech(titles, texts []string, lang language.Tag) speech {
	for i, text := range texts {
		seg := text
		if i == 0 {
			seg = languageSegment(text)
		}
		got, sure, ok := readLanguage(titles, seg, lang)
		if seg != text && seg == strings.ToUpper(seg) {
			sure = false // "Film.2023.FRENCH" is a release in French
		}
		switch {
		case !ok:
		case baseLanguage(got) != baseLanguage(lang):
			if sure {
				return speaksOther
			}
		case !covers(got, lang) && !covers(lang, got):
			return speaksOther
		case strings.EqualFold(seg, "tc"):
			return speaksNone // a telecine is marked so too
		default:
			return speaksIt
		}
	}
	return speaksNone
}

// languageSegment is name's last dot segment that is no flag word.
func languageSegment(name string) string {
	segs := strings.Split(name, ".")
	for _, s := range slices.Backward(segs) {
		if language.ReadFlags(s) == (language.Flags{}) || languageWords(s) != "" {
			return s
		}
	}
	return ""
}

// scripts are spellings that name a script beside a Chinese candidate alone:
// "sc" is Sardinian elsewhere, and the rest are no tags.
var scripts = map[string][]string{
	"zh-Hans": {"sc", "jpsc", "简体", "简中"},
	"zh-Hant": {"jptc", "繁體", "繁体", "繁中"},
}

// script reads seg as one of scripts.
func script(seg string) (language.Tag, bool) {
	for tag, spellings := range scripts {
		if slices.Contains(spellings, strings.ToLower(seg)) {
			return language.Parse(tag)
		}
	}
	return language.Tag{}, false
}

// readLanguage reads seg, a segment of a file name or a whole folder name, as
// a language with a two-letter code: every three-letter ISO 639-3 code also
// reads ("Film.dts.srt" would be Dats). It is not sure of a word that one of
// titles holds ("Dr.No.srt") or of a code with a capital, which may be one of
// a title no source lists.
func readLanguage(titles []string, seg string, lang language.Tag) (got language.Tag, sure, ok bool) {
	if got, ok = script(seg); ok && baseLanguage(lang) == "zh" {
		return got, true, true
	}
	if got, ok = language.ReadFilename(seg); ok && len(baseLanguage(got)) == 2 {
		code, _, _ := strings.Cut(seg, "-")
		return got, code == strings.ToLower(code) && !titleHolds(titles, seg), true
	}
	for _, name := range []string{seg, languageWords(seg)} {
		if got, ok = language.FromName(name); ok && len(baseLanguage(got)) == 2 {
			return got, !titleHolds(titles, name), true
		}
	}
	return language.Tag{}, false, false
}

// languageWords is seg less its numbers and flag words, as "2_English" and
// "English (SDH)" write a language.
func languageWords(seg string) string {
	words := strings.FieldsFunc(seg, func(r rune) bool { return strings.ContainsRune("_ ()[]", r) })
	return strings.Join(slices.DeleteFunc(words, func(w string) bool {
		_, err := strconv.Atoi(w)
		return err == nil || language.ReadFlags(w) != (language.Flags{})
	}), " ")
}

// titleHolds reports whether one of titles holds word as a word of its own.
func titleHolds(titles []string, word string) bool {
	return slices.ContainsFunc(titles, func(t string) bool {
		return slices.ContainsFunc(words(t), func(w string) bool { return strings.EqualFold(w, word) })
	})
}

// covers reports whether b is a in a's script and country or inside them.
func covers(a, b language.Tag) bool {
	return (language.Policy{}).Grade(a, b).Class == language.Exact
}

// baseLanguage is t's language subtag, so pt-BR and pt agree.
func baseLanguage(t language.Tag) string {
	base, _, _ := strings.Cut(t.String(), "-")
	return base
}

// sideTracks are the words of a text that is not the film's or episode's own.
var sideTracks = []string{"commentary", "extras", "lyrics"}

// sideTrack reports whether one of m's texts names a side track, the word
// being none of titles'.
func (m *member) sideTrack(titles []string) bool {
	return slices.ContainsFunc(m.texts(), func(text string) bool {
		return slices.ContainsFunc(words(text), func(w string) bool {
			return slices.Contains(sideTracks, strings.ToLower(w)) && !titleHolds(titles, w)
		})
	})
}

var discPart = regexp.MustCompile(`(?i)(?:^|[ ._\-\[(])(?:(?:cd|dis[ck])[ ._-]?([1-9])|([1-9]) ?of ?[2-9])(?:[ ._\-\])]|$)`)

// discOf is the number of the disc name states ("CD1", "disc 2", "1of2"), as
// a release cut into parts to fit on discs does, "" for none.
func discOf(name string) string {
	m := discPart.FindStringSubmatch(name)
	if m == nil {
		return ""
	}
	return m[1] + m[2]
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

var partRe = regexp.MustCompile(`(?:^|[^\p{L}\p{N}])[1-9]$`)

// numbered reports whether m's name ends in a lone digit before any language
// or flag, as the parts of a text cut in several do ("Dune.2021.1.en").
func (m *member) numbered() bool {
	name := m.texts()[0]
	for {
		if partRe.MatchString(name) {
			return true
		}
		i := strings.LastIndexByte(name, '.')
		if i < 0 {
			return false
		}
		_, ok := language.ReadFilename(name[i+1:])
		if !ok && languageWords(name[i+1:]) != "" {
			return false
		}
		name = name[:i]
	}
}

// filmClass is how surely a member says that it is the subject's film.
type filmClass uint8

const (
	filmOther     filmClass = iota // a year more than one from the film's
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
	titled, year := false, 0
	for i, text := range m.texts() {
		fit, after := fitRelease(s.titles, text)
		names := fit == fitNamed || fit == fitGrouped
		if year == 0 && (i == 0 || names) {
			year = cmp.Or(after, s.statedYear(text))
		}
		titled, own = titled || names, own || names && i == 0
	}
	return s.classOf(titled, year), own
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
