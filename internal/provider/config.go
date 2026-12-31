package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/core/textsafe"
	"github.com/cplieger/go/keyenc"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/number"
)

// Login is what a person needs at a provider.
type Login uint8

const (
	// NoLogin needs nothing.
	NoLogin Login = iota
	// KeyLogin needs an API key.
	KeyLogin
	// UserKeyLogin needs a user name and that user's own key.
	UserKeyLogin
	// PasswordLogin needs a user name, its password and an API key.
	PasswordLogin
)

func (l Login) user() bool     { return l == UserKeyLogin || l == PasswordLogin }
func (l Login) password() bool { return l == PasswordLogin }
func (l Login) key() bool      { return l != NoLogin }

// Account is what an adapter signs in and searches with.
type Account struct {
	Password masked.Secret
	APIKey   masked.Secret
	Username string
	Options  Options
}

// Options are the search options only some providers have.
type Options struct {
	UseHash   bool `json:"use_hash"`
	IncludeAI bool `json:"include_ai_translated"`
	IncludeMT bool `json:"include_machine_translated"`
}

// Config is one provider as it is set up.
type Config struct {
	Account Account
	ID      ProviderID
	// Languages are the wanted languages the provider is asked for, all when there
	// is none.
	Languages []language.Tag
	Priority  int
	Enabled   bool
}

// Equal reports whether c and o are the same.
func (c *Config) Equal(o *Config) bool {
	a, b := &c.Account, &o.Account
	return c.ID == o.ID && c.Priority == o.Priority && c.Enabled == o.Enabled && slices.Equal(c.Languages, o.Languages) &&
		a.Username == b.Username && a.Options == b.Options && a.Password.Equal(b.Password) && a.APIKey.Equal(b.APIKey)
}

// Site is a provider's section of the settings, one shape for all. Its
// secrets are kept beside it.
type Site struct {
	// Options are all off for a provider without any.
	Options Options `json:"options"`
	// Username is empty for a provider that asks for none.
	Username string `json:"username"`
	// Languages are those of the wanted ones it is asked for, all when there is none.
	Languages []language.Tag `json:"languages"`
	// Priority breaks a tie between equally ranked subtitles of two sites,
	// the lower one first.
	Priority number.Count `json:"priority"`
	Enabled  bool         `json:"enabled"`
}

// Section is a provider's section in the store.
type Section = settings.Section[Site]

const (
	sectionPrefix  = "site_"
	fieldEnabled   = "enabled"
	fieldOptions   = "options"
	fieldPriority  = "priority"
	fieldUsername  = "username"
	fieldLanguages = "languages"
	secretPassword = "password"
	secretKey      = "api_key"

	maxPriority = 100
	maxUsername = 255
	// maxLanguages is how many the languages section can name.
	maxLanguages = 32
)

// NewSection is e's section, switched off until somebody switches it on.
func (e *Entry) NewSection() *Section {
	login, options := e.Login, e.Options
	s := &Section{
		Name: sectionPrefix + string(e.ID),
		Default: func() Site {
			if !options {
				return Site{Languages: []language.Tag{}}
			}
			return Site{Languages: []language.Tag{}, Options: Options{UseHash: true}}
		},
		Check: func(f settings.Findings, v Site) { checkSite(f, &v, login, options) },
	}
	if login.password() {
		s.Secrets = append(s.Secrets, settings.Secret{Name: secretPassword, For: []string{fieldUsername}})
	}
	if login.key() {
		of := settings.Always
		if login == UserKeyLogin {
			of = []string{fieldUsername}
		}
		s.Secrets = append(s.Secrets, settings.Secret{Name: secretKey, For: of})
	}
	return s
}

func checkSite(f settings.Findings, v *Site, login Login, options bool) {
	if v.Priority < 0 || v.Priority > maxPriority {
		f.RefuseRange(fieldPriority, errcode.Range{Min: new(int64(0)), Max: new(int64(maxPriority)), Of: errcode.RangeValue}, fieldPriority)
	}
	switch {
	case v.Username == "" && login.user() && v.Enabled:
		f.Refuse(fieldUsername, errcode.FieldRequired, fieldUsername, fieldEnabled)
	case v.Username != "" && (!login.user() || len(v.Username) > maxUsername || !utf8.ValidString(v.Username) || strings.ContainsFunc(v.Username, textsafe.IsUnsafeSingleLine)):
		f.Refuse(fieldUsername, errcode.FieldMalformed, fieldUsername)
	}
	checkLanguages(f, v.Languages)
	if !options && v.Options != (Options{}) {
		f.Refuse(fieldOptions, errcode.FieldMalformed, fieldOptions)
	}
}

func checkLanguages(f settings.Findings, ls []language.Tag) {
	if len(ls) > maxLanguages {
		f.RefuseRange(fieldLanguages, errcode.Range{Min: new(int64(0)), Max: new(int64(maxLanguages)), Of: errcode.RangeItems}, fieldLanguages)
	}
	for i, l := range ls {
		if slices.Contains(ls[:i], l) {
			f.Refuse(fmt.Sprintf("%s[%d]", fieldLanguages, i), errcode.FieldDuplicate, fieldLanguages)
		}
	}
}

// Read is e as s holds it, switched off when this version no longer takes it.
func (e *Entry) Read(ctx context.Context, q sqlitestore.Queryer, s *Section) (Config, error) {
	stored, err := s.Stored(ctx, q)
	if err != nil {
		return Config{}, err
	}
	secrets := map[string]masked.Secret{}
	for _, sec := range s.Secrets {
		if secrets[sec.Name], _, err = s.Secret(ctx, q, sec.Name); err != nil {
			return Config{}, err
		}
	}
	c := e.Config(&stored.Value, secrets)
	c.Enabled = c.Enabled && len(stored.Invalid) == 0
	return c, nil
}

// Config is e with v and secrets, by the names of e's section.
func (e *Entry) Config(v *Site, secrets map[string]masked.Secret) Config {
	return Config{ID: e.ID, Enabled: v.Enabled, Priority: int(v.Priority), Languages: v.Languages, Account: Account{Username: v.Username, Password: secrets[secretPassword], APIKey: secrets[secretKey], Options: v.Options}}
}

// Complete reports whether a holds all that e asks for.
func (e *Entry) Complete(a *Account) bool {
	return (!e.Login.user() || a.Username != "") && (!e.Login.password() || !a.Password.IsZero()) && (!e.Login.key() || !a.APIKey.IsZero())
}

// Credential is the keyenc join of what a person needs at e, "" for nothing:
// what tells one credential's state from another's.
func Credential(e *Entry, a *Account) string {
	if e.Login == NoLogin {
		return ""
	}
	return keyenc.Join(a.Username, a.Password.Reveal(), a.APIKey.Reveal())
}
