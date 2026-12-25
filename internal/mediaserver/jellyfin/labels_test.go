package jellyfin

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/jellyapi"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/mediaserver"
)

// TestLabelsExternalStreamsOnly: of a recorded movie's streams, only the
// external subtitle is a label, with its file's base name, its language as
// Jellyfin read it and its display title; the embedded subtitle is not.
func TestLabelsExternalStreamsOnly(t *testing.T) {
	const item = "00000000000000000000000000000901"
	f := newFake(t)
	search := searchLine(moviesLib, "Probe Movie", jellyapi.KindMovie)
	f.serve(
		listing(t, search, 1, row(item, "Probe Movie (2020)", jellyapi.KindMovie, probeMovie)),
		loadAnswer(t, "answers/items-by-id-streams").as(byIDLine(item)),
	)
	got, err := inProcess(t, f).Labels(t.Context(), movieTarget)
	want := []mediaserver.Label{{File: "Probe Movie (2020).fr.srt", LanguageTag: "fra", Display: "French - SUBRIP - External"}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Labels = %+v %v, want %+v", got, err, want)
	}
	wantLog(t, f, search, byIDLine(item))
}

// TestItemsByIDBatchCap: a series whose season folder holds more than 200
// episodes is read 200 ids a request, in listing order, until an item holds
// a source at the video's path, so each read stays inside Jellyfin's
// request line and a version whose item Path is another file is found past
// the first batch; at 200 every kept id is one read.
func TestItemsByIDBatchCap(t *testing.T) {
	const show = "/srv/jfmedia/tv/Big Show"
	file := func(n int) string { return fmt.Sprintf("%s/Season 01/Big Show - S01E%03d.mkv", show, n) }
	ids := func(from, to int) []string {
		var out []string
		for n := from; n <= to; n++ {
			out = append(out, id(n))
		}
		return out
	}
	// version is the 1080p file of the last episode, whose Path is its
	// 2160p file.
	version := show + "/Season 01/Big Show - S01E201 - 1080p.mkv"
	for _, c := range []struct {
		name     string
		episodes int
		target   string
		holder   int
		reads    [][]string
	}{
		{name: "over the cap, hit in the first batch", episodes: 201, target: file(150), holder: 150, reads: [][]string{ids(1, 200)}},
		{name: "at the cap", episodes: 200, target: file(150), holder: 150, reads: [][]string{ids(1, 200)}},
		{name: "an alternate version past the first batch", episodes: 201, target: version, holder: 201, reads: [][]string{ids(1, 200), ids(201, 201)}},
	} {
		t.Run(c.name, func(t *testing.T) {
			eps := make([]map[string]any, c.episodes)
			for i := range eps {
				p := file(i + 1)
				if i+1 == c.holder && c.target == version {
					p = show + "/Season 01/Big Show - S01E201 - 2160p.mkv"
				}
				eps[i] = row(id(i+1), fmt.Sprintf("Episode %d", i+1), jellyapi.KindEpisode, p)
			}
			f := newFake(t)
			search := searchLine(tvLib, "Big Show", jellyapi.KindSeries)
			f.serve(
				listing(t, search, 1, row(id(0), "Big Show", jellyapi.KindSeries, show)),
				listing(t, underLine(id(0)), c.episodes, eps...),
			)
			want := []string{search, underLine(id(0))}
			holder := sourced(id(c.holder), "Episode", jellyapi.KindEpisode, c.target, sidecar(0, strings.TrimSuffix(c.target, ".mkv")+".en.srt", "eng"))
			holder["Path"] = eps[c.holder-1]["Path"]
			for i, batch := range c.reads {
				line := byIDLine(batch...)
				if i < len(c.reads)-1 {
					f.serve(listing(t, line, 0))
				} else {
					f.serve(listing(t, line, 1, holder))
				}
				want = append(want, line)
			}
			got, err := inProcess(t, f).Labels(t.Context(), owned(c.target, "/srv/jfmedia/tv", "tvshows/"+tvLib))
			label := []mediaserver.Label{{File: path.Base(strings.TrimSuffix(c.target, ".mkv")) + ".en.srt", LanguageTag: "eng", Display: "eng"}}
			if err != nil || !slices.Equal(got, label) {
				t.Errorf("Labels = %+v %v, want %+v", got, err, label)
			}
			wantLog(t, f, want...)
		})
	}
}

