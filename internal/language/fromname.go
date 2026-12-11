package language

import (
	"strings"
	"sync"

	"github.com/cplieger/langtag/v3/names"
)

const maxNameBytes = 64

// FromName reads a language as an English name (CLDR's or a pickable tag's
// composed name, in any ASCII case) or, failing that, as a code Parse reads.
// It answers false for empty input and input over 64 bytes after trimming.
func FromName(name string) (Tag, bool) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > maxNameBytes {
		return Tag{}, false
	}
	if t, ok := nameIndex()[asciiLower(name)]; ok {
		return t, true
	}
	return Parse(name)
}

// nameIndex maps a lowercased English name to its tag: every langtag name,
// then every pickable tag's composed name.
var nameIndex = sync.OnceValue(func() map[string]Tag {
	index := languageNameIndex(names.Languages())
	for _, n := range pickableNames() {
		index[asciiLower(n.English)] = n.Tag
	}
	return index
})

// languageNameIndex maps each lowercased name to Parse of its code; where
// two codes share a name the two-letter one wins, else the first listed.
func languageNameIndex(langs []names.Language) map[string]Tag {
	index := map[string]Tag{}
	twoLetter := map[string]bool{}
	for _, l := range langs {
		key := asciiLower(l.Name)
		if _, taken := index[key]; taken && (twoLetter[key] || len(l.Code) != 2) {
			continue
		}
		if t, ok := Parse(l.Code); ok {
			index[key], twoLetter[key] = t, len(l.Code) == 2
		}
	}
	return index
}
