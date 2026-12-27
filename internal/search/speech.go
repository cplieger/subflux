package search

import (
	"slices"
	"strconv"
	"strings"

	"github.com/cplieger/subflux/internal/language"
)

// speech is what a member says of the candidate's language.
type speech uint8

const (
	speaksOther speech = iota // another language, script or country
	speaksNone
	speaksWider // the language with no script or country it needs
	speaksIt
)

// readSpeech is what the first of texts, a base name and then its folders,
// to state a language says of lang.
func readSpeech(titles, texts []string, lang language.Tag) speech {
	for i, text := range texts {
		seg, tail := text, text
		if i == 0 {
			seg, tail = lastSegment(text)
		}
		said := readLanguage(titles, seg, seg == text, lang)
		if got := language.RefineFromTitle(said.tag, less(titles, tail)); got != said.tag {
			said.tag, said.ok = got, true
			said.sure = said.sure || baseLanguage(got) == baseLanguage(lang)
		}
		switch wider := covers(said.tag, lang); {
		case !said.ok, said.telecine && (wider || covers(lang, said.tag)):
		case covers(lang, said.tag):
			return speaksIt
		case wider:
			return speaksWider
		case said.sure || baseLanguage(said.tag) == baseLanguage(lang):
			return speaksOther
		}
	}
	return speaksNone
}

// lastSegment is name's last dot segment that is no flag word, and that with
// the one before it, where a script or country may stand
// ("Simplified.chi").
func lastSegment(name string) (seg, tail string) {
	segs := dotSegments(name)
	for i, s := range slices.Backward(segs) {
		if language.ReadFlags(s) == (language.Flags{}) || languageWords(s) != "" {
			return s, strings.Join(segs[max(0, i-1):i+1], ".")
		}
	}
	return "", ""
}

// dotSegments splits name at its dots but those in brackets, where a group
// writes its site ("x264-[YTS.AM]").
func dotSegments(name string) []string {
	var segs []string
	depth, from := 0, 0
	for i, r := range name {
		switch r {
		case '[':
			depth++
		case ']':
			depth = max(0, depth-1)
		case '.':
			if depth == 0 {
				segs, from = append(segs, name[from:i]), i+1
			}
		}
	}
	return append(segs, name[from:])
}

// isLabel reports whether w, a word of a name, is a number, a flag or a
// language and no word of its own.
func isLabel(w string) bool {
	if languageWords(w) == "" {
		return true
	}
	if _, ok := readName(w, language.Tag{}); ok {
		return true
	}
	_, ok := language.ReadFilename(w)
	return ok
}

// less is text's words but those of titles.
func less(titles []string, text string) string {
	return strings.Join(slices.DeleteFunc(words(text), func(w string) bool { return titleHolds(titles, w) }), " ")
}

// said is a language as a text states it: sure when nothing else can be
// meant, ok false, with the bare language of the candidate's, for none.
type said struct {
	tag                language.Tag
	ok, sure, telecine bool
}

// chineseScripts are what "sc" and its like mean beside a Chinese candidate:
// "sc" is Sardinian elsewhere.
var chineseScripts = map[string]string{"sc": "chs", "jpsc": "chs", "jptc": "cht"}

// readLanguage reads seg, a segment of a file name or, whole, all of a name
// or folder: as a code, else as a name in English, else by its last word. It
// is not sure of a word one of titles holds ("Dr.No"), nor of a part of a
// name in capitals, which may be the release's ("2023.FRENCH", "[YTS.AM]",
// "Vol. II").
func readLanguage(titles []string, seg string, whole bool, lang language.Tag) said {
	clean := languageWords(seg)
	last := clean[strings.LastIndexAny(clean, " -")+1:]
	for _, form := range []struct {
		read func(string, language.Tag) (language.Tag, bool)
		text string
		name bool
	}{{readCode, strings.TrimSpace(seg), false}, {readCode, clean, false}, {readName, clean, true}, {readName, last, true}} {
		got, ok := form.read(form.text, lang)
		if !ok || len(baseLanguage(got)) != 2 {
			continue
		}
		code, _, _ := strings.Cut(form.text, "-")
		capital := code != strings.ToLower(code)
		if form.name {
			capital = form.text == strings.ToUpper(form.text)
		}
		return said{
			tag: got, ok: true, telecine: strings.EqualFold(form.text, "tc"),
			sure: (whole || !capital) && less(titles, form.text) == strings.Join(words(form.text), " "),
		}
	}
	bare, _ := language.Parse(baseLanguage(lang))
	return said{tag: bare}
}

// readCode reads s as language.ReadFilename does. The caller takes only a
// language with a two-letter code, because every three-letter ISO 639-3 code
// also reads ("Film.dts" would be Dats).
func readCode(s string, lang language.Tag) (language.Tag, bool) {
	if code := chineseScripts[strings.ToLower(s)]; code != "" && baseLanguage(lang) == "zh" {
		s = code
	}
	return language.ReadFilename(s)
}

// readName reads s as an English name, none being as short as a code.
func readName(s string, _ language.Tag) (language.Tag, bool) {
	if len(s) <= 3 {
		return language.Tag{}, false
	}
	return language.FromName(s)
}

// languageWords is seg less its numbers and flag words, as "2_English" and
// "English (SDH)" write a language.
func languageWords(seg string) string {
	parts := strings.FieldsFunc(seg, func(r rune) bool { return strings.ContainsRune("_ ()[]", r) })
	return strings.Join(slices.DeleteFunc(parts, func(w string) bool {
		_, err := strconv.Atoi(w)
		return err == nil || language.ReadFlags(w) != (language.Flags{})
	}), " ")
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