// The recorded server's library ids, beside moviesLib.
const (
	yLib      = "00000000000000000000000000000102"
	xLib      = "00000000000000000000000000000103"
	tvLib     = "00000000000000000000000000000104"
	mixedLib  = "00000000000000000000000000000106"
	homeLib   = "0000000000000000000000000000010c"
	cappedLib = "0000000000000000000000000000010d"
)

const probeEpisode = "/srv/jfmedia/tv/Probe Show/Season 01/Probe Show - S01E01.mkv"

// owned is a target at file whose one owner is the library with the handle
// library at folder.
func owned(file, folder, library string) mediaserver.Target {
	return mediaserver.Target{Path: mediaserver.ServerText(file), Owners: []mediaserver.Folder{{Path: mediaserver.ServerText(folder), Library: library}}}
}

// english is the label Jellyfin 12.4 gives the external English .srt
// beside video.
func english(video string) mediaserver.Label {
	return mediaserver.Label{File: strings.TrimSuffix(path.Base(video), path.Ext(video)) + ".en.srt", LanguageTag: "eng", Display: "English - SUBRIP - External"}
}

// chainFake is a fake serving steps strictly in turn.
func chainFake(t *testing.T, steps ...answer) *fakeJellyfin {
	t.Helper()
	f := newFake(t)
	f.serve(steps...)
	return f
}

// wantLabels reads target's labels from f through the real client and
// checks they are want and that the requests sent were lines, in order.
func wantLabels(t *testing.T, f *fakeJellyfin, target mediaserver.Target, want []mediaserver.Label, lines ...string) {
	t.Helper()
	got, err := inProcess(t, f).Labels(t.Context(), target)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Labels = %+v %v, want %+v", got, err, want)
	}
	wantLog(t, f, lines...)
}

// relisted is a listing answer to line holding the rows of as whose id keep
// accepts. Its count is the first answer's when keepCount is set, else the
// number of rows it holds.
func relisted(t *testing.T, line string, keepCount bool, keep func(id string) bool, as ...answer) answer {
	t.Helper()
	var rows []json.RawMessage
	var total int
	for i, a := range as {
		var l struct {
			Items            []json.RawMessage
			TotalRecordCount int
		}
		if err := json.Unmarshal([]byte(a.Body), &l); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			total = l.TotalRecordCount
		}
		for _, r := range l.Items {
			var item struct{ Id string }
			if err := json.Unmarshal(r, &item); err != nil {
				t.Fatal(err)
			}
			if keep(item.Id) {
				rows = append(rows, r)
			}
		}
	}
	if !keepCount {
		total = len(rows)
	}
	b, err := json.Marshal(map[string]any{"Items": rows, "TotalRecordCount": total, "StartIndex": 0})
	if err != nil {
		t.Fatal(err)
	}
	out := as[0].as(line)
	out.Body = string(b)
	return out
}

// TestLabelsMovieByName: a video in a movies library is found by the Movie
// search for its folder's name, scoped to that library, then the read of
// exactly the kept id; its labels are the external streams of the source at
// the video's path, File being the sidecar's base name.
func TestLabelsMovieByName(t *testing.T) {
	wantLabels(t, chainFake(t, loadChain(t, "chain-movie")...), movieTarget, []mediaserver.Label{english(probeMovie)},
		searchLine(moviesLib, "Probe Movie", jellyapi.KindMovie), byIDLine("0000000000000000000000000000010f"))
}

