package media

import (
	"github.com/cplieger/subflux/internal/enumtext"
	"github.com/cplieger/subflux/internal/errtext"
)

var (
	kindNames   = []string{Episode: "episode", Movie: "movie"}
	schemeNames = []string{None: "none", TVDB: "tvdb", TMDB: "tmdb", IMDb: "imdb"}
)

var errZeroKey = errtext.New("the zero key has no text")

// MarshalText is String; the zero Key, which UnmarshalText would refuse, is
// an error rather than "".
func (k Key) MarshalText() ([]byte, error) {
	if k == (Key{}) {
		return nil, errZeroKey
	}
	return []byte(k.String()), nil
}

// UnmarshalText is ParseKey, leaving k unchanged on a refusal.
func (k *Key) UnmarshalText(b []byte) error {
	v, err := ParseKey(string(b))
	if err == nil {
		*k = v
	}
	return err
}

// MarshalText is String; the zero RootKey is an error rather than "".
func (r RootKey) MarshalText() ([]byte, error) {
	if r == (RootKey{}) {
		return nil, errZeroKey
	}
	return []byte(r.String()), nil
}

// UnmarshalText is ParseRootKey, leaving r unchanged on a refusal.
func (r *RootKey) UnmarshalText(b []byte) error {
	v, err := ParseRootKey(string(b))
	if err == nil {
		*r = v
	}
	return err
}

// MarshalText is episode or movie.
func (k Kind) MarshalText() ([]byte, error) {
	return enumtext.Marshal(kindNames, "kind", k)
}

// UnmarshalText refuses every spelling but MarshalText's.
func (k *Kind) UnmarshalText(b []byte) error {
	return enumtext.Unmarshal(kindNames, "kind", b, k)
}

// Values lists the words MarshalText writes.
func (Kind) Values() []string { return enumtext.Values(kindNames) }

// MarshalText is none, tvdb, tmdb or imdb.
func (s Scheme) MarshalText() ([]byte, error) {
	return enumtext.Marshal(schemeNames, "scheme", s)
}

// UnmarshalText refuses every spelling but MarshalText's.
func (s *Scheme) UnmarshalText(b []byte) error {
	return enumtext.Unmarshal(schemeNames, "scheme", b, s)
}

// Values lists the words MarshalText writes.
func (Scheme) Values() []string { return enumtext.Values(schemeNames) }
