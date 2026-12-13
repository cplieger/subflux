package tmdbcatalogue

import (
	"regexp"

	"github.com/cplieger/go/errcode"
	"github.com/cplieger/subflux/internal/formschema"
	"go.yaml.in/yaml/v4"
)

// SectionKey is the metadata section's key in config.yaml.
const SectionKey = "metadata"

const (
	fieldToken = "tmdb_token"
	// maxTokenBytes bounds the token; TMDB's API read access tokens are JWTs
	// of a few hundred bytes.
	maxTokenBytes = 2048
)

// tokenText is RFC 6750's b64token, the only text a bearer header carries.
var tokenText = regexp.MustCompile(`^[A-Za-z0-9\-._~+/]+=*$`)

// Schema is the metadata section's form.
var Schema = formschema.Schema{Fields: []formschema.Field{{
	Key: fieldToken, Label: "TMDB token", Kind: formschema.Secret,
	Help: "The API read access token from the API page of your TMDB account's settings. subflux reads a show's episode order from TMDB with it when the show's source numbers it by a TMDB episode group.",
}}}

// Config is the metadata section. Its zero value holds no token.
type Config struct{ token string }

// ParseConfig decodes the metadata section, n being its node or nil when
// absent, reporting each error at metadata.<key>.
func ParseConfig(n *yaml.Node) (Config, []formschema.FieldError) {
	vals, errs := Schema.Decode(n)
	if len(errs) > 0 {
		return Config{}, formschema.Prefix(SectionKey, errs)
	}
	c := Config{token: vals.Secret(fieldToken)}
	if c.token != "" && (len(c.token) > maxTokenBytes || !tokenText.MatchString(c.token)) {
		return Config{}, formschema.Prefix(SectionKey, []formschema.FieldError{{
			Path: fieldToken, Code: errcode.FieldMalformed, Message: "must be the API read access token from your TMDB account, copied whole: up to 2048 letters, digits and - . _ ~ + /, ending in any = signs",
		}})
	}
	return c, nil
}

// Token is the TMDB API read access token, "" when none is set.
func (c Config) Token() string { return c.token }
