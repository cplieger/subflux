package media

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/cplieger/subflux/internal/errtext"
)

// RootKey names a movie or a series. Only Choose, ParseKey,
// ParseRootKey and Key.Root build one, so every non-zero RootKey is valid.
type RootKey struct {
	kind   Kind
	scheme Scheme
	id     uint64
}

// Key names a movie or one episode of a series. Only Choose, ParseKey and
// RootKey.At build one, so every non-zero Key is valid; a movie's season and
// episode are zero.
type Key struct {
	root            RootKey
	season, episode uint16
}

const maxKeyText = 64

// keyPrefixes spell each kind and scheme a key can hold; no prefix is a prefix
// of another's text, so parsing takes the first that matches.
var keyPrefixes = [...]struct {
	text   string
	kind   Kind
	scheme Scheme
}{
	{"tmdb-", Movie, TMDB},
	{"tt", Movie, IMDb},
	{"tvdbmovie-", Movie, TVDB},
	{"tvdb-", Episode, TVDB},
	{"tmdbtv-", Episode, TMDB},
	{"imdbtv-tt", Episode, IMDb},
}

// Root is the movie itself, or the series an episode belongs to.
func (k Key) Root() RootKey { return k.root }

// Place is the season and episode an episode's key names, zeros for a movie's.
func (k Key) Place() (season, episode int) { return int(k.season), int(k.episode) }

// IsEpisode reports whether k names an episode of a series.
func (k Key) IsEpisode() bool { return k.root.kind == Episode }

// At is the key of r's episode at season and episode, or of the movie r is,
// whatever they are; false for a number no key holds.
func (r RootKey) At(season, episode int) (Key, bool) {
	if r.kind == Movie {
		return Key{root: r}, true
	}
	s, sok := toUint16(season)
	e, eok := toUint16(episode)
	return Key{root: r, season: s, episode: e}, sok && eok && r.kind == Episode
}

// Scheme is the scheme whose id names the root.
func (r RootKey) Scheme() Scheme { return r.scheme }

// ID is the root's id in its Scheme.
func (r RootKey) ID() uint64 { return r.id }

// String is the canonical text: tmdb-<id>, tt<id> or tvdbmovie-<id> for a
// movie; tvdb-<id>, tmdbtv-<id> or imdbtv-tt<id> for a series. Ids are
// decimal with no leading zero, IMDb's padded to seven digits. "" for the
// zero RootKey.
func (r RootKey) String() string {
	for _, p := range keyPrefixes {
		if p.kind == r.kind && p.scheme == r.scheme {
			return p.text + idText(r.scheme, r.id)
		}
	}
	return ""
}

// String is a movie's root text, or a series' root text followed by
// -s<season>e<episode>, each padded to two digits. "" for the zero Key.
func (k Key) String() string {
	if k.root.kind != Episode {
		return k.root.String()
	}
	return fmt.Sprintf("%s-s%02de%02d", k.root, k.season, k.episode)
}

// ParseKey is String's inverse, refusing every other spelling, a series root
// and any text over 64 bytes.
func ParseKey(s string) (Key, error) {
	if len(s) > maxKeyText {
		return Key{}, errTextTooLong
	}
	r, rest, ok := parseRoot(s)
	switch {
	case ok && r.kind == Movie && rest == "":
		return Key{root: r}, nil
	case ok && r.kind == Episode:
		if season, episode, ok := parseEpisode(rest); ok {
			return Key{root: r, season: season, episode: episode}, nil
		}
	}
	return Key{}, errtext.Errorf("a %d-byte text is not an episode or movie key", len(s))
}

// ParseRootKey is RootKey.String's inverse, refusing every other spelling, an
// episode key and any text over 64 bytes.
func ParseRootKey(s string) (RootKey, error) {
	if len(s) > maxKeyText {
		return RootKey{}, errTextTooLong
	}
	if r, rest, ok := parseRoot(s); ok && rest == "" {
		return r, nil
	}
	return RootKey{}, errtext.Errorf("a %d-byte text is not a series or movie key", len(s))
}

var errTextTooLong = errtext.Errorf("a key's text is at most %d bytes", maxKeyText)

func parseRoot(s string) (RootKey, string, bool) {
	for _, p := range keyPrefixes {
		rest, ok := strings.CutPrefix(s, p.text)
		if !ok {
			continue
		}
		digits, rest := cutDigits(rest)
		id, err := strconv.ParseUint(digits, 10, 64)
		if err != nil || !ValidExternalID(id) || idText(p.scheme, id) != digits {
			return RootKey{}, "", false
		}
		return RootKey{kind: p.kind, scheme: p.scheme, id: id}, rest, true
	}
	return RootKey{}, "", false
}

func parseEpisode(s string) (season, episode uint16, ok bool) {
	if s, ok = strings.CutPrefix(s, "-s"); !ok {
		return 0, 0, false
	}
	if season, s, ok = cutNumber(s); !ok {
		return 0, 0, false
	}
	if s, ok = strings.CutPrefix(s, "e"); !ok {
		return 0, 0, false
	}
	if episode, s, ok = cutNumber(s); !ok || s != "" {
		return 0, 0, false
	}
	return season, episode, true
}

// cutNumber reads a season or episode written with at least two digits and
// no other leading zero.
func cutNumber(s string) (n uint16, rest string, ok bool) {
	digits, rest := cutDigits(s)
	v, err := strconv.ParseUint(digits, 10, 16)
	if err != nil || fmt.Sprintf("%02d", v) != digits {
		return 0, "", false
	}
	return uint16(v), rest, true
}

func cutDigits(s string) (digits, rest string) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return s[:i], s[i:]
}

func idText(s Scheme, id uint64) string {
	if s == IMDb {
		return fmt.Sprintf("%07d", id)
	}
	return strconv.FormatUint(id, 10)
}
