// Package enumtext reads and writes the one word each value of a uint8 enum
// has on the wire. A table holds each value's word at the value's index, and an
// empty word marks a value that has none.
package enumtext

import (
	"slices"

	"github.com/cplieger/subflux/internal/errtext"
)

// Marshal is v's word, refusing a value without one; what names the enum in a
// refusal.
func Marshal[E ~uint8](words []string, what string, v E) ([]byte, error) {
	if int(v) >= len(words) || words[v] == "" {
		return nil, errtext.Errorf("the %s %d has no name", errtext.Own(what), uint8(v))
	}
	return []byte(words[v]), nil
}

// Unmarshal sets v to the value whose word is b, leaving v unchanged on a
// refusal.
func Unmarshal[E ~uint8](words []string, what string, b []byte, v *E) error {
	i := slices.Index(words, string(b))
	if i < 0 || len(b) == 0 {
		return errtext.Errorf("the %s of %d bytes is unknown", errtext.Own(what), len(b))
	}
	*v = E(i) //nolint:gosec,nolintlint // a table has a word per uint8 value, so i is one
	return nil
}

// Values lists the table's words in order, as httpwire reads an enum's members.
func Values(words []string) []string {
	return slices.DeleteFunc(slices.Clone(words), func(w string) bool { return w == "" })
}
