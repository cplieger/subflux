package search

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/sitetest"
	"github.com/cplieger/subflux/internal/store"
)

// newShow is a house with a series of four episodes: two files, and one with the
// last two.
func newShow(t *testing.T) *house {
	t.Helper()
	h := newHouse(t)
	folder := filepath.Join(h.media, "The Show", "Season 1")
	h.must(os.MkdirAll(folder, 0o755))
	h.title = store.Title{
		Inner: "2", ID: store.SeriesID(81189), Name: "The Show", Year: 2010, Original: "en", IMDb: "tt0903747", TMDB: 1396, Folder: filepath.Dir(folder),
		Files: map[string]store.File{},
	}
	for i, name := range []string{"The Well", "A Caravan Leaves", "Two Moons", "What the Wind Took"} {
		n := i + 1
		file, tag := fmt.Sprint(n), fmt.Sprintf("S01E%02d", n)
		if n > 2 {
			file, tag = "3", "S01E03E04"
		}
		f := store.File{Path: filepath.Join(folder, "The Show - "+tag+".mkv"), Release: "The.Show." + tag + ".1080p.WEB.x264-GRP", Size: 7}
		h.must(os.WriteFile(f.Path, []byte("a video"), 0o644))
		h.title.Files[file] = f
		h.title.Episodes = append(h.title.Episodes, store.Listed{Season: 1, Number: n, Name: name, Aired: "2010-01-01", Absolute: n, TVDB: uint64(n), File: file})
	}
	_, err := h.store.Take(t.Context(), store.Reading{Source: "series", Whole: true, Titles: []store.Title{h.title}})
	h.must(err)
	h.title.Source = "series"
	h.episode("1")
	return h
}

// episode is the one that is searched for from now on, by its file.
func (h *house) episode(file string) { h.video = h.title.Files[file].Path }

func episodeSub(name, text string) sitetest.Subtitle {
	tag, _ := language.Parse("fr")
	return sitetest.Subtitle{Lang: tag, Release: name, Title: "The Show", MatchedBy: rank.ID, MatchedID: media.TVDB, Text: text}
}

func TestAnEpisodeIsAskedForByItsNumbers(t *testing.T) {
	h := newShow(t)
	h.episode("2")
	h.want("nothing_found")
	q := h.one.Searches[0]
	if q.Kind != media.Episode || q.Numbering != (media.Numbering{Season: 1, Episode: 2}) || q.Absolute != 2 || q.Identifying != media.TVDB ||
		q.External != (media.ExternalIDs{TVDB: 81189, TMDB: 1396, IMDb: 903747}) || q.Titles[0] != "The Show" || q.Video != "The.Show.S01E02.1080p.WEB.x264-GRP" {
		t.Errorf("%+v", q)
	}
	h.want("waiting")
	h.episode("1")
	h.want("nothing_found") // each episode waits for itself
}

func TestTheRightEpisode(t *testing.T) {
	for _, c := range []struct {
		name, file, release, want string
	}{
		{"its number", "1", "The.Show.S01E01.720p.WEB-X", "saved The Show - S01E01.fr.srt"},
		{"the number of another", "1", "The.Show.S01E02.720p.WEB-X", "nothing_found"},
		{"its title with another number", "1", "The Show - 1x04 - The Well.srt", "saved The Show - S01E01.fr.srt"},
		{"the title of another", "1", "The Show - 1x01 - Two Moons.srt", "nothing_found"},
		{"neither", "1", "The.Show.720p.WEB-X", "saved The Show - S01E01.fr.srt"},
		{"another season", "1", "The.Show.S02.720p.WEB-X", "nothing_found"},
		{"both of two", "3", "The.Show.S01E03E04.720p.WEB-X", "saved The Show - S01E03E04.fr.srt"},
		{"one of two", "3", "The.Show.S01E03.720p.WEB-X", "part_only"},
		{"which of two nobody says", "3", "The.Show.720p.WEB-X", "part_only"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newShow(t)
			h.episode(c.file)
			h.one.Has = []sitetest.Subtitle{episodeSub(c.release, srt("bon"))}
			h.want(c.want)
		})
	}
}

func TestASeasonInOneArchive(t *testing.T) {
	h := newShow(t)
	whole := h.zip([2]string{"S01/The.Show.S01E01.srt", "un"}, [2]string{"S01/The.Show.S01E02.srt", "deux"}, [2]string{"S01/The.Show.S01E03.srt", "trois"}, [2]string{"S01/The.Show.S01E04.srt", "quatre"})
	h.one.Has = []sitetest.Subtitle{episodeSub("The.Show.S01.1080p.WEB.x264-GRP", whole)}
	h.want("saved The Show - S01E01.fr.srt")
	h.wantFile("The Show - S01E01.fr.srt", "un")
	h.episode("2")
	h.want("saved The Show - S01E02.fr.srt")
	h.wantFile("The Show - S01E02.fr.srt", "deux")
	if len(h.one.Fetched) != 1 {
		t.Errorf("the archive was fetched %d times", len(h.one.Fetched))
	}
	// Nobody joins two files for a video with two episodes.
	h.episode("3")
	h.want("part_only")
}

func TestAnArchiveThatCountsOtherwise(t *testing.T) {
	h := newShow(t)
	h.one.Has = []sitetest.Subtitle{episodeSub("The.Show.S01.DVD-X", h.zip([2]string{"1x01.srt", "a"}, [2]string{"1x02.srt", "b"}, [2]string{"1x03.srt", "c"}))}
	h.want("not_certain")
	h.want("all_tried")
	list, err := h.store.SubtitlesIn(t.Context(), filepath.Dir(h.video))
	h.must(err)
	if len(list) != 0 {
		t.Errorf("%+v", list)
	}
}

func TestPacksAreKeptInBounds(t *testing.T) {
	var p packs
	for i := range 5 {
		p.put(fmt.Sprint(i), make([]byte, packBytes/3))
	}
	var kept []string
	for i := range 5 {
		if p.get(fmt.Sprint(i)) != nil {
			kept = append(kept, fmt.Sprint(i))
		}
	}
	if !slices.Equal(kept, []string{"2", "3", "4"}) {
		t.Errorf("kept %q", kept)
	}
}
