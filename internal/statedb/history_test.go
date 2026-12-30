package statedb

import (
	"slices"
	"testing"

	"github.com/cplieger/subflux/internal/media"
)

// tries are the numbers of scope's tries, the newest first.
func (l library) tries(scope HistoryScope) []int {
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
		if got := l.tries(HistoryScope{}); !slices.Equal(got, []int{2, 1}) {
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
		{"a retime", func() { l.must(l.EndRetime(ctx, id, "mine.srt", true)) }, []string{"library tvdb-1", "written " + a + " tvdb-1"}},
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
