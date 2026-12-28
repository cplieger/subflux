package search

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
)

func tagOf(t *testing.T, s string) language.Tag {
	t.Helper()
	tag, ok := language.Parse(s)
	if !ok {
		t.Fatalf("%q is no language", s)
	}
	return tag
}

// orders calls f with every order of pack.
func orders(pack []string, f func([]string)) {
	var walk func(k int)
	walk = func(k int) {
		if k == len(pack) {
			f(slices.Clone(pack))
			return
		}
		for i := k; i < len(pack); i++ {
			pack[k], pack[i] = pack[i], pack[k]
			walk(k + 1)
			pack[k], pack[i] = pack[i], pack[k]
		}
	}
	walk(0)
}

// TestFilmOfArchive: the files of an archive that a film may be are the same
// in every order they lie in: one is taken as it is, several are compared,
// and sure says whether each of them is the film.
func TestFilmOfArchive(t *testing.T) {
	dune := subject{titles: []string{"Dune"}, year: 2021, kind: media.Movie}
	film := func(year int, titles ...string) subject {
		return subject{titles: titles, year: year, kind: media.Movie}
	}
	for _, c := range []struct {
		name   string
		lang   string // en when empty
		disc   string
		pack   []string
		want   []string
		of     subject
		manual bool
		sure   bool
		// compared: the one wanted is taken only when it is measured.
		compared bool
	}{
		{name: "another film", pack: []string{"Arrival.2016.srt", "Dune.2021.srt"}, want: []string{"Dune.2021.srt"}},
		{name: "another film with no year", pack: []string{"Arrival.srt", "Dune.srt"}, want: []string{"Dune.srt"}},
		{name: "its sequel", pack: []string{"Dune.Part.Two.2024.srt", "Dune.2021.srt"}, want: []string{"Dune.2021.srt"}},
		{name: "its older namesake", pack: []string{"Dune (1984).srt", "Dune (2021).srt"}, want: []string{"Dune (2021).srt"}},
		{name: "its older namesake beside a name with no year", pack: []string{"Dune.1984.srt", "Dune.srt"}, want: []string{"Dune.srt"}},
		{name: "its older namesake alone", pack: []string{"Dune.1984.srt"}},
		{name: "its older namesake alone, picked by a person", pack: []string{"Dune.1984.srt"}, manual: true, want: []string{"Dune.1984.srt"}},
		{name: "the exact year before one year off", pack: []string{"Dune.2020.srt", "Dune.2021.srt"}, want: []string{"Dune.2021.srt"}},
		{name: "one year off before no year", pack: []string{"Dune.2020.srt", "Dune.srt"}, want: []string{"Dune.2020.srt"}},
		{name: "its title in another language, by the year", pack: []string{"Diuna.2021.srt", "Przybycie.2016.srt", "readme.srt"}, want: []string{"Diuna.2021.srt"}},
		{name: "a folder for each film", pack: []string{"Arrival (2016)/en.srt", "Dune (1984)/en.srt", "Dune (2021)/en.srt"}, want: []string{"Dune (2021)/en.srt"}},
		{name: "folders inside folders", pack: []string{"Dune (1984)/Subs/en.srt", "Dune (2021)/Subs/en.srt"}, want: []string{"Dune (2021)/Subs/en.srt"}},
		{name: "a folder with no year around folders with one", pack: []string{"Dune films/Dune (1984)/Dune.srt", "Dune films/Dune (2021)/Dune.srt"}, want: []string{"Dune films/Dune (2021)/Dune.srt"}},
		{name: "a folder spanning the years", pack: []string{"Dune (1984-2021)/Dune.1984.srt", "Dune (1984-2021)/Dune.2021.srt"}, want: []string{"Dune (1984-2021)/Dune.2021.srt"}},
		{name: "its sequel by name, it by folder", pack: []string{"Dune.Part.Two.2024.srt", "Dune (2021)/en.srt"}, want: []string{"Dune (2021)/en.srt"}},
		{name: "another film in its folder", pack: []string{"Dune (2021)/Arrival.srt", "Dune (2021)/Dune.srt"}, want: []string{"Dune (2021)/Dune.srt"}},
		{name: "a remaster's second year", pack: []string{"Dune.1984.Remastered.2021.srt", "Dune.2021.srt"}, want: []string{"Dune.2021.srt"}},
		{name: "a remaster's second year beside a name that says nothing", pack: []string{"Dune.1984.Remastered.2021.en.srt", "subtitle.en.srt"}, want: []string{"subtitle.en.srt"}},
		{name: "a title that holds a year", of: film(2017, "Blade Runner 2049"), pack: []string{"Blade.Runner.1982.srt", "Blade.Runner.2049.2017.srt"}, want: []string{"Blade.Runner.2049.2017.srt"}},
		{name: "a title that is a year", of: film(2019, "1917"), pack: []string{"1917.srt", "Midway.2019.srt"}, want: []string{"1917.srt"}},

		{name: "two releases of it", sure: true, pack: []string{"Dune.2021.WEB.srt", "Dune.2021.BluRay.srt"}, want: []string{"Dune.2021.WEB.srt", "Dune.2021.BluRay.srt"}},
		{name: "it and its sequel with no year", of: film(2001, "Shrek"), pack: []string{"Shrek.srt", "Shrek.2.srt"}, want: []string{"Shrek.srt"}},
		{name: "it and its sequel in words with no year", pack: []string{"Dune.srt", "Dune.Part.Two.srt"}, want: []string{"Dune.srt", "Dune.Part.Two.srt"}},
		{name: "its sequel a year later", of: film(2004, "Saw"), pack: []string{"Saw 2 2005.srt", "Saw.srt"}, want: []string{"Saw.srt"}},
		{name: "its sequel beside a name that says nothing", of: film(2004, "Saw"), pack: []string{"Saw 2 2005.en.srt", "English.srt"}, want: []string{"English.srt"}},
		{name: "a film whose title holds a number", of: film(2004, "Shrek 2"), pack: []string{"Shrek.2001.srt", "Shrek.2.srt"}, want: []string{"Shrek.2.srt"}},
		{name: "numbered parts of it", pack: []string{"Dune.2021.1.srt", "Dune.2021.2.srt"}, want: []string{"Dune.2021.1.srt", "Dune.2021.2.srt"}},
		{name: "numbered parts of it before a language", pack: []string{"Dune.2021.1.en.srt", "Dune.2021.2.en.sdh.srt", "Dune.2021.2.en.srt"}, want: []string{"Dune.2021.1.en.srt", "Dune.2021.2.en.srt"}},
		{name: "a trilogy by number and year", of: film(2004, "Shrek 2"), pack: []string{"Shrek.2001.srt", "Shrek.2.2004.srt", "Shrek.3.2007.srt"}, want: []string{"Shrek.2.2004.srt"}},
		{name: "a trilogy by number", of: film(2005, "Saw 2"), pack: []string{"Saw.1.srt", "Saw.2.srt", "Saw.3.srt"}, want: []string{"Saw.2.srt"}},
		{name: "the first of a trilogy by number", of: film(2004, "Saw"), pack: []string{"Saw.1.srt", "Saw.2.srt", "Saw.3.srt"}, want: []string{"Saw.1.srt"}, compared: true},
		{name: "halves called parts", pack: []string{"Dune.2021.Part1.srt", "Dune.2021.Part2.srt"}, want: []string{"Dune.2021.Part1.srt", "Dune.2021.Part2.srt"}},
		{name: "halves before a language in words", pack: []string{"Dune.2021.Part1.English.srt", "Dune.2021.Part2.English.srt"}, want: []string{"Dune.2021.Part1.English.srt", "Dune.2021.Part2.English.srt"}},
		{name: "discs counted with zeros", pack: []string{"Dune.2021.CD01of02.en.srt", "Dune.2021.CD02of02.en.srt"}},
		{name: "releases with sound in 5.1", sure: true, pack: []string{"Dune.2021.BluRay.DD5.1.srt", "Dune.2021.WEB.DDP5.1.srt"}, want: []string{"Dune.2021.BluRay.DD5.1.srt", "Dune.2021.WEB.DDP5.1.srt"}},
		{name: "discs of a set", pack: []string{"Dune.2021.CD01.srt", "Dune.2021.cd2of2.srt"}},
		{name: "one numbered part surer than the other", pack: []string{"Dune.2021.1.srt", "Dune.2.srt"}, want: []string{"Dune.2021.1.srt"}, compared: true},
		{name: "a number alone in its archive", pack: []string{"Dune.2021.1.srt", "Arrival.2016.srt"}, want: []string{"Dune.2021.1.srt"}},
		{name: "names that say nothing", pack: []string{"1.srt", "2.srt"}, want: []string{"1.srt", "2.srt"}},
		{name: "names that say nothing, picked by a person", manual: true, sure: true, pack: []string{"1.srt", "2.srt"}, want: []string{"1.srt", "2.srt"}},

		{name: "both halves", pack: []string{"dune-cd1.srt", "dune-cd2.srt"}},
		{name: "a folder for each half", pack: []string{"CD1/dune.srt", "CD2/dune.srt"}},
		{name: "halves counted", pack: []string{"dune.1of2.srt", "dune.2of2.srt"}},
		{name: "a whole one beside its halves", pack: []string{"dune-cd1.srt", "dune-cd2.srt", "dune.srt"}, want: []string{"dune.srt"}},
		{name: "a whole one for a video that is a half", disc: "2", pack: []string{"Dune.CD2.srt", "Dune.2021.srt"}, want: []string{"Dune.CD2.srt"}},
		{name: "a video that is the second half", disc: "2", pack: []string{"Dune.Disc.1.srt", "Dune.Disc.2.srt"}, want: []string{"Dune.Disc.2.srt"}},
		{name: "a disc's size", pack: []string{"Dune.2021.DVD9.srt"}, want: []string{"Dune.2021.DVD9.srt"}},
		{name: "a release of two discs in one file", pack: []string{"Dune.2021.2CD.srt"}, want: []string{"Dune.2021.2CD.srt"}},

		{name: "commentary", pack: []string{"Dune.2021.Commentary.srt", "Dune.2021.srt"}, want: []string{"Dune.2021.srt"}},
		{name: "a folder with extras beside it", pack: []string{"Dune (2021) + Extras/Dune.srt"}, want: []string{"Dune (2021) + Extras/Dune.srt"}},
		{name: "a folder of extras", pack: []string{"Extras/Dune.2021.srt", "Dune.srt"}, want: []string{"Dune.srt"}},
		{name: "a film called by that word", of: film(2005, "Extras"), pack: []string{"Extras.2005.srt"}, want: []string{"Extras.2005.srt"}},
		{name: "a flag its folder names and its name denies", pack: []string{"Forced/Dune.2021.Non-Forced.srt"}, want: []string{"Forced/Dune.2021.Non-Forced.srt"}},
		{name: "a folder of commentary in a language", pack: []string{"Dune.2021.srt", "Commentary (English)/Dune.2021.en.srt"}, want: []string{"Dune.2021.srt"}},
		{name: "a flag its folder denies", pack: []string{"Non-Forced/Dune.2021.forced.srt"}},
		{name: "a folder for hearing impaired", pack: []string{"SDH/Dune.2021.srt", "Dune.2021.srt"}, want: []string{"Dune.2021.srt"}},

		{name: "another language's country in capitals", pack: []string{"Dune.2021.pt-BR.srt", "subtitle.en.srt"}, want: []string{"subtitle.en.srt"}},
		{name: "another language", pack: []string{"Dune.2021.fr.srt", "Dune.2021.en.srt"}, want: []string{"Dune.2021.en.srt"}},
		{name: "the language before a name with none", pack: []string{"Dune.2021.srt", "Dune.2021.en.srt"}, want: []string{"Dune.2021.en.srt"}},
		{name: "a language as the whole name", pack: []string{"fr.srt", "en.srt"}, want: []string{"en.srt"}},
		{name: "a language in words", pack: []string{"French.srt", "English.srt"}, want: []string{"English.srt"}},
		{name: "a language in words after the release", pack: []string{"Dune.2021.French.srt", "Dune.2021.English.srt"}, want: []string{"Dune.2021.English.srt"}},
		{name: "a release in French", pack: []string{"Dune.2021.FRENCH.srt"}, want: []string{"Dune.2021.FRENCH.srt"}},
		{name: "a language in words and capitals as the whole name", pack: []string{"FRENCH.srt", "ENGLISH.srt"}, want: []string{"ENGLISH.srt"}},
		{name: "a language in words after a space", pack: []string{"Dune (2021) Arabic.srt", "Dune (2021) English.srt"}, want: []string{"Dune (2021) English.srt"}},
		{name: "a language in words after a dash", pack: []string{"Dune.2021-Arabic.srt", "Dune.2021-English.srt"}, want: []string{"Dune.2021-English.srt"}},
		{name: "a site's tag that is a code", pack: []string{"Dune.2021.1080p.BluRay.x264-[YTS.AM].srt"}, want: []string{"Dune.2021.1080p.BluRay.x264-[YTS.AM].srt"}},
		{name: "a site's tag that is another code", pack: []string{"Dune.2021.1080p.BluRay.x264-[YTS.LT].srt"}, want: []string{"Dune.2021.1080p.BluRay.x264-[YTS.LT].srt"}},
		{name: "a site's tag in small letters", pack: []string{"Dune.2021.1080p.BluRay.x264-[yts.am].srt"}, want: []string{"Dune.2021.1080p.BluRay.x264-[yts.am].srt"}},
		{name: "channels that are a code", pack: []string{"Dune 2021 DTS 5.1 CH.srt"}, want: []string{"Dune 2021 DTS 5.1 CH.srt"}},
		{name: "a volume that is a code", of: film(2013, "Nymphomaniac"), pack: []string{"Nymphomaniac Vol. II.srt"}, want: []string{"Nymphomaniac Vol. II.srt"}},
		{name: "a title that ends in a code after a space", of: film(1962, "Dr. No"), pack: []string{"Dr. No.srt"}, want: []string{"Dr. No.srt"}},
		{name: "a language that covers the wanted one", lang: "nb", pack: []string{"2_Norwegian.srt", "3_Swedish.srt"}, want: []string{"2_Norwegian.srt"}},
		{name: "numbered languages in words", pack: []string{"Subs/2_English.srt", "Subs/3_French.srt", "Subs/4_English (SDH).srt"}, want: []string{"Subs/2_English.srt"}},
		{name: "a folder for each language", pack: []string{"French/Dune.2021.srt", "English/Dune.2021.srt"}, want: []string{"English/Dune.2021.srt"}},
		{name: "the name before its folder", pack: []string{"English/Dune.2021.fr.srt", "French/Dune.2021.en.srt"}, want: []string{"French/Dune.2021.en.srt"}},
		{name: "a title that is a code", of: film(2017, "It"), pack: []string{"it.srt"}, want: []string{"it.srt"}},
		{name: "a title that ends in a code", of: film(1962, "Dr. No"), pack: []string{"dr.no.srt"}, want: []string{"dr.no.srt"}},
		{name: "a capitalised word", pack: []string{"Dune.Part.No.srt"}, want: []string{"Dune.Part.No.srt"}},
		{name: "a word an ISO 639-3 code spells", pack: []string{"Dune.2021.dts.srt"}, want: []string{"Dune.2021.dts.srt"}},

		{name: "the other Chinese script", lang: "zh-Hans", pack: []string{"Dune.2021.cht.srt", "Dune.2021.chs.srt"}, want: []string{"Dune.2021.chs.srt"}},
		{name: "in capitals", lang: "zh-Hans", pack: []string{"Dune.2021.CHT.srt", "Dune.2021.CHS.srt"}, want: []string{"Dune.2021.CHS.srt"}},
		{name: "in two letters", lang: "zh-Hans", pack: []string{"Dune.2021.TC.srt", "Dune.2021.SC.srt"}, want: []string{"Dune.2021.SC.srt"}},
		{name: "a telecine", lang: "zh-Hant", sure: true, pack: []string{"Dune.2021.TC.srt", "Dune.2021.BluRay.srt"}, want: []string{"Dune.2021.TC.srt", "Dune.2021.BluRay.srt"}},
		{name: "in Chinese", lang: "zh-Hant", pack: []string{"简体/Dune.2021.srt", "繁體/Dune.2021.srt"}, want: []string{"繁體/Dune.2021.srt"}},
		{name: "the other Chinese script alone", lang: "zh-Hans", pack: []string{"cht.srt"}},
		{name: "a name stating no script", lang: "zh-Hans", pack: []string{"Dune.2021.zh.srt"}, want: []string{"Dune.2021.zh.srt"}},
		{name: "the other Portuguese", lang: "pt-BR", pack: []string{"Dune.2021.pt-PT.srt", "Dune.2021.pt-BR.srt"}, want: []string{"Dune.2021.pt-BR.srt"}},
		{name: "the other Portuguese in words", lang: "pt-BR", pack: []string{"Portuguese (Portugal)/Dune.srt", "Portuguese (Brazil)/Dune.srt"}, want: []string{"Portuguese (Brazil)/Dune.srt"}},
		{name: "Brazil in words beside the language alone", lang: "pt-BR", pack: []string{"Dune.2021.Brazilian.srt", "Dune.2021.Portuguese.srt"}, want: []string{"Dune.2021.Brazilian.srt"}},
		{name: "the country before the code", lang: "pt-BR", pack: []string{"Dune.Brazilian.por.srt", "Dune.European.por.srt"}, want: []string{"Dune.Brazilian.por.srt"}},
		{name: "a film called Brazil", lang: "pt-PT", of: film(1985, "Brazil"), pack: []string{"Brazil.por.srt"}, want: []string{"Brazil.por.srt"}},
		{name: "Latin America in words", lang: "es-419", pack: []string{"Spanish (Latino).srt", "Spanish.srt"}, want: []string{"Spanish (Latino).srt"}},
		{name: "the script before the code", lang: "zh-Hans", pack: []string{"Simplified.chi.srt", "Traditional.chi.srt"}, want: []string{"Simplified.chi.srt"}},
		{name: "two languages in one file", lang: "zh-Hans", pack: []string{"Dune.2021.简体&英文.srt", "Dune.2021.繁体&英文.srt"}, want: []string{"Dune.2021.简体&英文.srt"}},
		{name: "the script in brackets", lang: "zh-Hant", pack: []string{"[GRP] Dune [CHS].srt", "[GRP] Dune [CHT].srt"}, want: []string{"[GRP] Dune [CHT].srt"}},
		{name: "a wider region than the wanted one", lang: "es-MX", pack: []string{"Dune.2021.es-ES.srt", "Dune.2021.es-419.srt"}, want: []string{"Dune.2021.es-419.srt"}},
		{name: "a region the wanted one covers", lang: "es-419", pack: []string{"Dune.2021.es-ES.srt", "Dune.2021.es-MX.srt"}, want: []string{"Dune.2021.es-MX.srt"}},
		{name: "a language wanted in any region", lang: "fr", pack: []string{"Dune.2021.fr-CA.srt"}, want: []string{"Dune.2021.fr-CA.srt"}},
		{name: "the other Serbian script", lang: "sr-Latn", pack: []string{"Dune.2021.sr-Cyrl.srt", "Dune.2021.sr-Latn.srt"}, want: []string{"Dune.2021.sr-Latn.srt"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.lang == "" {
				c.lang = "en"
			}
			if c.of.titles == nil {
				c.of = dune
			}
			c.of.disc = c.disc
			slices.Sort(c.want)
			orders(c.pack, func(pack []string) {
				tr := trial{r: &run{subject: c.of}, want: &want{variant: language.Standard}, manual: c.manual}
				ch := tr.choose(&provider.Candidate{Lang: tagOf(t, c.lang)}, pack)
				var got []string
				for _, i := range ch.Compare {
					got = append(got, pack[i])
				}
				if ch.Member >= 0 {
					got = append(got, pack[ch.Member])
				}
				slices.Sort(got)
				if !slices.Equal(got, c.want) || tr.sure != c.sure || c.compared && ch.Member >= 0 {
					t.Errorf("of %q takes %q, sure %v; want %q, %v", pack, got, tr.sure, c.want, c.sure)
				}
			})
		})
	}
}

