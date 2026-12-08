package moviesubtitles

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/provider"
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

// TestParseHits: the recorded searches' films, with their other titles and
// years (testdata/README.md).
func TestParseHits(t *testing.T) {
	for page, want := range map[string][]hit{
		"search-inception-2010.html": {{"411", "2010", "", 1984}, {"5012", "Inception", "", 2010}, {"9433", "2010: The Year We Make Contact", "", 1984}},
		"search-amelie.html":         {{"4927", "Amelie", "Le fabuleux destin d'Amélie Poulain", 2001}, {"6371", "Signora senza camelie, La", "The Lady Without Camelias", 1953}},
		"search-none.html":           nil,
	} {
		if got := parseHits(recorded(t, page)); !slices.Equal(got, want) {
			t.Errorf("%s: %+v, want %+v", page, got, want)
		}
	}
	hits := parseHits(recorded(t, "search-nohit.html"))
	if len(hits) != 28 {
		t.Errorf("search-nohit.html: %d hits, want 28", len(hits))
	}
	for _, want := range []hit{
		{"19248", "Happy Film, The", "", 2016},
		{"15787", "One Piece Film Z", "", 2012},
		{"10323", "One Piece Film Z", "", 2012},
		{"10551", "Jag är nyfiken - en film i blått (I Am Curious (Blue))", "", 1968},
	} {
		if !slices.Contains(hits, want) {
			t.Errorf("search-nohit.html: no hit %+v", want)
		}
	}
	twice := `<a href="/movie-1.html">A (2001)</a><a href="/movie-1.html">A (2001)</a><a href="/movie-2.html">No year</a>`
	if got := parseHits(twice); !slices.Equal(got, []hit{{"1", "A", "", 2001}}) {
		t.Errorf("a film listed twice and a hit with no year: %+v", got)
	}
}

func TestPickHit(t *testing.T) {
	hits := []hit{
		{"1", "Amelie", "Le fabuleux destin d'Amélie Poulain", 2001},
		{"2", "Happy Film, The", "", 2016},
		{"3", "Signora senza camelie, La", "The Lady Without Camelias", 1953},
		{"4", "Twin", "", 1999},
		{"5", "Twin", "", 1999},
		{"6", "Twin", "", 2000},
		{"7", "Kevin, Tod", "", 2005},
	}
	for _, c := range []struct {
		titles []string
		year   int
		id     string
		name   string
		n      int
	}{
		{[]string{"Amélie"}, 2001, "1", "Amelie", 1},
		{[]string{"AMELIE!"}, 2001, "1", "Amelie", 1},
		{[]string{"Le Fabuleux Destin d’Amélie Poulain"}, 2001, "1", "Le fabuleux destin d'Amélie Poulain", 1},
		{[]string{"Amélie"}, 2002, "", "", 0},
		{[]string{"Amél"}, 2001, "", "", 0},
		{[]string{"The Happy Film"}, 2016, "2", "The Happy Film", 1},
		{[]string{"Happy Film"}, 2016, "", "", 0},
		{[]string{"La Signora senza camelie"}, 1953, "3", "La Signora senza camelie", 1},
		{[]string{"Tod Kevin"}, 2005, "", "", 0},
		{[]string{"Twin"}, 1999, "", "", 2},
		{[]string{"Twin"}, 2000, "6", "Twin", 1},
		{[]string{"", "Amélie"}, 2001, "1", "Amelie", 1},
		{nil, 2001, "", "", 0},
	} {
		h, name, n := pickHit(hits, c.titles, c.year)
		if h.id != c.id || name != c.name || n != c.n {
			t.Errorf("pickHit(%q, %d) = %q, %q, %d; want %q, %q, %d", c.titles, c.year, h.id, name, n, c.id, c.name, c.n)
		}
	}
}

// TestParseBlocks: movie-5012.html's 61 blocks, 10 of them in two parts.
func TestParseBlocks(t *testing.T) {
	page := recorded(t, "movie-5012.html")
	if n := len(parseBlocks(page, languages.Tags(), nil)); n != 51 {
		t.Errorf("every language: %d blocks, want the 51 of one part", n)
	}
	got := parseBlocks(page, []language.Tag{tagOf(t, "hu")}, nil)
	if len(got) != 1 || got[0].Ref.Token() != "61578" || got[0].Release != "DVDRip.ViSiON" {
		t.Errorf("Hungarian: %+v, want 61578 alone, 61577 having two parts", got)
	}
	got = parseBlocks(page, []language.Tag{tagOf(t, "fr")}, nil)
	if len(got) != 6 || got[0].Release != "DVDRip.ViSiON" || !slices.ContainsFunc(got, func(c provider.Candidate) bool { return c.Release == "1080p.REFiNED" }) {
		t.Errorf("French: %d blocks %+v, want the 6 of one part", len(got), got)
	}
	got = parseBlocks(recorded(t, "movie-4927.html"), []language.Tag{tagOf(t, "pt-BR")}, nil)
	if len(got) != 1 || got[0].Ref.Token() != "82404" || got[0].Release != "DVDRip.Mindbreaker" {
		t.Errorf("movie-4927.html Brazilian Portuguese: %+v", got)
	}
	upper := strings.Replace(page, `title="Download hungarian subtitles"`, `title="Download Hungarian subtitles"`, 2)
	if n := len(parseBlocks(upper, []language.Tag{tagOf(t, "hu")}, nil)); n != 1 {
		t.Errorf("an upper-case label: %d blocks, want 1", n)
	}
	if n := len(parseBlocks(recorded(t, "movie-99999999.html"), languages.Tags(), nil)); n != 0 {
		t.Errorf("a film the site lacks: %d blocks", n)
	}
}

func FuzzParseHits(f *testing.F) {
	f.Add(recorded(f, "search-amelie.html"))
	f.Add(`<a href="/movie-1.html">A (B (C)) (2001)</a>`)
	f.Fuzz(func(t *testing.T, page string) {
		for _, h := range parseHits(page) {
			if !subtitleID.MatchString(h.id) || h.title == "" || strings.ContainsAny(h.title+h.other, "<>") {
				t.Fatalf("hit %+v", h)
			}
		}
	})
}

func FuzzParseBlocks(f *testing.F) {
	f.Add(recorded(f, "movie-4927.html"))
	f.Add(`<a href="/subtitle-1.html" title="Download english subtitles"><b>x (y)</b><td title="parts">1</td></a>`)
	en := []language.Tag{tagOf(f, "en")}
	f.Fuzz(func(t *testing.T, page string) {
		for _, c := range parseBlocks(page, en, nil) {
			if !subtitleID.MatchString(c.Ref.Token()) || c.Lang != en[0] || strings.ContainsAny(c.Release, "()\n") {
				t.Fatalf("kept %q in %v, Release %q", c.Ref.Token(), c.Lang, c.Release)
			}
		}
	})
}
