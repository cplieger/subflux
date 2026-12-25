package jellyfin

import (
	"slices"
	"testing"

	"github.com/cplieger/jellyapi"
)

// TestCandidateNames: each library type searches the names Jellyfin gives
// the video's movie (its folder, or its file when loose, cleaned of tags
// and year), series (its top folder, cleaned) or home video (its file
// stem as is); an untyped or mixed library tries all three in that order.
func TestCandidateNames(t *testing.T) {
	movie := func(name string) search { return search{kind: jellyapi.KindMovie, name: name} }
	video := func(name string) search { return search{kind: jellyapi.KindVideo, name: name} }
	series := func(name, folder string) search {
		return search{kind: jellyapi.KindSeries, name: name, folder: folder}
	}
	for _, c := range []struct {
		name, lib, collection, file string
		want                        []search
	}{
		{"movie folder", "/movies", "movies", "/movies/Probe Movie (2020)/Probe Movie (2020).mkv", []search{movie("Probe Movie")}},
		{"loose movie file", "/movies", "movies", "/movies/Film (2020).mkv", []search{movie("Film")}},
		{"id tag", "/movies", "movies", "/movies/Film (2020) [imdbid-tt0123456]/Film.mkv", []search{movie("Film")}},
		{"id and edition tags", "/movies", "movies", "/movies/Film (2020) [imdbid-tt0123456] {edition-Director}/Film.mkv", []search{movie("Film")}},
		{"grouping folder", "/movies", "movies", "/movies/Marvel/Iron Man (2008)/Iron Man (2008).mkv", []search{movie("Iron Man")}},
		{"one year stripped", "/movies", "movies", "/movies/Film (1999) (2020)/Film.mkv", []search{movie("Film (1999)")}},
		{"digit name", "/movies", "movies", "/movies/1917 (2019)/1917.mkv", []search{movie("1917")}},
		{"name with no letter", "/movies", "movies", "/movies/(2020)/(2020).mkv", nil},
		{"library at the root", "/", "movies", "/Film (2020).mkv", []search{movie("Film")}},
		{"series folder", "/tv", "tvshows", "/tv/Show (2019)/Season 01/Show - S01E01.mkv", []search{series("Show", "/tv/Show (2019)")}},
		{"loose episode file", "/tv", "tvshows", "/tv/Show - S01E01.mkv", nil},
		{"home video", "/home", "homevideos", "/home/Holiday/Sample Clip.mkv", []search{video("Sample Clip")}},
		{"home video stem uncleaned", "/home", "homevideos", "/home/Clip (2020) [x].mkv", []search{video("Clip (2020) [x]")}},
		{
			"mixed movie", "/mixed", "mixed", "/mixed/Mixed Film (2021)/Mixed Film (2021).mkv",
			[]search{movie("Mixed Film"), video("Mixed Film (2021)"), series("Mixed Film", "/mixed/Mixed Film (2021)")},
		},
		{
			"untyped episode", "/mixed", "", "/mixed/Mixed Show/Season 01/Mixed Show - S01E01.mkv",
			[]search{movie("Season 01"), video("Mixed Show - S01E01"), series("Mixed Show", "/mixed/Mixed Show")},
		},
		{"untyped loose file", "/mixed", "", "/mixed/Clip (2020).mkv", []search{movie("Clip"), video("Clip (2020)")}},
		{"other library type", "/music", "music", "/music/Album/Track.mkv", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := searches(c.lib, c.collection, c.file); !slices.Equal(got, c.want) {
				t.Errorf("searches(%q, %q, %q) = %+v, want %+v", c.lib, c.collection, c.file, got, c.want)
			}
		})
	}
}
