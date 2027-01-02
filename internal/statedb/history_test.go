package statedb

import (
	"slices"
	"testing"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// tries are the numbers of scope's tries, the newest first.
func (l library) tries(scope HistoryFilter) []int {
	l.t.Helper()
	page, err := l.History(l.t.Context(), scope, From{}, 100)
	l.must(err)
	var out []int
	for _, d := range page.Rows {
		out = append(out, d.Attempt)
	}
	return out
}

func (l library) tried(n int, keys ...media.Key) {
	l.t.Helper()
	l.must(l.RecordAttempts(l.t.Context(), []Download{{Target: tag("en"), Items: keys, Attempt: n}}))
}

// TestHistoryOfNeighbours: a title and an episode have the tries made for them, and none
// of those whose number begins with theirs.
func TestHistoryOfNeighbours(t *testing.T) {
	l := newLibrary(t, "sonarr")
	for i, n := range []uint64{1, 12, 120} {
		s := string(rune('p' + i))
		l.report("sonarr", series(s, n), ep(s+"1", 1, "/tv/"+s+"1.mkv"), ep(s+"2", 12, "/tv/"+s+"2.mkv"), ep(s+"3", 120, "/tv/"+s+"3.mkv"))
	}
	l.tried(1, key(t, "tvdb-12", 12))
	l.tried(2, key(t, "tvdb-120", 120))
	for _, c := range []struct {
		title    string
		episodes map[int][]int
		all      []int
	}{
		{"tvdb-1", map[int][]int{1: nil, 12: nil, 120: nil}, nil},
		{"tvdb-12", map[int][]int{1: nil, 12: {1}, 120: nil}, []int{1}},
		{"tvdb-120", map[int][]int{1: nil, 12: nil, 120: {2}}, []int{2}},
	} {
		root := key(t, c.title, 1).Root()
		if got := l.tries(RootHistory(root)); !slices.Equal(got, c.all) {
			t.Errorf("%s has the tries %v, want %v", c.title, got, c.all)
		}
		if row, _, err := l.Root(t.Context(), root); err != nil || row.HasHistory != (c.all != nil) {
			t.Errorf("%s says it has a history: %v, %v", c.title, row.HasHistory, err)
		}
		page, err := l.Items(t.Context(), root, From{}, 10)
		if err != nil || len(page.Rows) != 3 {
			t.Fatalf("%s: %d episodes, %v", c.title, len(page.Rows), err)
		}
		for _, row := range page.Rows {
			_, e := row.Key.Place()
			if got := l.tries(ItemHistory(row.Key)); !slices.Equal(got, c.episodes[e]) || row.HasHistory != (len(got) > 0) {
				t.Errorf("%s has the tries %v and says %v, want %v", row.Key, got, row.HasHistory, c.episodes[e])
			}
		}
	}
}

// TestTryForTwoEpisodes: a try for two episodes is one line wherever it is read. It goes
// along with the one that is numbered anew and stays with the other, also where they are
// of two titles, and both titles' pages hear of it.
func TestTryForTwoEpisodes(t *testing.T) {
	l := newLibrary(t, "sonarr")
	x, y := series("x", 1), series("y", 2)
	l.report("sonarr", x, ep("1", 1, a), ep("2", 2, b))
	l.report("sonarr", y, ep("9", 1, c))
	l.tried(1, key(t, "tvdb-1", 1), key(t, "tvdb-1", 2))
	told := l.told(func() { l.tried(2, key(t, "tvdb-1", 2), key(t, "tvdb-2", 1)) })
	if want := []string{"history tvdb-1", "history tvdb-2"}; !slices.Equal(told, want) {
		t.Errorf("told of %q, want %q", told, want)
	}
	want := func(what string, episodes map[media.Key][]int, titles map[string][]int) {
		t.Helper()
		for k, want := range episodes {
			if got := l.tries(ItemHistory(k)); !slices.Equal(got, want) {
				t.Errorf("%s: %s has %v, want %v", what, k, got, want)
			}
		}
		for name, want := range titles {
			if got := l.tries(RootHistory(key(t, name, 1).Root())); !slices.Equal(got, want) {
				t.Errorf("%s: %s has %v, want %v", what, name, got, want)
			}
		}
		if got := l.tries(HistoryFilter{}); !slices.Equal(got, []int{2, 1}) {
			t.Errorf("%s: all are %v, want each once", what, got)
		}
	}
	l.report("sonarr", x, ep("1", 1, a), ep("2", 5, b))
	want("an episode numbered anew", map[media.Key][]int{key(t, "tvdb-1", 1): {1}, key(t, "tvdb-1", 2): nil, key(t, "tvdb-1", 5): {2, 1}, key(t, "tvdb-2", 1): {2}},
		map[string][]int{"tvdb-1": {2, 1}, "tvdb-2": {2}})
	x.External.TVDB = 11
	l.report("sonarr", x, ep("1", 1, a), ep("2", 5, b))
	want("the first title corrected", map[media.Key][]int{key(t, "tvdb-11", 1): {1}, key(t, "tvdb-11", 5): {2, 1}, key(t, "tvdb-2", 1): {2}},
		map[string][]int{"tvdb-1": nil, "tvdb-11": {2, 1}, "tvdb-2": {2}})
	y.External.TVDB = 12
	l.report("sonarr", y, ep("9", 1, c))
	want("the second title corrected", map[media.Key][]int{key(t, "tvdb-12", 1): {2}, key(t, "tvdb-11", 5): {2, 1}},
		map[string][]int{"tvdb-2": nil, "tvdb-11": {2, 1}, "tvdb-12": {2}})
}

// TestWhoIsTold: a page that shows a title hears of what is seen in its videos, of its
// locks, its subtitles and its name, and no page of another title does.
func TestWhoIsTold(t *testing.T) {
	ctx := t.Context()
	l := writing(t)
	x := series("x", 1)
	l.report("anime", series("other", 9), ep("7", 1, c))
	id, mine := l.video(a), cues(t, "mine")
	for _, c := range []struct {
		what string
		do   func()
		want []string
	}{
		{"what is inside a video", func() { l.must(l.PutEmbedded(ctx, id, VideoProbe{Stamp: stamp, Tracks: english})) }, []string{"library tvdb-1"}},
		{"what is beside it", func() { l.must(l.PutExternal(ctx, id, []LocalFile{{Name: "mine.srt", Tag: tag("en")}})) }, []string{"library tvdb-1"}},
		{"a lock", func() { l.must(l.SetLock(ctx, id, tag("en"), 1, true)) }, []string{"library tvdb-1"}},
		{"the end of a lock", func() { l.must(l.SetLock(ctx, id, tag("en"), 1, false)) }, []string{"library tvdb-1"}},
		{"a write that begins", func() { l.must(l.BeginRetime(ctx, a, timed(id, "mine.srt"), &mine)) }, nil},
		{"a retime", func() { l.must(l.EndRetime(ctx, id, "mine.srt", true)) }, []string{"history tvdb-1", "library tvdb-1", "written " + a + " tvdb-1"}},
		{"another name", func() { x.Title = "Another"; l.report("sonarr", x, ep("1", 1, a), ep("2", 2, b)) }, []string{"library tvdb-1"}},
	} {
		if got := l.told(c.do); !slices.Equal(got, c.want) {
			t.Errorf("%s: told of %q, want %q", c.what, got, c.want)
		}
	}
	var roots []media.RootKey
	var videos []string
	stop := l.OnWritten(func(r []media.RootKey, v []string) { roots, videos = append(roots, r...), append(videos, v...) })
	l.must(l.BeginDelete(ctx, a, id, "mine.srt", [32]byte{7}))
	l.must(l.EndDelete(ctx, id, "mine.srt", true))
	stop()
	if !slices.Equal(roots, []media.RootKey{key(t, "tvdb-1", 1).Root()}) || !slices.Equal(videos, []string{a}) {
		t.Errorf("a removal is told of %v at %q, want the series and its video", roots, videos)
	}
}

// TestHistoryFilter: each condition narrows the tries, and a title is found by any of
// its names, without its accents.
func TestHistoryFilter(t *testing.T) {
	l := newLibrary(t, "sonarr", "radarr")
	heist := series("1", 1)
	heist.Title, heist.AltTitles = "La casa de papel", []string{"Money Heist"}
	l.report("sonarr", heist, ep("1", 1, "/tv/heist.mkv"))
	amelie := film("4", 4)
	amelie.Title = "Amélie"
	l.report("radarr", amelie, mediasource.Item{Native: "4", Variant: "f", VideoPath: "/m/4.mkv", Title: "Amélie"})
	movie, err := media.ParseKey("tmdb-4")
	l.must(err)
	episode := key(t, "tvdb-1", 1)
	try := func(n int, k media.Key, site, release, lang string, delivered bool) {
		l.must(l.RecordAttempts(t.Context(), []Download{{
			Items: []media.Key{k}, Attempt: n, Target: tag(lang), Provenance: Provenance{Provider: site, Release: release},
		}}))
		if delivered {
			l.exec("update history set state = ? where id = (select max(id) from history)", stateDelivered)
		}
	}
	try(1, episode, "gestdown", "Money.Heist.S01E01.WEB", "en", false)
	try(2, episode, "opensubtitles", "Money.Heist.S01E01.WEB", "fr", true)
	try(3, movie, "opensubtitles", "Amelie.2001.BluRay", "fr", false)
	try(4, key(t, "tvdb-9", 1), "gestdown", "Gone.S01E01", "en", true)

	fr := tag("fr")
	for what, c := range map[string]struct {
		f    HistoryFilter
		want []int
	}{
		"all":                                        {HistoryFilter{}, []int{4, 3, 2, 1}},
		"a word of another title":                    {HistoryFilter{Find: []string{"money", "he"}}, []int{2, 1}},
		"a word without its accent":                  {HistoryFilter{Find: []string{"amelie"}}, []int{3}},
		"a part of the release":                      {HistoryFilter{Find: []string{"bluray"}}, []int{3}},
		"a title no source lists":                    {HistoryFilter{Find: []string{"gone.s01"}}, []int{4}},
		"a sign SQL reads as any":                    {HistoryFilter{Find: []string{"%"}}, nil},
		"a word of the title and one of the release": {HistoryFilter{Find: []string{"amelie", "bluray"}}, []int{3}},
		"films":                          {HistoryFilter{Kind: media.Movie}, []int{3}},
		"episodes":                       {HistoryFilter{Kind: media.Episode}, []int{4, 2, 1}},
		"a language":                     {HistoryFilter{Target: fr}, []int{3, 2}},
		"a site":                         {HistoryFilter{Site: "gestdown"}, []int{4, 1}},
		"the first season":               {HistoryFilter{Season: new(1)}, []int{4, 2, 1}},
		"a season without tries":         {func() HistoryFilter { f := RootHistory(episode.Root()); f.Season = new(2); return f }(), nil},
		"what was saved":                 {HistoryFilter{Results: []TryResult{TryDelivered}}, []int{4, 2}},
		"what was added":                 {HistoryFilter{Results: []TryResult{tryAdded, TryRetimed}}, []int{4, 2}},
		"what was refused of one site":   {HistoryFilter{Results: []TryResult{TryRefused}, Site: "opensubtitles"}, []int{3}},
		"French of one title":            {func() HistoryFilter { f := RootHistory(episode.Root()); f.Target = fr; return f }(), []int{2}},
		"a word, a kind and a language":  {HistoryFilter{Find: []string{"heist"}, Kind: media.Episode, Target: tag("en")}, []int{1}},
		"a word of a title and no match": {HistoryFilter{Find: []string{"heist"}, Kind: media.Movie}, nil},
	} {
		if got := l.tries(c.f); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", what, got, c.want)
		}
	}
}

// TestHistoryOfItsOwnOrder: what was tried for an episode only its source's order has is
// found under the season the source shows, in all titles and in its own.
func TestHistoryOfItsOwnOrder(t *testing.T) {
	l := writing(t)
	first, second := own(t, ep("5", 9, "/tv/5.mkv")), ep("6", 1, "/tv/6.mkv")
	second.Numbering.Season, second.SeriesNumbering.Season = 2, 2
	x := series("x", 1)
	l.report("sonarr", x, first, second)
	root := key(t, "tvdb-1", 1).Root()
	for i, it := range []mediasource.Item{first, second} {
		k, ok := root.At(it.Numbering.Season, it.Numbering.Episode)
		if !ok {
			t.Fatalf("no key for %+v", it.Numbering)
		}
		l.tried(i+1, k)
	}
	for season, want := range map[int][]int{1: {1}, 2: {2}, 3: nil} {
		one := RootHistory(root)
		one.Season = new(season)
		if got, of := l.tries(HistoryFilter{Season: new(season)}), l.tries(one); !slices.Equal(got, want) || !slices.Equal(of, want) {
			t.Errorf("season %d: %v, of the title %v, want %v", season, got, of, want)
		}
	}
}
