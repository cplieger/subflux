// Package titlenorm normalizes titles for comparison, as search and the
// providers read them.
package titlenorm

import (
	"strings"
	"unicode"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

var titleSeparators = strings.NewReplacer(".", " ", "-", " ", "_", " ", ":", " ")

// Normalize case folds s, drops its diacritics (NFKD, combining marks
// removed) and apostrophes, spells a dotless i and a fraction slash as i
// and "/", and folds its separators to single spaces, so "Amélie" is
// "amelie" and "Bob's" is "bobs". Invalid UTF-8 becomes U+FFFD first: NFKD
// passes an invalid byte through and can leave the letter after it
// composed. ToLower follows Fold for golang/go#46101 (Fold swaps
// Cherokee's two cases). Either would make a second pass change the result.
func Normalize(s string) string {
	var b strings.Builder
	folded := strings.ToLower(cases.Fold().String(norm.NFKD.String(strings.ToValidUTF8(s, "\uFFFD"))))
	for _, r := range folded {
		switch {
		case unicode.Is(unicode.Mn, r), r == '\'', r == '\u2019', r == '\u02bc':
		case r == '\u0131':
			b.WriteByte('i')
		case r == '\u2044':
			b.WriteByte('/')
		default:
			b.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(titleSeparators.Replace(b.String())), " ")
}
