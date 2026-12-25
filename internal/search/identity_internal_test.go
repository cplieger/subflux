package search

import (
	"testing"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/rank"
)

// episodes is a subject of the given items of a series no reading knows,
// whose own order is TVDB's.
func episodes(titles []string, year int, numbers ...media.Numbering) *subject {
	s := &subject{titles: titles, year: year, kind: media.Episode, numbers: numbers}
	for i, n := range numbers {
		s.series.Items = append(s.series.Items, mediasource.Item{Numbering: n, SeriesNumbering: n})
		s.index = append(s.index, i)
	}
	s.series.Order = mediasource.Order{KeyOrder: true}
	return s
}

func TestIdentify(t *testing.T) {
	ep := episodes([]string{"Show", "The Show"}, 2020, media.Numbering{Season: 1, Episode: 1})
	double := episodes([]string{"Show"}, 0, media.Numbering{Season: 1, Episode: 1}, media.Numbering{Season: 1, Episode: 2})
	film := &subject{titles: []string{"Dune"}, year: 2021, kind: media.Movie}
	cases := []struct {
		s    *subject
		c    provider.Candidate
		name string
		want identity
	}{
		{ep, provider.Candidate{Release: "Show.S01E01.1080p", MatchedBy: rank.ID}, "its episode", identityOK},
		{ep, provider.Candidate{Release: "Show.S01E02.1080p", MatchedBy: rank.ID}, "another episode", identityContradicted},
		{ep, provider.Candidate{Release: "Show.S01.1080p", MatchedBy: rank.ID}, "its season's pack", identityOK},
		{ep, provider.Candidate{Release: "Show.S02.1080p", MatchedBy: rank.ID}, "another season's pack", identityContradicted},
		{ep, provider.Candidate{Release: "Show 1080p", MatchedBy: rank.ID}, "a name stating nothing", identityOK},
		{ep, provider.Candidate{Release: "The.Show.S01E01", MatchedBy: rank.Title}, "an alternative title in the name", identityOK},
		{ep, provider.Candidate{Release: "Show.Z.S01E01", MatchedBy: rank.Title}, "a sequel's name", identityContradicted},
		{ep, provider.Candidate{Release: "Shows.S01E01", MatchedBy: rank.Title}, "a longer word", identityContradicted},
		{ep, provider.Candidate{Release: "x", Title: "Other Show", MatchedBy: rank.Hash}, "a hash match naming another title", identityContradicted},
		{ep, provider.Candidate{Release: "x", Title: "the.show", MatchedBy: rank.Title}, "a title matching after normalization", identityOK},
		{ep, provider.Candidate{Release: "x", Year: 2018, MatchedBy: rank.ID}, "a year two off", identityContradicted},
		{ep, provider.Candidate{Release: "[G] Show - 05", MatchedBy: rank.ID, Covers: []media.Numbering{{Season: 1, Episode: 1}}}, "id Covers over its name", identityOK},
		{ep, provider.Candidate{Release: "Show.S01E01", MatchedBy: rank.ID, Covers: []media.Numbering{{Season: 2, Episode: 1}}}, "id Covers elsewhere", identityContradicted},
		{ep, provider.Candidate{Release: "Show.S01E02", MatchedBy: rank.Title, Covers: []media.Numbering{{Season: 1, Episode: 1}}}, "title-matched Covers are not read", identityContradicted},
		{ep, provider.Candidate{Release: "Show NCOP", MatchedBy: rank.ID, Unconfirmed: true}, "unconfirmed", identityUnconfirmed},
		{ep, provider.Candidate{Release: "Show.S01E02", MatchedBy: rank.ID, Unconfirmed: true}, "unconfirmed and contradicted", identityContradicted},
		{double, provider.Candidate{Release: "Show.S01E01E02", MatchedBy: rank.ID}, "both items", identityOK},
		{double, provider.Candidate{Release: "Show.S01E02", MatchedBy: rank.ID}, "one of two items", identityPartial},
		{double, provider.Candidate{Release: "Show.S01", MatchedBy: rank.ID}, "a pack for two items", identityPartial},
		{film, provider.Candidate{Release: "Dune.2021", Title: "Dune", Year: 2021, MatchedBy: rank.Title}, "a title match with its year", identityOK},
		{film, provider.Candidate{Release: "Dune.1984", Title: "Dune", Year: 1984, MatchedBy: rank.Title}, "a remake", identityContradicted},
		{film, provider.Candidate{Release: "Dune", Title: "Dune", MatchedBy: rank.Title}, "a title match with no year", identityUnconfirmed},
		{film, provider.Candidate{Release: "Dune", MatchedBy: rank.Hash}, "a hash match with no year", identityOK},
		{&subject{titles: []string{"Dune"}, kind: media.Movie}, provider.Candidate{Release: "Dune", Title: "Dune", Year: 2021, MatchedBy: rank.Title}, "a title match the root has no year for", identityUnconfirmed},
	}
	for _, c := range cases {
		if got, _ := identify(c.s, &c.c); got != c.want {
			t.Errorf("%s: identify = %d, want %d", c.name, got, c.want)
		}
	}
}

