package language

import "strings"

// ISO3 is the ISO 639-3 code of t's own language subtag (fra for fr-CA, nob
// for nb, nor for no), the one way subflux turns a tag into a three-letter
// code; false for the zero Tag and a tag langtag gives no code.
func ISO3(t Tag) (string, bool) {
	code := t.t.ISO3()
	return code, code != ""
}

// ISO1 is the ISO 639-1 code of t's own language subtag (fr for fra or
// fr-CA, nb for nob); false for the zero Tag and a language with no
// two-letter code.
func ISO1(t Tag) (string, bool) {
	own, _, _ := strings.Cut(t.String(), "-")
	return own, len(own) == 2
}
