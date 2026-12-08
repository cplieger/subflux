package moviesubtitles

import (
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/provider"
)

// languages are the site's block labels, lower case, from the Bazarr+
// catalog's table (THIRD_PARTY_NOTICES.md) in the site's own spelling of
// Brazilian Portuguese; testdata/README.md marks each label block-attested
// or page-listed.
var languages = language.MustProviderMap(provider.WirePairs(
	"arabic", "ar", "english", "en", "french", "fr", "german", "de",
	"greek", "el", "hungarian", "hu", "italian", "it", "polish", "pl",
	"portugese(br)", "pt-BR", "russian", "ru", "spanish", "es", "turkish", "tr", //nolint:misspell // the site's spelling
	"ukrainian", "uk",
))
