package media

import (
	"encoding/json"
	"testing"
)

// TMDB 109907 is both the film Hate Story and the series First Ladies.
func TestEveryKindAndSchemeRoundTrips(t *testing.T) {
	const id = 109907
	ids := ExternalIDs{TVDB: id, TMDB: id, IMDb: id}
	want := map[Kind]map[Scheme]string{
		Movie:   {TVDB: "tvdbmovie-109907", TMDB: "tmdb-109907", IMDb: "tt0109907"},
		Episode: {TVDB: "tvdb-109907-s01e02", TMDB: "tmdbtv-109907-s01e02", IMDb: "imdbtv-tt0109907-s01e02"},
	}
	seen := map[string]bool{}
	for _, kind := range []Kind{Episode, Movie} {
		for _, s := range []Scheme{TVDB, TMDB, IMDb} {
			n := Numbering{Scheme: s}
			if kind == Episode {
				n.Season, n.Episode = 1, 2
			}
			k, ok := Choose(kind, ids, n)
			if !ok || k.String() != want[kind][s] {
				t.Errorf("Choose(%d, %d) = %q, %v; want %q", kind, s, k, ok, want[kind][s])
				continue
			}
			if back, err := ParseKey(k.String()); err != nil || back != k {
				t.Errorf("ParseKey(%q) = %q, %v", k, back, err)
			}
			if back, err := KeyFromBytes(k.Bytes()); err != nil || back != k {
				t.Errorf("KeyFromBytes(%q) = %q, %v", k, back, err)
			}
			if back, err := ParseRootKey(k.Root().String()); err != nil || back != k.Root() {
				t.Errorf("ParseRootKey(%q) = %q, %v", k.Root(), back, err)
			}
			if back, err := RootKeyFromBytes(k.Root().Bytes()); err != nil || back != k.Root() {
				t.Errorf("RootKeyFromBytes(%q) = %q, %v", k.Root(), back, err)
			}
			b, err := json.Marshal(k)
			var back Key
			if err != nil || json.Unmarshal(b, &back) != nil || back != k {
				t.Errorf("JSON of %q = %s, %v, back %q", k, b, err, back)
			}
			if seen[string(k.Root().Bytes())] {
				t.Errorf("%q shares its root bytes with another kind or scheme", k)
			}
			seen[string(k.Root().Bytes())] = true
		}
	}
}

func TestMovieKeysByItsSchemeAlone(t *testing.T) {
	all := ExternalIDs{TVDB: 121, TMDB: 1399, IMDb: 944947}
	cases := []struct {
		name string
		ids  ExternalIDs
		n    Numbering
		want string // "" unidentified
	}{
		{"by IMDb though TMDB is known", all, Numbering{Scheme: IMDb}, "tt0944947"},
		{"by TVDB", all, Numbering{Scheme: TVDB}, "tvdbmovie-121"},
		{"no fallback when the scheme's id is unknown", ExternalIDs{IMDb: 944947}, Numbering{Scheme: TMDB}, ""},
		{"under None", all, Numbering{}, ""},
		{"with a season or episode", all, Numbering{Scheme: TMDB, Episode: 1}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if k, ok := Choose(Movie, c.ids, c.n); ok != (c.want != "") || k.String() != c.want {
				t.Errorf("Choose = %q, %v; want %q", k, ok, c.want)
			}
		})
	}
}
