package search

import (
	"testing"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/rank"
)

func FuzzNormalizeTitle_idempotent(f *testing.F) {
	for _, s := range []string{"Breaking Bad", "the.office.us", "Movie-Name_2024", "", "A:B:C", "   spaces   ", "日本語タイトル", "UPPER.case-MiXeD"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		once := normalizeTitle(s)
		if twice := normalizeTitle(once); once != twice {
			t.Fatalf("normalizeTitle(%q) = %q, then %q", s, once, twice)
		}
	})
}

// FuzzFitTitle_direction checks that a title names itself and that a
// disambiguator only the site's title carries never names the root.
func FuzzFitTitle_direction(f *testing.F) {
	f.Add("Breaking Bad", "(2005)")
	f.Add("The Office (US)", "(UK)")
	f.Add("Charmed", "2018")
	f.Add("…", "(us)")
	f.Fuzz(func(t *testing.T, title, group string) {
		if title == "" {
			return
		}
		if got, _ := fitTitles([]string{title}, title, fitTitle); got != fitNamed {
			t.Fatalf("fitTitles(%q, itself) = %d", title, got)
		}
		if got, _ := fitTitles([]string{title}, title+" ("+group+")", fitTitle); got == fitNamed {
			t.Fatalf("fitTitles(%q, %q) names it", title, title+" ("+group+")")
		}
	})
}

// FuzzIdentify_covers checks that an id lookup's Covers decide an
// episode's identity whatever the release name: Covers holding the item
// never contradict it, Covers missing it always do.
func FuzzIdentify_covers(f *testing.F) {
	for _, s := range []string{"Show.S01E02", "[G] Show S2 - 05", "Show.S03.1080p", "", "S01E01E02E03"} {
		f.Add(s, 1, 1)
	}
	f.Fuzz(func(t *testing.T, release string, season, episode int) {
		s := episodes([]string{"Show"}, 0, media.Numbering{Season: 1, Episode: 1})
		item := media.Numbering{Season: season, Episode: episode}
		c := provider.Candidate{Release: release, MatchedBy: rank.ID, Covers: []media.Numbering{item}}
		got, _ := identify(s, &c)
		if hit := season == 1 && episode == 1; (got == identityContradicted) == hit {
			t.Fatalf("identify(%q, Covers %v) = %d", release, item, got)
		}
	})
}
