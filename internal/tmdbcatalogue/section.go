package tmdbcatalogue

import (
	"regexp"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/sqlitestore/settings"
)

// SecretToken is the metadata section's one secret: the API read access token
// of a TMDB account.
const SecretToken = "tmdb_token"

// tokenText is RFC 6750's b64token, the only text a bearer header carries.
var tokenText = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)

// Sendable reports whether token can be sent as one: TMDB's are a few hundred bytes.
func Sendable(token masked.Secret) bool {
	s := token.Reveal()
	return len(s) <= 2048 && tokenText.MatchString(s)
}

// Metadata is the metadata section, which has a secret and no value.
type Metadata struct{}

// NewSection is the metadata section.
func NewSection() *settings.Section[Metadata] {
	return &settings.Section[Metadata]{Name: "metadata", Secrets: []settings.Secret{{Name: SecretToken, For: settings.Always}}}
}