// TestCoverageScheme pins that a candidate's Covers hold an item only in the
// item's own scheme: S01E05 in TVDB order is another episode than S01E05 in
// TMDB order, so Covers in another scheme alone leave it unconfirmed (U6),
// and a split landing is held place by place.
func TestCoverageScheme(t *testing.T) {
	tmdb := func(s, e int) media.Numbering { return media.Numbering{Scheme: media.TMDB, Season: s, Episode: e} }
	tvdb := func(s, e int) media.Numbering { return media.Numbering{Scheme: media.TVDB, Season: s, Episode: e} }
	ep := episodes([]string{"Show"}, 0, tmdb(1, 5))
	split := episodes([]string{"Show"}, 0, tmdb(1, 5), tmdb(1, 6))
	id := func(covers ...media.Numbering) provider.Candidate {
		return provider.Candidate{Release: "[G] Show - 05", MatchedBy: rank.ID, Covers: covers}
	}
	cases := []struct {
		s    *subject
		c    provider.Candidate
		name string
		want identity
	}{
		{ep, id(tmdb(1, 5)), "its place in its scheme", identityOK},
		{ep, id(tvdb(1, 5)), "the same place in another scheme", identityUnconfirmed},
		{ep, id(tmdb(1, 6)), "another place in its scheme", identityContradicted},
		{ep, id(tvdb(1, 5), tmdb(1, 5)), "its place among another scheme's", identityOK},
		{split, id(tmdb(1, 5), tmdb(1, 6)), "a split landing on both places", identityOK},
		{split, id(tmdb(1, 5), tvdb(1, 6)), "a split landing, one place in another scheme", identityPartial},
	}
	for _, c := range cases {
		if got, _ := identify(c.s, &c.c); got != c.want {
			t.Errorf("%s: identify = %d, want %d", c.name, got, c.want)
		}
	}
}

