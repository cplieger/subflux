package search

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/invented"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/sitetest"
	"github.com/cplieger/subflux/internal/store"
	"github.com/cplieger/subflux/internal/subsync/ffmpeg"
	"github.com/cplieger/subflux/internal/timing"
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
		{"its title", "1", "The Show - 1x01 - The Well.srt", "saved The Show - S01E01.fr.srt"},
		{"its title with another number", "1", "The Show - 1x04 - The Well.srt", "not_certain"},
		{"the title of another", "1", "The Show - 1x01 - Two Moons.srt", "nothing_found"},
		{"neither", "1", "The.Show.720p.WEB-X", "not_certain"},
		{"the name of another series", "1", "Another.Show.S01E01.720p.WEB-X", "not_certain"},
		{"more than it", "1", "The.Show.S01E01E02.720p.WEB-X", "part_only"},
		{"half of it", "1", "The.Show.S01E01.CD1.DVDRip-X", "part_only"},
		{"more than both of two", "3", "The.Show.S01E02E03E04.720p.WEB-X", "part_only"},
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

// A site that keeps a list of its own by title knows better than the name.
func TestAnEpisodeTheSitePlaced(t *testing.T) {
	h := newShow(t)
	placed := episodeSub("The.Show.S01E04.720p.WEB-X", srt("bon"))
	placed.Placed = true
	h.one.Has = []sitetest.Subtitle{placed}
	h.want("saved The Show - S01E01.fr.srt")
	if q := h.one.Searches[0]; q.EpisodeTitle != "The Well" {
		t.Errorf("asked for %q", q.EpisodeTitle)
	}
	h.episode("3") // but it is asked for one of two, whatever its name says
	h.one.Has[0].Release = "The.Show.S01E03E04.720p.WEB-X"
	h.want("part_only")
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

// otherLines is a subtitle that speaks at other times than invented.Lines.
func otherLines() string {
	var b strings.Builder
	at := 7 * time.Second
	stamp := func(d time.Duration) string {
		return time.Time{}.Add(d).Format("15:04:05,000")
	}
	for i := range 260 {
		at += time.Duration(1700+(i*i*i*53)%8300) * time.Millisecond
		fmt.Fprintf(&b, "%d\n%s --> %s\nautre %d\n\n", i+1, stamp(at), stamp(at+1200*time.Millisecond), i)
	}
	return b.String()
}

// Where nothing but a number says which episode it is, the text track in the video
// decides.
func TestAnUncertainEpisodeIsHeldAgainstTheVideo(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg here")
	}
	h := newShow(t)
	h.timing = timing.Config{Sync: true}
	h.inside = []ffmpeg.Stream{{Type: "subtitle", Codec: "subrip", Language: "eng"}}
	h.set()
	english := filepath.Join(t.TempDir(), "en.srt")
	h.must(os.WriteFile(english, []byte(invented.Lines("line", 300, 0)), 0o644))
	for _, file := range []string{"1", "2"} {
		h.episode(file)
		h.must(os.Remove(h.video))
		out, err := exec.CommandContext(t.Context(), "ffmpeg", "-v", "error", "-i", english, "-c:s", "srt", "-metadata:s:s:0", "language=eng", h.video).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	h.episode("1")
	h.one.Has = []sitetest.Subtitle{episodeSub("The.Show.720p.WEB-X", invented.Lines("ligne", 300, 1300*time.Millisecond))}
	h.want("saved The Show - S01E01.fr.srt")
	h.episode("2")
	h.one.Has, h.two.Has = nil, []sitetest.Subtitle{episodeSub("The.Show.720p.WEB-Y", otherLines())}
	if got := h.search(); len(got) != 1 || got[0].Why != OtherCut {
		t.Errorf("that of another episode: %+v", got)
	}
}

// discs says that 1x01 is another episode on the discs, or nothing.
type discs struct{ err error }

func (d discs) Of(context.Context, uint64, []uint64) (store.Orders, bool, error) {
	out := store.Orders{Doubted: []store.Episode{{Season: 1, Number: 1}}}
	for n := 1; n < 4; n++ { // the fourth is too new for it
		out.Aired = append(out.Aired, store.Numbered{Season: 1, Number: n, TVDB: uint64(n)})
	}
	return out, d.err == nil, d.err
}

func TestANumberThatMeansTwoEpisodes(t *testing.T) {
	h := newShow(t)
	h.e.orders = discs{}
	h.one.Has = []sitetest.Subtitle{episodeSub("The.Show.S01E01.720p.WEB-X", srt("un"))}
	h.want("not_certain")
	h.one.Has, h.two.Has = nil, []sitetest.Subtitle{episodeSub("The.Show.S01E02.720p.WEB-X", srt("deux"))}
	h.episode("2")
	h.want("saved The Show - S01E02.fr.srt")
	h.two.Has = []sitetest.Subtitle{episodeSub("The.Show.S01E03E04.720p.WEB-X", srt("deux"))}
	h.episode("3")
	h.want("not_certain")
	h.e.orders = discs{errors.New("nobody answers")}
	if _, err := h.e.Search(t.Context(), &h.title, h.video, ""); !errors.Is(err, ErrNotReady) {
		t.Errorf("without the orders: %v", err)
	}
	if _, _, err := h.e.Offers(t.Context(), &h.title, h.video, store.Speech{Lang: "fr"}, "ann"); err != nil {
		t.Errorf("a person: %v", err)
	}
}

func TestTwoWantOneArchiveAtTheSameTime(t *testing.T) {
	h := newShow(t)
	whole := h.zip([2]string{"The.Show.S01E01.srt", "un"}, [2]string{"The.Show.S01E02.srt", "deux"}, [2]string{"The.Show.S01E03.srt", "trois"}, [2]string{"The.Show.S01E04.srt", "quatre"})
	h.one.Has = []sitetest.Subtitle{episodeSub("The.Show.S01.1080p.WEB.x264-GRP", whole)}
	var both sync.WaitGroup
	for _, file := range []string{"1", "2"} {
		path := h.title.Files[file].Path
		both.Go(func() {
			if _, err := h.e.Search(t.Context(), &h.title, path, ""); err != nil {
				t.Error(err)
			}
		})
	}
	both.Wait()
	if len(h.one.Fetched) != 1 {
		t.Errorf("fetched %d times", len(h.one.Fetched))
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
