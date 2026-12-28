package tmdbcatalogue

import "github.com/cplieger/go/sqlitestore/settings"

// SecretToken is the metadata section's one secret: the API read access token
// of a TMDB account.
const SecretToken = "tmdb_token"

// Metadata is the metadata section, which has a secret and no value.
type Metadata struct{}

// NewSection is the metadata section.
func NewSection() *settings.Section[Metadata] {
	return &settings.Section[Metadata]{Name: "metadata", Secrets: []settings.Secret{{Name: SecretToken, For: settings.Always}}}
}