// TestLabelsByCollectionType: the library's content type picks the item
// kinds searched and the name each is searched by: a home video by its file
// stem, a show's episode through its series, named by the first folder
// below the library folder, and in a library with no content type the
// movie, the home video, then the series, each by its own name, an item read
// following only a search that kept a hit. A file loose in a show library's
// folder has no series name, so it asks nothing and is a miss.
func TestLabelsByCollectionType(t *testing.T) {
	const (
		clip       = "/media/home/Holiday/Sample Clip.mkv"
		mixedFilm  = "/media/mixed/Mixed Film (2021)/Mixed Film (2021).mkv"
		mixedShow  = "/media/mixed/Mixed Show/Season 01/Mixed Show - S01E01.mkv"
		untypedLib = "/" + mixedLib
	)
	for _, c := range []struct {
		name, chain string
		target      mediaserver.Target
		lines       []string
	}{
		{"home videos", "chain-video", owned(clip, "/media/home", "homevideos/"+homeLib), []string{
			searchLine(homeLib, "Sample Clip", jellyapi.KindVideo),
			byIDLine("00000000000000000000000000000111"),
		}},
		{"shows", "chain-episode", owned(probeEpisode, "/srv/jfmedia/tv", "tvshows/"+tvLib), []string{
			searchLine(tvLib, "Probe Show", jellyapi.KindSeries),
			underLine("00000000000000000000000000000112"),
			byIDLine("00000000000000000000000000000113", "00000000000000000000000000000115"),
		}},
		{"untyped movie", "chain-untyped-movie", owned(mixedFilm, "/media/mixed", untypedLib), []string{
			searchLine(mixedLib, "Mixed Film", jellyapi.KindMovie),
			byIDLine("0000000000000000000000000000011d"),
		}},
		{"untyped episode", "chain-untyped-episode", owned(mixedShow, "/media/mixed", untypedLib), []string{
			searchLine(mixedLib, "Season 01", jellyapi.KindMovie),
			searchLine(mixedLib, "Mixed Show - S01E01", jellyapi.KindVideo),
			searchLine(mixedLib, "Mixed Show", jellyapi.KindSeries),
			underLine("0000000000000000000000000000011e"),
			byIDLine("0000000000000000000000000000011f"),
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			steps := loadChain(t, c.chain)[:len(c.lines)]
			wantLabels(t, chainFake(t, steps...), c.target, []mediaserver.Label{english(c.target.Path.Unredacted())}, c.lines...)
		})
	}
	t.Run("loose file in a show library", func(t *testing.T) {
		f := newFake(t)
		loose := owned("/srv/jfmedia/tv/Show - S01E01.mkv", "/srv/jfmedia/tv", "tvshows/"+tvLib)
		_, err := inProcess(t, f).Labels(t.Context(), loose)
		if se, ok := errors.AsType[*mediaserver.ServerError](err); !ok || se.Cause != mediaserver.CauseNotFound || se.Name != "" || se.Answered {
			t.Errorf("Labels = %v, want a name miss with no search", err)
		}
		wantLog(t, f)
	})
}

// TestLabelsEpisodeBySeries: an episode titled by its .nfo, so its name is
// not its file's, is found through its series: the Series search, the
// episodes under exactly that series, then the read of exactly the episodes
// in the video's folder. Jellyfin's recorded Episode search by the series
// name, which finds nothing, is answered too, so an adapter searching
// episodes by name would miss. An item read answering no item is the "found
// no item" miss.
func TestLabelsEpisodeBySeries(t *testing.T) {
	steps := loadChain(t, "chain-episode")
	target := owned(probeEpisode, "/srv/jfmedia/tv", "tvshows/"+tvLib)
	lines := []string{
		searchLine(tvLib, "Probe Show", jellyapi.KindSeries),
		underLine("00000000000000000000000000000112"),
		byIDLine("00000000000000000000000000000113", "00000000000000000000000000000115"),
	}
	f := chainFake(t, steps[:3]...)
	f.serveEvery(steps[3])
	wantLabels(t, f, target, []mediaserver.Label{english(probeEpisode)}, lines...)
	t.Run("no item read", func(t *testing.T) {
		f := chainFake(t, steps[0], steps[1], listing(t, lines[2], 0, []map[string]any{}...))
		_, err := inProcess(t, f).Labels(t.Context(), target)
		if se, ok := errors.AsType[*mediaserver.ServerError](err); !ok || se.Cause != mediaserver.CauseNotFound || se.Name != "Probe Show" || !se.Answered {
			t.Errorf("Labels = %v, want an answered miss for Probe Show", err)
		}
		wantLog(t, f, lines...)
	})
}