// TestSecondaryID pins U10: a match on the root's identifying id keeps
// today's verdict, a match on another id is automatic only with a matching
// title, offered for manual choice with a year alone or no evidence, and
// dropped when its title or year contradicts the media.
func TestSecondaryID(t *testing.T) {
	film := &subject{titles: []string{"Dune"}, year: 2021, kind: media.Movie, identifying: media.TMDB}
	ep := episodes([]string{"Show"}, 2020, media.Numbering{Scheme: media.TVDB, Season: 1, Episode: 1})
	ep.identifying = media.TVDB
	by := func(s media.Scheme, title string, year int) provider.Candidate {
		return provider.Candidate{Release: "Dune.S01E01", Title: title, Year: year, MatchedBy: rank.ID, MatchedID: s}
	}
	who := episodes([]string{"Doctor Who (2005)"}, 2005, media.Numbering{Scheme: media.TVDB, Season: 1, Episode: 1})
	who.identifying = media.TVDB
	office := episodes([]string{"The Office (US)"}, 2005, media.Numbering{Scheme: media.TVDB, Season: 1, Episode: 1})
	office.identifying = media.TVDB
	bare := episodes([]string{"The Office"}, 2005, media.Numbering{Scheme: media.TVDB, Season: 1, Episode: 1})
	bare.identifying = media.TVDB
	byTitle := func(s media.Scheme, title string) provider.Candidate {
		return provider.Candidate{Release: "S01E01.srt", Title: title, MatchedBy: rank.ID, MatchedID: s}
	}
	series := func(year int, titles ...string) *subject {
		s := episodes(titles, year, media.Numbering{Scheme: media.TVDB, Season: 1, Episode: 1})
		s.identifying = media.TVDB
		return s
	}
	original := series(1963, "Doctor Who")
	charmed := series(1998, "Charmed")
	hunter := series(1999, "Hunter x Hunter")
	officeAlt := series(2005, "The Office (US)", "The Office")
	frieren := episodes([]string{"Sousou no Frieren"}, 2023, media.Numbering{Scheme: media.TVDB, Season: 1, Episode: 5})
	frieren.identifying = media.TVDB
	titled := func(title, release string) provider.Candidate {
		return provider.Candidate{Release: release, Title: title, MatchedBy: rank.Title}
	}
	cases := []struct {
		s    *subject
		c    provider.Candidate
		name string
		want identity
	}{
		{film, by(media.TMDB, "", 0), "the identifying id with no evidence", identityOK},
		{film, by(media.TMDB, "Other", 0), "the identifying id with another title", identityContradicted},
		{film, by(media.IMDb, "Dune", 0), "a secondary id with its title", identityOK},
		{film, by(media.IMDb, "", 2022), "a secondary id with a year alone", identityUnconfirmed},
		{film, by(media.IMDb, "", 0), "a secondary id with no evidence", identityUnconfirmed},
		{film, by(media.IMDb, "Other", 2021), "a secondary id with another title", identityContradicted},
		{film, by(media.IMDb, "Dune", 2018), "a secondary id with a year three off", identityContradicted},
		{film, by(media.None, "", 0), "an id match naming no scheme", identityUnconfirmed},
		{ep, provider.Candidate{Release: "Show.S01E01", MatchedBy: rank.ID, MatchedID: media.TVDB}, "an episode by the identifying id", identityOK},
		{ep, provider.Candidate{Release: "Show.S01E01", Title: "Show", MatchedBy: rank.ID, MatchedID: media.IMDb}, "an episode by a secondary id with its title", identityOK},
		{ep, provider.Candidate{Release: "Show.S01E01", Year: 2020, MatchedBy: rank.ID, MatchedID: media.IMDb}, "an episode by a secondary id with a year alone", identityUnconfirmed},
		{ep, provider.Candidate{Release: "Show.S01E02", MatchedBy: rank.ID, MatchedID: media.IMDb}, "an episode by a secondary id naming another episode", identityContradicted},
		{who, byTitle(media.TVDB, "Doctor Who"), "the identifying id, the source's title disambiguated", identityOK},
		{who, byTitle(media.IMDb, "Doctor Who"), "a secondary id, the source's title disambiguated", identityOK},
		{who, byTitle(media.IMDb, "Doctor Who (1963)"), "a secondary id naming the other show of that title", identityContradicted},
		{who, provider.Candidate{Release: "Doctor.Who.S01E01", Year: 2005, MatchedBy: rank.ID, MatchedID: media.IMDb}, "a secondary id with the disambiguating year alone", identityUnconfirmed},
		{office, byTitle(media.IMDb, "The Office"), "a secondary id, the source's title regional", identityOK},
		{office, byTitle(media.IMDb, "The Office (UK)"), "a secondary id naming another region's show", identityContradicted},
		{bare, byTitle(media.TVDB, "The Office (US)"), "the identifying id, the site's title disambiguated", identityOK},
		{original, byTitle(media.TMDB, "Doctor Who (2005)"), "a secondary id, the site naming the remake by its year", identityContradicted},
		{hunter, byTitle(media.IMDb, "Hunter x Hunter (2011)"), "a secondary id, the site naming the remake by its year", identityContradicted},
		{charmed, byTitle(media.IMDb, "Charmed (1998)"), "a secondary id, the site's title disambiguated by the root's year", identityOK},
		{bare, byTitle(media.IMDb, "The Office (UK)"), "a secondary id, the site's disambiguator one the root lacks", identityUnconfirmed},
		{bare, byTitle(media.TVDB, "The Office (UK)"), "the identifying id, the site's disambiguator one the root lacks", identityOK},
		{officeAlt, byTitle(media.IMDb, "The Office (UK)"), "a secondary id naming another region's show beside a bare alternate title", identityContradicted},
		{charmed, titled("Charmed (2018)", "Charmed.S01E01"), "a title match, the site naming the remake by its year", identityContradicted},
		{charmed, titled("Charmed (1998)", "Charmed.S01E01"), "a title match, the site's title disambiguated by the root's year", identityOK},
		{charmed, provider.Candidate{Release: "Charmed.S01E01", Title: "Charmed (2018)", Year: 1998, MatchedBy: rank.Title}, "a title match, the site's year field agreeing but its title naming the remake", identityContradicted},
		{bare, titled("The Office (UK)", "The.Office.S01E01"), "a title match, the site's disambiguator one the root lacks", identityUnconfirmed},
		{office, titled("", "The.Office.UK.Complete.720p.srt"), "a title match, the release naming another region's show", identityContradicted},
		{who, titled("", "Doctor.Who.1963.Complete.srt"), "a title match, the release naming the other show's year", identityContradicted},
		{who, titled("", "Doctor.Who.2005.S01E01.720p.HDTV.srt"), "a title match, the release spelling the root's year as a word", identityOK},
		{office, titled("", "The.Office.US.S01E01.720p.srt"), "a title match, the release spelling the root's country as a word", identityOK},
		{charmed, titled("", "Charmed.2018.S01E01.srt"), "a title match, the release stating the remake's year", identityContradicted},
		{bare, titled("", "The.Office.UK.S01E01.srt"), "a title match, the release's disambiguator one the root lacks", identityUnconfirmed},
		{frieren, titled("", "[SubsPlease] Sousou no Frieren (01-28) (1080p) [Batch]"), "a title match, the release's groups its metadata", identityOK},
	}
	for _, c := range cases {
		if got, _ := identify(c.s, &c.c); got != c.want {
			t.Errorf("%s: identify = %d, want %d", c.name, got, c.want)
		}
	}
}

