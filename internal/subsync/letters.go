package subsync

import (
	"bytes"
	"html"
	"regexp"
	"unicode"
	"unicode/utf8"
)

// letterRef is one complete HTML character reference. The decoder alone would
// also take an incomplete one, such as the start of a query string.
var letterRef = regexp.MustCompile(`&(?:[A-Za-z][A-Za-z0-9]{1,30}|#0*[0-9]{1,7}|#[xX]0*[A-Fa-f0-9]{1,6});`)

var textLine = regexp.MustCompile(`[^\r\n]+`)

// decodeLetters writes the letters that some providers escape, "N&atilde;o", as
// they are: accented Latin letters alone, so no markup, line break or further
// reference comes of it. A line with times stays as it is.
func decodeLetters(data []byte) []byte {
	if bytes.IndexByte(data, '&') < 0 {
		return data
	}
	return textLine.ReplaceAllFunc(data, func(line []byte) []byte {
		if bytes.Contains(line, []byte("-->")) {
			return line
		}
		return letterRef.ReplaceAllFunc(line, func(ref []byte) []byte {
			decoded := html.UnescapeString(string(ref))
			r, n := utf8.DecodeRuneInString(decoded)
			if n == len(decoded) && r >= utf8.RuneSelf && unicode.IsLetter(r) && unicode.Is(unicode.Latin, r) {
				return []byte(decoded)
			}
			return ref
		})
	})
}
