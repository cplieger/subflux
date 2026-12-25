package media

import "testing"

func TestExternalIDsOf(t *testing.T) {
	all := ExternalIDs{TVDB: 121, TMDB: 1399, IMDb: 944947}
	for name, c := range map[string]struct {
		ids    ExternalIDs
		scheme Scheme
		want   uint64 // 0 unknown
	}{
		"TVDB":                 {all, TVDB, 121},
		"TMDB":                 {all, TMDB, 1399},
		"IMDb":                 {all, IMDb, 944947},
		"none":                 {all, None, 0},
		"an unknown scheme":    {all, IMDb + 1, 0},
		"an id it has not":     {ExternalIDs{IMDb: 944947}, TMDB, 0},
		"an id over the bound": {ExternalIDs{TMDB: 1 << 53}, TMDB, 0},
	} {
		t.Run(name, func(t *testing.T) {
			if id, ok := c.ids.Of(c.scheme); ok != (c.want != 0) || ok && id != c.want {
				t.Errorf("Of = %d, %v; want %d", id, ok, c.want)
			}
		})
	}
}

func TestValidBounds(t *testing.T) {
	for id, want := range map[uint64]bool{0: false, 1: true, 1<<53 - 1: true, 1 << 53: false} {
		if got := ValidExternalID(id); got != want {
			t.Errorf("ValidExternalID(%d) = %v; want %v", id, got, want)
		}
	}
	for n, want := range map[int]bool{-1: false, 0: true, 65535: true, 65536: false} {
		if got := ValidEpisodeNumber(n); got != want {
			t.Errorf("ValidEpisodeNumber(%d) = %v; want %v", n, got, want)
		}
	}
}
