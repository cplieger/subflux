package statedb

import (
	"slices"
	"testing"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// TestRootFilter: five titles in English and French. Heist lacks both, Amélie
// French, Dark one of two episodes in both, Zorro nothing.
func TestRootFilter(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "sonarr", "radarr")
	l.recount(policyOf(t, "en", "fr"))
	heist := series("1", 1)
	heist.Title, heist.AltTitles = "La casa de papel", []string{"Money Heist"}
	l.report("sonarr", heist, ep("1", 1, "/tv/heist.mkv"))
	dark := series("2", 2)
	dark.Title = "Dark"
	l.report("sonarr", dark, ep("2", 1, "/tv/dark1.mkv"), ep("3", 2, "/tv/dark2.mkv"))
	movie := func(native, title string, tmdb uint64) {
		f := film(native, tmdb)
		f.Title = title
		l.report("radarr", f, mediasource.Item{Native: mediasource.NativeID(native), Variant: "f", VideoPath: "/m/" + native + ".mkv", Title: title})
	}
	movie("4", "Amélie", 4)
	movie("5", "Zorro", 5)
	for title, day := range map[string]string{"La casa de papel": "2017-05-02", "Dark": "2017-12-01"} {
		l.exec("update entries set aired = ? where title = (select id from titles where title = ?)", day, title)
	}
	l.exec("update titles set year = case title when 'Amélie' then 2001 else 2019 end where kind = 2")
	has := func(path string, langs ...string) {
		var files []LocalFile
		for _, lang := range langs {
			files = append(files, LocalFile{Name: "x." + lang + ".srt", Tag: tag(lang)})
		}
		l.must(l.PutExternal(ctx, l.video(path), files))
	}
	has("/tv/dark1.mkv", "en", "fr")
	has("/m/4.mkv", "en")
	has("/m/5.mkv", "en", "fr")
	l.must(l.SetLock(ctx, l.video("/m/5.mkv"), tag("en"), language.Standard, true))

	for what, c := range map[string]struct {
		f    RootFilter
		want []string
	}{
		"all, by title without accents":        {RootFilter{}, []string{"Amélie", "Dark", "La casa de papel", "Zorro"}},
		"a part of the title":                  {RootFilter{Find: []string{"casa"}}, []string{"La casa de papel"}},
		"another title":                        {RootFilter{Find: []string{"he", "money"}}, []string{"La casa de papel"}},
		"without the accent":                   {RootFilter{Find: []string{"amelie"}}, []string{"Amélie"}},
		"with a sign SQL reads as any":         {RootFilter{Find: []string{"%"}}, nil},
		"nothing of it":                        {RootFilter{Find: []string{"casa", "xyz"}}, nil},
		"films":                                {RootFilter{Kind: media.Movie}, []string{"Amélie", "Zorro"}},
		"films without French":                 {RootFilter{Kind: media.Movie, Standing: StandsMissing, Target: tag("fr")}, []string{"Amélie"}},
		"films without English":                {RootFilter{Kind: media.Movie, Standing: StandsMissing, Target: tag("en")}, nil},
		"what lacks anything":                  {RootFilter{Standing: StandsMissing}, []string{"Amélie", "Dark", "La casa de papel"}},
		"what a person locked":                 {RootFilter{Standing: StandsLocked}, []string{"Zorro"}},
		"what has only a close language":       {RootFilter{Standing: StandsSubstitute}, nil},
		"those that lack most first":           {RootFilter{By: ByMissing, Down: true}, []string{"Dark", "La casa de papel", "Amélie", "Zorro"}},
		"from the end of the alphabet":         {RootFilter{Down: true}, []string{"Zorro", "La casa de papel", "Dark", "Amélie"}},
		"the newest first":                     {RootFilter{By: ByFirstShown, Down: true}, []string{"Zorro", "Dark", "La casa de papel", "Amélie"}},
		"the oldest first":                     {RootFilter{By: ByFirstShown}, []string{"Amélie", "La casa de papel", "Dark", "Zorro"}},
		"those of the series that lack French": {RootFilter{Kind: media.Episode, Standing: StandsMissing, Target: tag("fr"), By: ByMissing, Down: true}, []string{"Dark", "La casa de papel"}},
	} {
		t.Run(what, func(t *testing.T) {
			var got []string
			for _, r := range everyPage(t, func(from From) (Page[RootRow], error) { return l.Roots(ctx, c.f, from, 1) }) {
				got = append(got, r.Root.Title)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("%q, want %q", got, c.want)
			}
		})
	}

	t.Run("the counts leave out their own choice", func(t *testing.T) {
		got, err := l.CountRoots(ctx, RootFilter{Kind: media.Movie, Standing: StandsMissing})
		if want := (RootCounts{Series: 2, Movies: 1, Missing: 1, Locked: 1, Subtitles: 1}); err != nil || got != want {
			t.Errorf("%+v, %v; want %+v", got, err, want)
		}
	})
}
