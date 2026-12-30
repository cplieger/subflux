package statedb

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

func TestLists(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "sonarr", "anime", "radarr")
	l.recount(policyOf(t, "en"))
	x := series("x", 1)
	x.Year, x.Language, x.Link, x.AltTitles = 2020, tag("en"), "http://sonarr/x", []string{"Ex"}
	x.Order = mediasource.Order{ID: "dvd", Label: "DVD", Catalogue: "dvd"}
	one := ep("1", 1, a)
	one.OriginalLang, one.AudioLangs, one.Tags, one.Absolute, one.SchemeEpisodeID, one.AirDate = tag("ja"), []language.Tag{tag("ja"), tag("en")}, []mediasource.TagRef{"7"}, 3, 901, "2020-01-02"
	one.SeriesNumbering.Episode = 9
	l.report("sonarr", x, one, ep("2", 2, ""))
	other := ep("9", 1, c)
	other.Variant = "f10"
	l.report("anime", series("y", 1), ep("9", 1, a), other, ep("11", 2, b))
	l.report("radarr", film("1", 603), mediasource.Item{Native: "1", Variant: "f", VideoPath: "/m/a.mkv", Title: "Film"})
	l.must(errors.Join(l.PutEmbedded(ctx, l.video(a), VideoProbe{Stamp: stamp, Tracks: english}), l.PutExternal(ctx, l.video(a), nil)))
	l.must(l.NoteRefusal(ctx, l.video(b), tag("en"), language.Standard, "no_candidate"))
	l.must(l.RecordAttempts(ctx, []Download{{Target: tag("en"), Items: []media.Key{key(t, "tvdb-1", 1)}}}))

	var names []string
	for _, r := range everyPage(t, func(from From) (Page[RootRow], error) { return l.Roots(ctx, RootFilter{}, from, 1) }) {
		names = append(names, r.Key.String())
	}
	if !slices.Equal(names, []string{"tmdb-603", "tvdb-1"}) {
		t.Errorf("titles %q", names)
	}
	root := key(t, "tvdb-1", 1).Root()
	row, found, err := l.Root(ctx, root)
	if err != nil || !found || row.Source != "anime" || !row.HasHistory || !reflect.DeepEqual(row.Counts, []CoverageCount{{Target: tag("en"), Variant: language.Standard, Items: 3, Exact: 1, Missing: 2, Unknown: 2}}) {
		t.Errorf("the series: %+v, %v, %v", row, found, err)
	}

	itemsPage, err := l.Items(ctx, root, From{}, 10)
	items := itemsPage.Rows
	l.must(err)
	var got []string
	for _, i := range items {
		got = append(got, fmt.Sprintf("%s %s %d %q", i.Key, i.Item.VideoPath, i.Coverage[0].Coverage, i.Coverage[0].LastRefusal))
	}
	want := []string{
		fmt.Sprintf("tvdb-1-s01e01 %s %d %q", a, Exact, ""), fmt.Sprintf("tvdb-1-s01e01 %s %d %q", c, Missing, ""), fmt.Sprintf("tvdb-1-s01e02 %s %d %q", b, Missing, "no_candidate"),
	}
	if !slices.Equal(got, want) {
		t.Errorf("episodes\n%q, want each file once and none without one\n%q", got, want)
	}
	if got := everyPage(t, func(from From) (Page[ItemRow], error) { return l.Items(ctx, root, from, 1) }); !reflect.DeepEqual(got, items) {
		t.Errorf("one at a time: %+v, want %+v", got, items)
	}

	// What one source says comes back as it was said.
	alone := newLibrary(t, "sonarr")
	alone.recount(policyOf(t, "en"))
	alone.report("sonarr", x, one)
	it, r, found, err := alone.Item(ctx, alone.video(a), key(t, "tvdb-1", 1))
	if err != nil || !found || !reflect.DeepEqual(it, one) || !reflect.DeepEqual(r, x) {
		t.Errorf("read back\n%+v\n%+v, %v, %v; want\n%+v\n%+v", it, r, found, err, one, x)
	}
	i, found, err := l.Instance(ctx, l.video(a))
	if err != nil || !found || i.VideoPath != a || i.ReleaseName != "a.mkv" || i.Source != "anime" || !slices.Equal(i.Items, []media.Key{key(t, "tvdb-1", 1)}) {
		t.Errorf("the file: %+v, %v, %v", i, found, err)
	}
	l.exec("update sources set read_whole = 1")
	targets, err := l.RootTargets(ctx, root)
	if err != nil || !reflect.DeepEqual(targets, []RootTarget{
		{Source: "anime", Root: mediasource.NativeRef{ID: "y", Kind: media.Episode}, VideoPaths: []string{a, b, c}},
		{Source: "sonarr", Root: mediasource.NativeRef{ID: "x", Kind: media.Episode}, VideoPaths: []string{a}},
	}) {
		t.Errorf("who has it: %+v, %v", targets, err)
	}
}