// TestLabelsSharedName: one movie name in two libraries. Each copy's search
// runs in its own library and reads only the hit in its video's folder, so
// each copy gets its own sidecar; a search answer listing both copies still
// reads only the one in the video's folder.
func TestLabelsSharedName(t *testing.T) {
	const (
		xFilm = "/srv/jfmedia/x/Movies/Shared Film (2019)/Shared Film (2019).mkv"
		yFilm = "/srv/jfmedia/y/Movies/Shared Film (2019)/Shared Film (2019).mkv"
		xItem = "00000000000000000000000000000186"
		yItem = "00000000000000000000000000000187"
	)
	steps := loadChain(t, "chain-shared-name")
	x := owned(xFilm, "/srv/jfmedia/x/Movies", "movies/"+xLib)
	xSearch := searchLine(xLib, "Shared Film", jellyapi.KindMovie)
	t.Run("x copy", func(t *testing.T) {
		wantLabels(t, chainFake(t, steps[0], steps[1]), x, []mediaserver.Label{english(xFilm)}, xSearch, byIDLine(xItem))
	})
	t.Run("y copy", func(t *testing.T) {
		y := owned(yFilm, "/srv/jfmedia/y/Movies", "movies/"+yLib)
		want := []mediaserver.Label{{File: "Shared Film (2019).fr.srt", LanguageTag: "fra", Display: "French - SUBRIP - External"}}
		wantLabels(t, chainFake(t, steps[2], steps[3]), y, want, searchLine(yLib, "Shared Film", jellyapi.KindMovie), byIDLine(yItem))
	})
	t.Run("both copies listed", func(t *testing.T) {
		both := relisted(t, xSearch, false, func(string) bool { return true }, steps[0], steps[2])
		wantLabels(t, chainFake(t, both, steps[1]), x, []mediaserver.Label{english(xFilm)}, xSearch, byIDLine(xItem))
	})
}

// TestLabelsEpisodeVersion: an episode with two version files is one item
// whose Path is the other version's file; the version asked for is still
// kept from its folder and labelled from its own source's sidecar.
func TestLabelsEpisodeVersion(t *testing.T) {
	const version = "/srv/jfmedia/tv/Version Show/Season 01/Version Show - S01E01 - 1080p.mkv"
	wantLabels(t, chainFake(t, loadChain(t, "chain-episode-versions")...), owned(version, "/srv/jfmedia/tv", "tvshows/"+tvLib),
		[]mediaserver.Label{english(version)},
		searchLine(tvLib, "Version Show", jellyapi.KindSeries),
		underLine("00000000000000000000000000000119"),
		byIDLine("0000000000000000000000000000011a"))
}

// TestLabelsMovieVersions: a movie folder's two version files are one item
// with a source per file, the 2160p source first; each version is labelled
// from its own source's sidecar. The chain was recorded for the 1080p file,
// and the 2160p file's lookup sends the same requests.
func TestLabelsMovieVersions(t *testing.T) {
	for _, file := range []string{
		"/srv/jfmedia/movies/Film (2020)/Film (2020) - 1080p.mkv",
		"/srv/jfmedia/movies/Film (2020)/Film (2020) - 2160p.mkv",
	} {
		t.Run(path.Base(file), func(t *testing.T) {
			wantLabels(t, chainFake(t, loadChain(t, "chain-movie-versions")...), owned(file, "/srv/jfmedia/movies", moviesOwner),
				[]mediaserver.Label{english(file)},
				searchLine(moviesLib, "Film", jellyapi.KindMovie), byIDLine("00000000000000000000000000000116"))
		})
	}
}

