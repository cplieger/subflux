package tvsubtitles

import (
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/provider"
)

// languages are the site's flag codes, images/flags/<code>.gif, from the
// Bazarr+ catalog's table (THIRD_PARTY_NOTICES.md); testdata/README.md marks
// each code block-attested or page-listed. cn names no script, since one
// file cannot tell the script of every cn file.
var languages = language.MustProviderMap(provider.WirePairs(
	"ar", "ar", "bg", "bg", "br", "pt-BR", "cn", "zh", "cz", "cs", "da", "da",
	"de", "de", "en", "en", "es", "es", "fi", "fi", "fr", "fr", "gr", "el",
	"hu", "hu", "it", "it", "jp", "ja", "ko", "ko", "nl", "nl", "pl", "pl",
	"pt", "pt-PT", "ro", "ro", "ru", "ru", "sv", "sv", "tr", "tr", "ua", "uk",
))
