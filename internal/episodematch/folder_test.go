package episodematch

import (
	"slices"
	"testing"

	"github.com/cplieger/subflux/internal/epmarker"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/mediasource"
)

func TestReadPackFolders(t *testing.T) {
	for name, want := range map[string]epmarker.Marker{
		"Show/Season 1/01.srt":                 {Season: 1, Episode: 1},
		`Show\S03\01.srt`:                      {Season: 3, Episode: 1},
		"Show.S01-S02/Season 1/English/02.srt": {Season: 1, Episode: 2},
		"Subs/03.srt":                          {Season: 2, Episode: 3},
		"Season 0/01.srt":                      {Season: 0, Episode: 1},
		"Specials/01.srt":                      {Season: 0, Episode: 1},
		"Show.S01-S03/04.srt":                  {Season: 2, Episode: 4},
		"Season 1-3/05.srt":                    {Season: 2, Episode: 5},
		"Seasons 1 & 3/05.srt":                 {Season: 2, Episode: 5},
		"Staffel 1/06.srt":                     {Season: 1, Episode: 6},
		"3. Sezon/06.srt":                      {Season: 3, Episode: 6},
		"Show - Saison 03 VF/07.srt":           {Season: 3, Episode: 7},
	} {
		got := ReadPack([]string{name}, 2)[0]
		if !slices.Equal(got.Claims, []epmarker.Marker{want}) || !got.Bare || got.Special != (want.Season == 0) {
			t.Errorf("%s reads %+v; want %v bare", name, got, want)
		}
	}
}

// TestEpisodeFolders: a file whose name states no episode is of the one its
// folder names, whatever number it begins with.
func TestEpisodeFolders(t *testing.T) {
	pack := []string{"Subs/Show.S01E01.1080p/2_English.srt", "Subs/Show.S01E02.1080p/2_English.srt", "Season 2/Episode 03/en.srt", "E04/2_English.srt", "S01E05/Show.S01E06.srt"}
	want := []epmarker.Marker{{Season: 1, Episode: 1}, {Season: 1, Episode: 2}, {Season: 2, Episode: 3}, {Season: 1, Episode: 4}, {Season: 1, Episode: 6}}
	for i, got := range ReadPack(pack, 1) {
		if !slices.Equal(got.Claims, want[i:i+1]) || got.Bare {
			t.Errorf("%s reads %+v; want %v", pack[i], got, want[i])
		}
	}
}

// TestLooseNumbersInFolders: the same bare number in two folders that state
// no season may be two episodes.
func TestLooseNumbersInFolders(t *testing.T) {
	s := synthetic(t, "official", []mediasource.Item{item(1, 1, "Alpha"), item(1, 2, "Beta")}, nil)
	two := []string{"DVD A/01.srt", "DVD A/02.srt", "DVD B/01.srt"}
	wantCompare(t, choose(s, 0, language.Standard, two...), 0, 2)
	wantTaken(t, choose(s, 1, language.Standard, two...), 1, true)
	wantTaken(t, Select(&Input{Series: s, Members: members(two...), Item: 0, Variant: language.Standard, Manual: true}), 0, true)
	wantTaken(t, choose(s, 0, language.Standard, "Bonus/01.srt", "Season 1/01.srt", "Season 1/02.srt"), 1, true)
}
