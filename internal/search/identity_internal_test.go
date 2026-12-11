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
	}
	for _, c := range cases {
		if got, _ := identify(c.s, &c.c); got != c.want {
			t.Errorf("%s: identify = %d, want %d", c.name, got, c.want)
		}
	}
}

func TestReleaseNamesTitle(t *testing.T) {
	cases := []struct {
		title, release string
		want           bool
	}{
		{"Dragon Ball", "[Group] Dragon Ball - 05 [1080p]", true},
		{"Dragon Ball", "[Group] Dragon Ball Z - 05 [1080p]", false},
		{"Dragon Ball", "Dragon.Ball.GT.1080p", false},
		{"Dragon Ball", "Dragon.Ball.1080p", true},
		{"Dragon Ball", "Dragon.Ballz.1080p", false},
		{"Ball", "Dragon.Ball.1080p", true},
		{"Ball", "Dragonball.1080p", false},
		{"", "Anything", true},
		{"Frieren", "[Judas] Frieren - S01E01.en.srt", true},
		{"Scream", "Scream.VI.2023.1080p.srt", false},
		{"Bob's Burgers", "Bobs.Burgers.S01E01.720p.srt", true},
		{"Breaking Bad", "S01E01.en.srt", true},
		{"Breaking Bad", "…", false},
		{"Doctor Who (2005)", "Doctor.Who.S01E01.720p.srt", true},
		{"Doctor Who (2005)", "Doctor.Who.720p.srt", true},
		{"The Office (US)", "The.Office.US.720p.srt", true},
	}
	for _, c := range cases {
		if got := anyReleaseNameMatches([]string{c.title}, c.release); got != c.want {
			t.Errorf("%q names %q = %v, want %v", c.release, c.title, got, c.want)
		}
	}
}

func TestTitlesMatch(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"The King’s Speech", "The King's Speech", true},
		{"Ranma ½", "Ranma 1/2", true},
		{"Kış Uykusu", "KIŞ UYKUSU", true},
		{"Breaking Bad", "", true},
		{"Breaking Bad", "…", false},
		{"Breaking Bad", "́", false},
		{"…", "́", true},
		{"Doctor Who (2005)", "Doctor Who", true},
		{"The Office (US) (2005)", "The Office (US)", true},
		{"The Office (US) (2005)", "the.office", true},
		{"The Office (US)", "The Office (UK)", false},
		{"Doctor Who (2005)", "Doctor Who (1963)", false},
		{"(2005)", "", true},
		{"(2005)", "…", false},
	}
	for _, c := range cases {
		if got := titlesMatch(c.a, c.b); got != c.want {
			t.Errorf("titlesMatch(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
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
