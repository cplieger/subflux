package arr

import (
	"strings"

	"github.com/cplieger/subflux/internal/language"
)

// metaNames are the lowercased Sonarr and Radarr language values that name
// no language; language.FromName would read "any" as the code for Anyin.
var metaNames = map[string]struct{}{"unknown": {}, "any": {}, "original": {}}

// otherEnglishNames maps lowercased English names Sonarr and Radarr use that
// CLDR en spells otherwise, each pinned by testdata/arr-languages.txt.
var otherEnglishNames = map[string]string{
	"spanish (latino)": "es-419",
	"flemish":          "nl-BE",
	"bengali":          "bn",
}

// languageName reads a language Sonarr or Radarr names, in any case: a name
// from their Language.cs, or what language.FromName reads (English names and
// the ISO 639-2 codes older API generations send). It answers false for the
// arr values Unknown, Any and Original and for what FromName refuses.
func languageName(name string) (language.Tag, bool) {
	key := strings.ToLower(strings.TrimSpace(name))
	if _, meta := metaNames[key]; meta {
		return language.Tag{}, false
	}
	if tag, ok := otherEnglishNames[key]; ok {
		return language.Parse(tag)
	}
	return language.FromName(name)
}
