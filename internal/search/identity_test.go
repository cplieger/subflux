package search

import (
	"testing"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/rank"
)

func TestIdentify(t *testing.T) {
	dune := &subject{titles: []string{"Dune"}, year: 2021, kind: media.Movie}
	film := &subject{titles: []string{"Dune"}, year: 2021, kind: media.Movie, identifying: media.TMDB}
	by := func(s media.Scheme, title string, year int) provider.Candidate {
		return provider.Candidate{Release: "Dune.1080p", Title: title, Year: year, MatchedBy: rank.ID, MatchedID: s}
	}
	for _, c := range []struct {
		s    *subject
		c    provider.Candidate
		name string
		want identity
	}{
		{dune, provider.Candidate{Release: "Dune.2021", Title: "Dune", Year: 2021, MatchedBy: rank.Title}, "a title match with its year", identityOK},
		{dune, provider.Candidate{Release: "Dune.1984", Title: "Dune", Year: 1984, MatchedBy: rank.Title}, "a remake", identityContradicted},
		{dune, provider.Candidate{Release: "Dune", Title: "Dune", MatchedBy: rank.Title}, "a title match with no year", identityUnconfirmed},
		{dune, provider.Candidate{Release: "Dune", MatchedBy: rank.Hash}, "a hash match with no year", identityOK},
		{&subject{titles: []string{"Dune"}, kind: media.Movie}, provider.Candidate{Release: "Dune", Title: "Dune", Year: 2021, MatchedBy: rank.Title}, "a title match the root has no year for", identityUnconfirmed},
		{film, by(media.TMDB, "", 0), "the identifying id with no evidence", identityOK},
		{film, by(media.TMDB, "Other", 0), "the identifying id with another title", identityContradicted},
		{film, by(media.IMDb, "Dune", 0), "a secondary id with its title", identityOK},
		{film, by(media.IMDb, "", 2022), "a secondary id with a year alone", identityUnconfirmed},
		{film, by(media.IMDb, "", 0), "a secondary id with no evidence", identityUnconfirmed},
		{film, by(media.IMDb, "Other", 2021), "a secondary id with another title", identityContradicted},
		{film, by(media.IMDb, "Dune", 2018), "a secondary id with a year three off", identityContradicted},
		{film, by(media.None, "", 0), "an id match naming no scheme", identityUnconfirmed},
		{film, provider.Candidate{Release: "Dune", MatchedBy: rank.ID, MatchedID: media.TMDB, Unconfirmed: true}, "one its site does not vouch for", identityUnconfirmed},
	} {
		if got := identify(c.s, &c.c); got != c.want {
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