func TestUnidentified(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "sonarr", "anime")
	l.report("sonarr", series("ok", 5), ep("5", 1, "/tv/ok.mkv"))
	l.report("anime", series("same", 5), ep("5", 1, "/tv/ok.mkv"))
	l.report("sonarr", series("none", 0), ep("1", 1, a))
	odd := ep("2", 0, b)
	odd.Numbering, odd.Unplaced, odd.SeriesNumbering, odd.Unidentified = media.Numbering{}, true, media.Numbering{}, mediasource.ReasonNoNumber
	l.report("sonarr", series("odd", 6), odd)
	l.report("sonarr", series("one", 7), ep("3", 1, "/tv/one.mkv"))
	l.report("sonarr", series("two", 7), ep("4", 1, "/tv/two.mkv"))
	l.report("sonarr", series("twice", 8), ep("6", 1, "/tv/6.mkv"), ep("7", 1, "/tv/7.mkv"))
	l.report("sonarr", series("mine", 9), ep("8", 1, "/tv/8.mkv"))
	l.report("anime", series("theirs", 9), ep("8", 2, "/tv/8.mkv"))
	var got []string
	for _, u := range everyPage(t, func(from From) (Page[UnidentifiedRow], error) { return l.Unidentified(ctx, from, 2) }) {
		s := fmt.Sprintf("%s %s %d", u.Root.Native.ID, u.Item.Native, u.Item.Unidentified)
		for _, o := range u.Others {
			s += " with " + string(o.Native)
		}
		got = append(got, s)
	}
	want := []string{
		fmt.Sprintf("none 1 %d", mediasource.ReasonNone), fmt.Sprintf("odd 2 %d", mediasource.ReasonNoNumber),
		fmt.Sprintf("one 3 %d with two", mediasource.ReasonConflict), fmt.Sprintf("two 4 %d with one", mediasource.ReasonConflict),
		fmt.Sprintf("twice 6 %d", mediasource.ReasonDuplicate), fmt.Sprintf("twice 7 %d", mediasource.ReasonDuplicate),
		fmt.Sprintf("mine 8 %d with theirs", mediasource.ReasonSourcesDisagree), fmt.Sprintf("theirs 8 %d with mine", mediasource.ReasonSourcesDisagree),
	}
	if !slices.Equal(got, want) {
		t.Errorf("not placed\n%q, want\n%q", got, want)
	}
}

// TestDoubt: a video the sources disagree on names no episode, so nobody looks for a
// subtitle it could not get; one a source has lost the number of keeps the other's.
func TestDoubt(t *testing.T) {
	x := series("x", 1)
	for _, c := range []struct {
		name  string
		after func(l library)
		want  int
	}{
		{"one source", func(library) {}, 1},
		{"two that agree", func(l library) { l.report("anime", series("y", 1), ep("9", 1, a)) }, 1},
		{"two episodes at one place", func(l library) { l.report("sonarr", x, ep("1", 1, a), ep("2", 1, b)) }, 0},
		{"two titles with one number", func(l library) { l.report("sonarr", series("y", 1), ep("9", 9, c)) }, 0},
		{"two sources that disagree", func(l library) { l.report("anime", series("y", 1), ep("9", 7, a)) }, 0},
		{"the other source without a number", func(l library) { l.report("anime", series("y", 0), ep("9", 1, a)) }, 1},
		{"the other source without a place", func(l library) {
			lost := ep("9", 1, a)
			lost.Numbering, lost.Unidentified = media.Numbering{}, mediasource.ReasonOrderUnknown
			l.report("anime", series("y", 1), lost)
		}, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := writing(t)
			c.after(l)
			in, found, err := l.Instance(t.Context(), l.video(a))
			if err != nil || !found || len(in.Items) != c.want {
				t.Errorf("%+v, %v, %v; want %d episodes", in, found, err, c.want)
			}
			if err := l.BeginDeliver(t.Context(), a, l.delivery(a, "a.en.srt", 1, key(t, "tvdb-1", 1))); (err == nil) != (c.want > 0) {
				t.Errorf("a save: %v", err)
			}
		})
	}
}
