package language

import (
	"strings"
	"sync"

	"github.com/cplieger/langtag/v3/names"
)

const maxNameBytes = 64

// FromName reads a language as an English name, in any ASCII case: a
// pickable tag's composed name first, then a name langtag lists, whose code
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

// composedNames maps each pickable tag's lowercased English name to it.
var composedNames = sync.OnceValue(func() map[string]Tag {
	index := map[string]Tag{}
	for _, n := range pickableNames() {
		index[asciiLower(n.English)] = n.Tag
	}
	return index
})