// TestLabelsShortAnswerRows: a search stopped at Jellyfin's 100-candidate
// cap still lists rows, and the asked movie among them is read and
// labelled. With it missing from the rows, the line's error is the short
// answer, an answer that could not be used, never the "found no item" miss.
func TestLabelsShortAnswerRows(t *testing.T) {
	const (
		film = "/media/capped/Cap Film (2020)/Cap Film (2020).mkv"
		item = "00000000000000000000000000000121"
	)
	steps := loadChain(t, "chain-capped")
	target := owned(film, "/media/capped", "movies/"+cappedLib)
	search := searchLine(cappedLib, "Cap Film", jellyapi.KindMovie)
	wantLabels(t, chainFake(t, steps...), target, []mediaserver.Label{english(film)}, search, byIDLine(item))
	t.Run("asked movie not listed", func(t *testing.T) {
		f := chainFake(t, relisted(t, search, true, func(id string) bool { return id != item }, steps[0]))
		_, err := inProcess(t, f).Labels(t.Context(), target)
		se, ok := errors.AsType[*mediaserver.ServerError](err)
		short, found := errors.AsType[*jellyapi.ShortAnswerError](err)
		if !ok || se.Cause != mediaserver.CauseUnknownAnswer || !found || !short.Capped {
			t.Errorf("Labels = %v, want the capped search's short answer", err)
		}
		wantLog(t, f, search)
	})
}

// TestLabelsSpellingStreams: for the movie Jellyfin read with a sidecar per
// spelling beside it, the labels are its external subtitle streams, tag for
// tag in the server's order: each file's base name, the language and
// display title Jellyfin gave it, and its forced and hearing-impaired flags.
func TestLabelsSpellingStreams(t *testing.T) {
	const (
		item  = "00000000000000000000000000000117"
		movie = "/srv/jfmedia/movies/Spelling Film (2020)/Spelling Film (2020).mkv"
	)
	read := loadAnswer(t, "answers/spelling-streams")
	var body struct {
		Items []struct {
			MediaSources []struct {
				MediaStreams []struct {
					Type, Path, Language, DisplayTitle string
					IsExternal, IsForced               bool
					IsHearingImpaired                  bool
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(read.Body), &body); err != nil {
		t.Fatal(err)
	}
	var want []mediaserver.Label
	for _, s := range body.Items[0].MediaSources[0].MediaStreams {
		if s.Type == "Subtitle" && s.IsExternal {
			want = append(want, mediaserver.Label{File: path.Base(s.Path), LanguageTag: s.Language, Display: s.DisplayTitle, Flags: language.Flags{HI: s.IsHearingImpaired, Forced: s.IsForced}})
		}
	}
	hi := mediaserver.Label{File: "Spelling Film (2020).de.hi.srt", LanguageTag: "deu", Display: "German - Hearing Impaired - SUBRIP - External", Flags: language.Flags{HI: true}}
	if len(want) != 43 || !slices.Contains(want, hi) {
		t.Fatalf("the recording holds %d sidecars, want the 43 spellings with %+v", len(want), hi)
	}
	search := searchLine(moviesLib, "Spelling Film", jellyapi.KindMovie)
	f := chainFake(t, listing(t, search, 1, row(item, "Spelling Film (2020)", jellyapi.KindMovie, movie)), read)
	wantLabels(t, f, owned(movie, "/srv/jfmedia/movies", moviesOwner), want, search, byIDLine(item))
}
