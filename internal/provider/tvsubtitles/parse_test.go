package tvsubtitles

import (
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
)

func tagOf(t testing.TB, s string) language.Tag {
	t.Helper()
	tg, ok := language.Parse(s)
	if !ok {
		t.Fatalf("tag %q", s)
	}
	return tg
}

func recorded(t testing.TB, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestParseIndex: the recorded index's 2,810 rows (testdata/README.md),
// read as UTF-8, with each row's first year.
func TestParseIndex(t *testing.T) {
	index := parseIndex(recorded(t, "tvshows.html"))
	if len(index) != 2810 {
		t.Errorf("%d rows, want 2810", len(index))
	}
	for _, want := range []show{
		{id: "133", title: "Breaking Bad", year: 2008},
		{id: "437", title: "Belphégor", year: 1965},
		{id: "84", title: "Firefly", year: 2002},
		{id: "599", title: "Beauty and the Beast", year: 1987},
		{id: "1196", title: "Beauty and the Beast", year: 2012},
	} {
		if !slices.Contains(index, want) {
			t.Errorf("no row %+v", want)
		}
	}
}

// TestParseSeason: Firefly's recorded season page in the site's order.
func TestParseSeason(t *testing.T) {
	rows := parseSeason(recorded(t, "tvshow-84-1.html"))
	if len(rows) != 15 {
		t.Fatalf("%d rows, want 15", len(rows))
	}
	for _, want := range []episodeRow{
		{id: "5332", title: "Trash", season: 1, episode: 12},
		{id: "5333", title: "The Message", season: 1, episode: 13},
		{id: "5334", title: "Heart of Gold", season: 1, episode: 14},
		{id: "5335", title: "The Message", season: 1, episode: 15},
		{id: "5321", title: "The Train Job", season: 1, episode: 1},
	} {
		if !slices.Contains(rows, want) {
			t.Errorf("no row %+v", want)
		}
	}
	if n := len(parseSeason(recorded(t, "tvshow-84-2.html"))); n != 0 {
		t.Errorf("a season the site lacks: %d rows, want none", n)
	}
}

func TestPickShow(t *testing.T) {
	index := []show{{"1", "Belphégor", 1965}, {"2", "Beauty and the Beast", 1987}, {"3", "Beauty and the Beast", 2012}, {"4", "Grey’s Anatomy", 2005}}
	for _, c := range []struct {
		title string
		year  int
		want  string
	}{
		{"Belphegor", 0, "1"},
		{"belphégor", 1999, "1"},
		{"Beauty and the Beast", 2012, "3"},
		{"Beauty & the Beast", 2012, ""},
		{"Beauty and the Beast", 0, ""},
		{"Grey's Anatomy", 0, "4"},
		{"Greys Anatomy", 0, "4"},
		{"", 0, ""},
		{"!!", 0, ""},
	} {
		got, ok := pickShow(index, c.title, c.year)
		if ok != (c.want != "") || got.id != c.want {
			t.Errorf("pickShow(%q, %d) = %q, %t; want %q", c.title, c.year, got.id, ok, c.want)
		}
	}
}

func TestPickRow(t *testing.T) {
	rows := parseSeason(recorded(t, "tvshow-84-1.html"))
	at := func(e int) media.Numbering { return media.Numbering{Scheme: media.TVDB, Season: 1, Episode: e} }
	for _, c := range []struct {
		n      media.Numbering
		title  string
		id     string
		placed bool
	}{
		{at(12), "Heart of Gold", "5334", true},
		{at(13), "Trash", "5332", true},
		{at(14), "The Message", "5334", false},
		{at(12), "", "5332", false},
		{at(12), "Heart", "5332", false},
		{at(30), "Trash", "5332", true},
		{at(30), "", "", false},
	} {
		got, placed, ok := pickRow(rows, c.n, c.title)
		if ok != (c.id != "") || got.id != c.id || placed != c.placed {
			t.Errorf("pickRow(%v, %q) = %s, placed %t, %t; want %q, placed %t", c.n, c.title, got.id, placed, ok, c.id, c.placed)
		}
	}
}

// TestParseBlocks: each block of the recorded episode page in an asked
// language, its Ref the subtitle id and its Release the <h5> text.
func TestParseBlocks(t *testing.T) {
	page := recorded(t, "episode-8080.html")
	if n := len(parseBlocks(page, languages.Tags())); n != 21 {
		t.Errorf("every language: %d blocks, want 21", n)
	}
	got := parseBlocks(page, []language.Tag{tagOf(t, "en")})
	if len(got) != 3 || got[0].Ref.Token() != "12100" || got[0].Release != "Breaking Bad 1x01 (DVDRip.ORPHEUS)" {
		t.Errorf("English: %+v", got)
	}
	unknown := strings.Replace(page, "images/flags/en.gif", "images/flags/xx.gif", 1)
	if n := len(parseBlocks(unknown, languages.Tags())); n != 20 {
		t.Errorf("a block with an unknown flag: %d blocks, want 20", n)
	}
}

func TestFilePath(t *testing.T) {
	for page, want := range map[string]string{
		recorded(t, "download-12100.html"):               "files/Breaking Bad_1x01_DVDRip.ORPHEUS.en.zip",
		recorded(t, "download-6102.html"):                "files/Firefly_1x14_en.zip",
		"var s2= 'es/a.zip'; var s1= 'fil';":             "files/a.zip",
		"var s10= '.zip'; var s9= 'a'; var s1= 'files/'": "files/a.zip",
		"var s1= 'files/';":                              "",
		"var s1= 'files/../x.zip';":                      "",
		"var s1= '/files/x.zip';":                        "",
		"var s1= 'https://elsewhere.example/files/x';":   "",
		"var s1= 'dl/files/x.zip';":                      "",
		"":                                               "",
	} {
		got, ok := filePath(page)
		if ok != (want != "") || (ok && got != want) {
			t.Errorf("filePath(%q) = %q, %t; want %q", page, got, ok, want)
		}
	}
}

func FuzzParseBlocks(f *testing.F) {
	f.Add(recorded(f, "episode-5334.html"))
	f.Add(`<a href="/subtitle-1.html"><div class="subtitlen"><h5><img src="images/flags/en.gif">x</h5></div></a>`)
	en := []language.Tag{tagOf(f, "en")}
	f.Fuzz(func(t *testing.T, page string) {
		for _, c := range parseBlocks(page, en) {
			if !subtitleID.MatchString(c.Ref.Token()) || c.Lang != en[0] {
				t.Fatalf("kept %q in %v", c.Ref.Token(), c.Lang)
			}
		}
	})
}

func FuzzFilePath(f *testing.F) {
	f.Add(recorded(f, "download-12100.html"))
	f.Add("var s1= 'files/'; var s2= '..%2fx';")
	f.Fuzz(func(t *testing.T, page string) {
		p, ok := filePath(page)
		if !ok {
			return
		}
		u, err := url.Parse((&url.URL{Scheme: "https", Host: host, Path: "/" + p}).String())
		if err != nil || u.Host != host || !strings.HasPrefix(u.Path, "/files/") || strings.Contains(u.Path, "..") {
			t.Fatalf("path %q reaches %v (%v)", p, u, err)
		}
	})
}

func FuzzParseIndex(f *testing.F) {
	f.Add(`<tr><td><a href="tvshow-1-2.html"><b>A</b></a></td><td>2001-2002</td></tr>`)
	f.Fuzz(func(t *testing.T, page string) {
		for _, s := range parseIndex(page) {
			if !subtitleID.MatchString(s.id) {
				t.Fatalf("show id %q", s.id)
			}
		}
	})
}
