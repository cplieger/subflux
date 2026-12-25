package animetosho

import (
	"sync"

	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/animemap"
)

// ID is AnimeTosho's provider id.
const ID provider.ProviderID = "animetosho"

// languages lists every language with a name: an attachment's ISO 639-2 language
// names no region or script.
var languages = sync.OnceValue(func() language.ProviderMap { return animemap.Languages() })

// NewEntry is AnimeTosho's row of the provider table, reading m, the
// process's anime map, from every adapter it builds.
func NewEntry(m *animemap.Map) provider.Entry {
	return provider.Entry{
		ID:        ID,
		Summary:   "Anime subtitles from the releases AnimeTosho indexes, found by AniDB episode; needs no account.",
		Hosts:     append([]string{feedHost, storageHost}, animemap.Hosts()...),
		Schema:    formschema.Schema{},
		Languages: languages(),
		New: func(c provider.Client, _ formschema.Values) (provider.Adapter, error) {
			return &adapter{c: c, m: m}, nil
		},
	}
}
