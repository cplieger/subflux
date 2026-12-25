package invented

import (
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/provider"
)

// Entry describes a site that has everything in these languages.
func Entry(name string, langs ...string) provider.Entry {
	pairs := make([]language.WirePair, 0, len(langs))
	for _, l := range langs {
		pairs = append(pairs, provider.WirePairs(l, l)...)
	}
	return provider.Entry{ID: provider.ProviderID(name), Summary: "An invented site.", Languages: language.MustProviderMap(pairs)}
}