// TestMemberFolders: a folder the bound cuts, or one with bytes that are no
// text, says nothing.
func TestMemberFolders(t *testing.T) {
	c := &provider.Candidate{Lang: tagOf(t, "en")}
	for _, path := range []string{
		"NotFrench/" + strings.Repeat("x", maxFolderBytes-len("French/")-1) + "/a.srt",
		"Ex\xfftras/a.srt",
		`/\//a.srt`,
	} {
		if m := readMember(nil, c, path); m.speaks != speaksNone || m.sideTrack(nil) {
			t.Errorf("%.20q says %+v, want nothing", path, m)
		}
	}
}

// TestNamesReadUpToABound: of an archive with thousands of long names only as many
// releases are read as a whole series has.
func TestNamesReadUpToABound(t *testing.T) {
	t.Parallel()
	const count = 4096
	short, long := make([]string, count), make([]string, count)
	for i := range count {
		short[i] = fmt.Sprintf("Dune.2021.%04d.BluRay-GRP.srt", i)
		long[i] = fmt.Sprintf("Dune.2021.%04d.BluRay-%s.srt", i, strings.Repeat("G", 600))
	}
	read := func(names []string) (n int) {
		tr := &trial{r: &run{subject: subject{kind: media.Movie, titles: []string{"Dune"}}}, want: &want{}}
		tr.choose(&provider.Candidate{}, names)
		for i := range tr.members {
			if tr.members[i].fit != 0 {
				n++
			}
		}
		return n
	}
	if n := read(short); n != count {
		t.Errorf("%d of %d ordinary names were read, want all", n, count)
	}
	if n := read(long); n != maxNames/512 {
		t.Errorf("%d long names were read, want %d", n, maxNames/512)
	}
}