func TestFitRelease(t *testing.T) {
	cases := []struct {
		title, release string
		want           titleFit
		year           int
	}{
		{"Dragon Ball", "[Group] Dragon Ball - 05 [1080p]", fitNamed, 0},
		{"Dragon Ball", "[Group] Dragon Ball Z - 05 [1080p]", fitOther, 0},
		{"Dragon Ball", "Dragon.Ball.GT.1080p", fitOther, 0},
		{"Dragon Ball", "Dragon.Ball.1080p", fitNamed, 0},
		{"Dragon Ball", "Dragon.Ballz.1080p", fitOther, 0},
		{"Ball", "Dragon.Ball.1080p", fitNamed, 0},
		{"Ball", "Dragonball.1080p", fitOther, 0},
		{"", "Anything", fitUnknown, 0},
		{"Frieren", "[Judas] Frieren - S01E01.en.srt", fitNamed, 0},
		{"Scream", "Scream.VI.2023.1080p.srt", fitOther, 0},
		{"Bob's Burgers", "Bobs.Burgers.S01E01.720p.srt", fitNamed, 0},
		{"Breaking Bad", "S01E01.en.srt", fitUnknown, 0},
		{"Breaking Bad", "…", fitOther, 0},
		{"Breaking Bad", "[Group]", fitUnknown, 0},
		{"Doctor Who (2005)", "Doctor.Who.S01E01.720p.srt", fitNamed, 0},
		{"Doctor Who (2005)", "Doctor.Who.720p.srt", fitNamed, 0},
		{"Doctor Who (2005)", "Doctor.Who.2005.S01E01.720p.HDTV.srt", fitNamed, 0},
		{"Doctor Who (2005)", "Doctor.Who.1963.Complete.srt", fitOther, 0},
		{"Doctor Who (2005)", "Doctor.Who.(1963).720p.srt", fitOther, 0},
		{"Doctor Who (2005)", "Doctor.Who.1963.S01E01.srt", fitOther, 0},
		{"The Office (US)", "The.Office.US.720p.srt", fitNamed, 0},
		{"The Office (US)", "The.Office.US.S01E01.720p.srt", fitNamed, 0},
		{"The Office (US)", "The.Office.UK.Complete.720p.srt", fitOther, 0},
		{"The Office (US)", "The.Office.UK.S01E01.srt", fitOther, 0},
		{"The Office", "The.Office.UK.Complete.srt", fitGrouped, 0},
		{"The Office", "The.Office.UK.S01E01.srt", fitGrouped, 0},
		{"Charmed", "Charmed.2018.S01E01.srt", fitNamed, 2018},
		{"Charmed", "Charmed (2018) - S01E01.srt", fitGrouped, 2018},
		{"Charmed", "Charmed (2018) 720p.srt", fitGrouped, 2018},
		{"Dune", "Dune.2021.1080p.srt", fitNamed, 2021},
		{"Blade Runner", "Blade.Runner.2049.2017.1080p.srt", fitNamed, 2049},
		{"Blade Runner 2049", "Blade.Runner.2049.2017.1080p.srt", fitNamed, 2017},
		{"Sousou no Frieren", "[SubsPlease] Sousou no Frieren (01-28) (1080p) [Batch]", fitNamed, 0},
		{"Sousou no Frieren", "[Judas] Sousou no Frieren (Season 1) [1080p][HEVC]", fitNamed, 0},
		{"Sousou no Frieren", "[Group] Sousou no Frieren (BD 1080p) - 05", fitNamed, 0},
		{"Doctor Who (2005)", "[Group] Doctor Who (1080p) - 05", fitNamed, 0},
		{"Charmed", "Charmed (1080p) (2018) - S01E01.srt", fitGrouped, 2018},
		{"The Office", "The Office (UK) (1080p)", fitGrouped, 0},
	}
	for _, c := range cases {
		if got, year := fitRelease([]string{c.title}, c.release); got != c.want || year != c.year {
			t.Errorf("fitRelease(%q, %q) = %d, %d, want %d, %d", c.title, c.release, got, year, c.want, c.year)
		}
	}
}

