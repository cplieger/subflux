package language

import (
	"slices"
	"strings"
	"sync"

	"github.com/cplieger/langtag/v3"
	"github.com/cplieger/langtag/v3/names"
)

const maxNameBytes = 64

// FromName reads a language as an English name, in any ASCII case: a
// composed name of namedTags first, then a name langtag lists, whose code
// Parse folds; failing both, it reads name as a code Parse reads. It answers
// false for empty input and input over 64 bytes after trimming.
func FromName(name string) (Tag, bool) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > maxNameBytes {
		return Tag{}, false
	}
	if t, ok := composedNames()[asciiLower(name)]; ok {
		return t, true
	}
	if lt, ok := names.FromName(name); ok {
		if t, ok := Parse(lt.String()); ok {
			return t, true
		}
	}
	return Parse(name)
}

var composedNames = sync.OnceValue(func() map[string]Tag {
	index := map[string]Tag{}
	for _, t := range namedTags() {
		if name, ok := names.English(t.t); ok {
			index[asciiLower(name)] = t
		}
	}
	return index
})

// varieties are the region and script tags read beside the languages, the ones
// providers label or readers need apart; extras are languages with no
// two-letter code.
var (
	varieties = []string{"pt-BR", "pt-PT", latinAmericanSpanish, "es-ES", "fr-CA", "fr-FR", "zh-Hans", "zh-Hant", "zh-Hant-HK", "sr-Latn", "sr-Cyrl"}
	extras    = []string{"fil", "yue", "cnr"}
)

// namedTags is every two-letter language subtag langtag names whose Parse
// text is itself, but bare zh, which claims no script, then extras and
// varieties.
func namedTags() []Tag {
	var tags []Tag
	for _, l := range names.Languages() {
		if len(l.Code) != 2 || l.Code == chineseLanguage {
			continue
		}
		if t, ok := Parse(l.Code); ok && t.String() == l.Code {
			tags = append(tags, t)
		}
	}
	for _, s := range slices.Concat(extras, varieties) {
		tags = append(tags, Tag{langtag.MustParse(s)})
	}
	return tags
}

// Named are the languages and varieties that have an English name of their own.
func Named() []Tag { return namedTags() }
