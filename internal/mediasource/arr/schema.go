// Package arr is what the Sonarr and Radarr adapters share: their form,
// error classifier, history cursor, tags, root folders and the poster's
// two-zone fetch. arrapi v3's sonarr and radarr clients have no common type, so arr
// takes their values and functions, never a client.
package arr

import (
	"net/url"
	"strings"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/formschema"
)

// Values is an arr entry's decoded settings.
type Values struct{ URL, APIKey, PublicURL string }

// LinkBase is the base a root's Link is built under: public_url, else url.
func (v Values) LinkBase() string {
	if v.PublicURL != "" {
		return v.PublicURL
	}
	return v.URL
}

// Schema is the form both apps share: url and api_key required, public_url
// optional; app names the application in labels and help. url and api_key
// only reach the app and public_url only builds links, so no field selects
// what is read.
func Schema(app string) formschema.Schema {
	return formschema.Schema{Fields: []formschema.Field{
		{Key: "url", Label: app + " URL", Help: "The address subflux reaches " + app + " at.", Kind: formschema.String, Required: true, Identity: formschema.IdentityConnection},
		{Key: "api_key", Label: "API key", Help: app + " > Settings > General > API Key.", Kind: formschema.Secret, Required: true},
		{Key: "public_url", Label: "Public URL", Help: "The address your browser opens " + app + " at; enables links to its pages.", Kind: formschema.String, Identity: formschema.IdentityDisplay},
	}}
}

var (
	errBadURL       = errtext.New("url must be an absolute http or https URL with a host and no user name or password, query or fragment")
	errBadKey       = errtext.New("api_key must hold only letters, digits, '.', '_' and '-'")
	errBadPublicURL = errtext.New("public_url must be an absolute http or https URL with a host and no query or fragment")
)

// keyAlphabet is every byte arrapi's client accepts in a key.
const keyAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789._-"

// ReadValues reads an entry decoded by Schema, whose Required fields refuse
// an absent or empty url and api_key. It refuses a url that plainHTTP
// refuses or that carries user information, a key outside keyAlphabet, and
// a public_url that plainHTTP refuses, each with a sentence naming the
// field and never the value; a link drops public_url's user information.
func ReadValues(vals formschema.Values) (Values, error) {
	v := Values{URL: vals.String("url"), APIKey: vals.Secret("api_key"), PublicURL: vals.String("public_url")}
	if u, ok := plainHTTP(v.URL); !ok || u.User != nil {
		return Values{}, errBadURL
	}
	if strings.ContainsFunc(v.APIKey, func(r rune) bool { return !strings.ContainsRune(keyAlphabet, r) }) {
		return Values{}, errBadKey
	}
	if _, ok := plainHTTP(v.PublicURL); v.PublicURL != "" && !ok {
		return Values{}, errBadPublicURL
	}
	return v, nil
}

// plainHTTP parses raw when it is an absolute http or https URL with a host
// and no query or fragment.
func plainHTTP(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || strings.ContainsAny(raw, "?#") {
		return nil, false
	}
	return u, true
}