func TestFitTitle(t *testing.T) {
	cases := []struct {
		titles []string
		name   string
		want   titleFit
		year   int
	}{
		{[]string{"The King’s Speech"}, "The King's Speech", fitNamed, 0},
		{[]string{"Ranma ½"}, "Ranma 1/2", fitNamed, 0},
		{[]string{"Kış Uykusu"}, "KIŞ UYKUSU", fitNamed, 0},
		{[]string{"Breaking Bad"}, "", fitUnknown, 0},
		{[]string{"Breaking Bad"}, "…", fitOther, 0},
		{[]string{"Breaking Bad"}, "́", fitOther, 0},
		{[]string{"…"}, "́", fitNamed, 0},
		{[]string{""}, "Anything", fitUnknown, 0},
		{nil, "Anything", fitUnknown, 0},
		{[]string{"Doctor Who (2005)"}, "Doctor Who", fitNamed, 0},
		{[]string{"The Office (US) (2005)"}, "The Office (US)", fitNamed, 0},
		{[]string{"The Office (US) (2005)"}, "the.office", fitNamed, 0},
		{[]string{"The Office (US)"}, "The Office US", fitNamed, 0},
		{[]string{"The Office (US)"}, "The Office (UK)", fitOther, 0},
		{[]string{"Doctor Who (2005)"}, "Doctor Who (1963)", fitOther, 0},
		{[]string{"Doctor Who"}, "Doctor Who (2005)", fitGrouped, 2005},
		{[]string{"Hunter x Hunter"}, "Hunter x Hunter (2011)", fitGrouped, 2011},
		{[]string{"The Office"}, "The Office (UK)", fitGrouped, 0},
		{[]string{"The Office"}, "The Office (UK) (2001)", fitGrouped, 2001},
		{[]string{"The Office (US)", "The Office"}, "The Office (UK)", fitOther, 0},
		{[]string{"The Office", "The Office (US)"}, "The Office (US)", fitNamed, 0},
		{[]string{"Blade Runner"}, "Blade Runner 2049", fitOther, 0},
		{[]string{"The Office"}, "The Office US", fitOther, 0},
		{[]string{"Charmed"}, "Charmed Reboot", fitOther, 0},
		{[]string{"(2005)"}, "", fitUnknown, 0},
		{[]string{"(2005)"}, "…", fitOther, 0},
	}
	for _, c := range cases {
		if got, year := fitTitles(c.titles, c.name, fitTitle); got != c.want || year != c.year {
			t.Errorf("fitTitles(%q, %q) = %d, %d, want %d, %d", c.titles, c.name, got, year, c.want, c.year)
		}
	}
}

func TestIdentifyPlaced(t *testing.T) {
	heartOfGold := media.Numbering{Season: 1, Episode: 12}
	theMessage := media.Numbering{Season: 1, Episode: 14}
	ep := episodes([]string{"Firefly"}, 2002, heartOfGold)
	double := episodes([]string{"Firefly"}, 2002, heartOfGold, media.Numbering{Season: 1, Episode: 13})
	placed := func(release string, covers ...media.Numbering) provider.Candidate {
		return provider.Candidate{Release: release, Title: "Firefly", MatchedBy: rank.Title, Covers: covers, Placed: true}
	}
	unconfirmed := func(release string) provider.Candidate {
		return provider.Candidate{Release: release, Title: "Firefly", MatchedBy: rank.Title, Unconfirmed: true}
	}
	cases := []struct {
		s    *subject
		c    provider.Candidate
		name string
		want identity
	}{
		{ep, placed("Firefly 1x14 Heart of Gold", heartOfGold), "placed on the item over a name naming another episode", identityOK},
		{ep, placed("Firefly 1x14 Heart of Gold", theMessage), "placed elsewhere", identityContradicted},
		{ep, placed("Firefly 1x12 Heart of Gold", theMessage), "placed on another item, its name naming this one", identityContradicted},
		{double, placed("Firefly 1x12 Heart of Gold", heartOfGold), "placed on one of two items", identityPartial},
		{ep, unconfirmed("Firefly 1x14 Heart of Gold"), "unconfirmed, its name naming another episode", identityContradicted},
		{ep, unconfirmed("Firefly (DVDRip.ORPHEUS)"), "unconfirmed, its name naming nothing", identityUnconfirmed},
	}
	for _, c := range cases {
		got, byNumber := identify(c.s, &c.c)
		if got != c.want || byNumber {
			t.Errorf("%s: identify = %d, by number %t, want %d and not by number", c.name, got, byNumber, c.want)
		}
		if got == identityUnconfirmed {
			if why := (&Engine{}).whyNot(language.Tag{}, &judged{offer: &offer{ident: got}}); why != IdentityUnconfirmed {
				t.Errorf("%s: WhyNot %v, want IdentityUnconfirmed", c.name, why)
			}
		}
	}
}

func TestOfferedIDMatchOffScheme(t *testing.T) {
	offer := func(id media.Scheme) provider.Candidate {
		return provider.Candidate{Release: "[G] Show S02E05.mkv", MatchedBy: rank.ID, MatchedID: id, Unconfirmed: true}
	}
	tmdb := episodes([]string{"Show"}, 0, media.Numbering{Scheme: media.TMDB, Season: 1, Episode: 7})
	tmdb.identifying = media.TMDB
	tvdb := episodes([]string{"Show"}, 0, media.Numbering{Scheme: media.TVDB, Season: 1, Episode: 7})
	tvdb.identifying = media.TVDB
	if c := offer(media.TMDB); identityOf(tmdb, &c) != identityUnconfirmed {
		t.Errorf("TMDB item: identify = %d, want unconfirmed", identityOf(tmdb, &c))
	}
	if c := offer(media.TVDB); identityOf(tvdb, &c) != identityContradicted {
		t.Errorf("TVDB item: identify = %d, want contradicted", identityOf(tvdb, &c))
	}
	mixed := episodes([]string{"Show"}, 0, media.Numbering{Scheme: media.TMDB, Season: 1, Episode: 7}, media.Numbering{Scheme: media.TVDB, Season: 1, Episode: 7})
	mixed.identifying = media.TMDB
	if c := offer(media.TMDB); identityOf(mixed, &c) != identityContradicted {
		t.Errorf("TMDB and TVDB items: identify = %d, want contradicted", identityOf(mixed, &c))
	}
}

func identityOf(s *subject, c *provider.Candidate) identity {
	id, _ := identify(s, c)
	return id
}
