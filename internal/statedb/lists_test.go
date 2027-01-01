package statedb

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/go/sqlitestore"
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
		{"two that agree, one with an episode of its own order", func(l library) {
			l.report("anime", series("y", 1), ep("9", 1, a), own(t, ep("10", 2, a)))
		}, 2},
		{"another episode, which only the other source's order has", func(l library) { l.report("anime", series("y", 1), own(t, ep("9", 7, a))) }, 2},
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

// own is it as an episode only its source's order has.
func own(t *testing.T, it mediasource.Item) mediasource.Item {
	t.Helper()
	n, ok := media.ByID(media.TVDB, 900_001)
	if !ok {
		t.Fatal("no key for the episode's own id")
	}
	it.SeriesNumbering, it.Numbering = it.Numbering, n
	return it
}

// unplaced says of each entry in the list of those with no place where it is, why, and
// which titles contradict it.
func (l library) unplaced() []string {
	l.t.Helper()
	page, err := l.Unidentified(l.t.Context(), From{}, 50)
	l.must(err)
	var out []string
	for _, u := range page.Rows {
		s := fmt.Sprintf("%s %s %d", u.Root.Native.ID, u.Item.VideoPath, u.Item.Unidentified)
		slices.SortFunc(u.Others, func(a, b Claimant) int { return strings.Compare(a.Title, b.Title) })
		for _, o := range u.Others {
			s += " with " + o.Title
		}
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}

func (l library) conflicts(src string) int {
	l.t.Helper()
	c, err := l.SourceConditions(l.t.Context(), media.SourceID(src))
	l.must(err)
	return c.Conflicts
}

// TestConflictEnds: titles of one source under one number get nothing written and are
// listed with each other's names, until one of them is left. That one has its place back
// at once, with the lock that waits there, before the read that brought it has ended.
func TestConflictEnds(t *testing.T) {
	const upgraded = "/tv/X/better.mkv"
	conflict := fmt.Sprint(mediasource.ReasonConflict)
	one, two, three := series("one", 7), series("two", 7), series("three", 7)
	other := func(r mediasource.Root, tvdb uint64) mediasource.Root { r.External.TVDB = tvdb; return r }
	start := func(t *testing.T) library {
		l := newLibrary(t, "sonarr", "anime")
		l.recount(policyOf(t, "en"))
		l.report("sonarr", one, ep("1", 1, a))
		l.made("tvdb-7", 1, "")
		l.exec("insert into locks values('tvdb-7', 1, 1, 'en', 1, 0, '')")
		l.report("anime", series("same", 7), ep("9", 1, "/anime/9.mkv"))
		if got := l.unplaced(); len(got) > 0 || l.conflicts("sonarr") != 0 {
			t.Fatalf("before the conflict: %q, %d conflicts", got, l.conflicts("sonarr"))
		}
		l.report("sonarr", two, ep("2", 1, b))
		l.report("sonarr", three, ep("3", 1, c))
		return l
	}
	deliver := func(l library, path string) error {
		return l.BeginDeliver(l.t.Context(), path, l.delivery(path, "x.en.srt", 1, key(l.t, "tvdb-7", 1)))
	}
	for _, c := range []struct {
		what        string
		first, last func(l library)
		left        string // the video of the one that is left
	}{
		{"the others get their own number", func(l library) { l.report("sonarr", other(two, 8), ep("2", 1, b)) }, func(l library) { l.report("sonarr", other(three, 9), ep("3", 1, c)) }, a},
		{"the others leave", func(l library) { l.gone(two) }, func(l library) { l.gone(three) }, a},
		{"the one with the lock leaves", func(l library) { l.gone(one) }, func(l library) { l.gone(three) }, b},
	} {
		t.Run(c.what, func(t *testing.T) {
			l := start(t)
			want := []string{
				"one " + a + " " + conflict + " with Series three with Series two",
				"three " + "/tv/X/c.mkv " + conflict + " with Series one with Series two",
				"two " + b + " " + conflict + " with Series one with Series three",
			}
			if got := l.unplaced(); !slices.Equal(got, want) || l.conflicts("sonarr") != 1 || l.conflicts("anime") != 0 {
				t.Errorf("three of them: %q, %d and %d conflicts; want\n%q", got, l.conflicts("sonarr"), l.conflicts("anime"), want)
			}
			read := l.BeginRead("sonarr", Scope{})
			c.first(l)
			if n := l.conflicts("sonarr"); n != 1 || len(l.unplaced()) != 2 {
				t.Errorf("two of them: %d conflicts, %q", n, l.unplaced())
			}
			if err := deliver(l, c.left); !errors.Is(err, ErrKeyHeld) {
				t.Errorf("a save while two have the number: %v, want ErrKeyHeld", err)
			}
			c.last(l)
			if n := l.conflicts("sonarr"); n != 0 || len(l.unplaced()) != 0 {
				t.Errorf("one left: %d conflicts, %q", n, l.unplaced())
			}
			l.must(deliver(l, c.left))
			rows, err := l.Coverage(t.Context(), l.video(c.left), key(t, "tvdb-7", 1))
			if err != nil || len(rows) != 1 || !rows[0].Locked {
				t.Errorf("the one left has %+v, %v; want the lock of its place", rows, err)
			}
			l.want(moved("tvdb-7-1", "tvdb-7 1x1"))
			l.must(read.End(t.Context(), End{}))
		})
	}
	t.Run("the others lose their number", func(t *testing.T) {
		l := start(t)
		l.report("sonarr", series("two", 0), ep("2", 1, b))
		l.report("sonarr", series("three", 0), ep("3", 1, c))
		none := fmt.Sprint(mediasource.ReasonNone)
		if got, want := l.unplaced(), []string{"three " + c + " " + none, "two " + b + " " + none}; !slices.Equal(got, want) || l.conflicts("sonarr") != 0 {
			t.Errorf("listed %q, %d conflicts; want %q", got, l.conflicts("sonarr"), want)
		}
		l.must(deliver(l, a))
	})
	t.Run("another name, and a better file", func(t *testing.T) {
		l := start(t)
		renamed, better := two, ep("3", 1, upgraded)
		renamed.Title, better.Variant = "Another", "f33"
		if told := l.told(func() { l.report("sonarr", renamed, ep("2", 1, b)) }); !slices.Equal(told, []string{"library tvdb-7"}) {
			t.Errorf("told of %q, want the number all of them have", told)
		}
		l.report("sonarr", three, better)
		want := []string{
			"one " + a + " " + conflict + " with Another with Series three",
			"three " + upgraded + " " + conflict + " with Another with Series one",
			"two " + b + " " + conflict + " with Series one with Series three",
		}
		if got := l.unplaced(); !slices.Equal(got, want) {
			t.Errorf("listed\n%q, want\n%q", got, want)
		}
	})
	t.Run("the source is removed", func(t *testing.T) {
		l := start(t)
		l.removed("sonarr")
		if got := l.unplaced(); len(got) > 0 || l.conflicts("sonarr") != 0 {
			t.Errorf("listed %q, %d conflicts", got, l.conflicts("sonarr"))
		}
	})
	t.Run("the one left has no video", func(t *testing.T) {
		l := newLibrary(t, "sonarr")
		l.recount(policyOf(t, "en"))
		l.report("sonarr", one, ep("1", 1, ""))
		l.exec("insert into locks values('tvdb-7', 1, 1, 'en', 1, 0, '')")
		l.report("sonarr", two, ep("2", 1, b))
		l.gone(two)
		rows, err := l.Copies(t.Context(), key(t, "tvdb-7", 1))
		if err != nil || len(rows) != 1 || rows[0].Inst != 0 || rows[0].Item.Native != "1" || len(rows[0].Coverage) != 1 || !rows[0].Coverage[0].Locked || len(l.unplaced()) > 0 {
			t.Errorf("the episode is %+v, %v; want it with its lock and no video", rows, err)
		}
	})
}

// gone ends a read that asked sonarr for root alone and did not find it.
func (l library) gone(root mediasource.Root) {
	l.t.Helper()
	l.must(l.BeginRead("sonarr", Scope{Titles: []mediasource.NativeRef{root.Native}}).End(l.t.Context(), End{Whole: true}))
}

// removed deletes a source as a person does.
func (l library) removed(id string) {
	l.t.Helper()
	was := l.row(id)
	l.change(func(ctx context.Context, tx *sqlitestore.Tx) error {
		return l.DeleteSource(ctx, tx, media.SourceID(id), Seen{Tag: was.Tag})
	})
	l.must(l.Recount(l.t.Context()))
}

// TestReasonThatComesFirst: an entry with two troubles names the one that has to end
// first: a number two titles have, then a place two episodes have.
func TestReasonThatComesFirst(t *testing.T) {
	l := newLibrary(t, "sonarr", "anime")
	l.report("sonarr", series("one", 7), ep("1", 1, a), ep("2", 1, b))
	l.report("anime", series("theirs", 7), ep("9", 4, a))
	want := []string{
		fmt.Sprintf("one %s %d", a, mediasource.ReasonDuplicate), fmt.Sprintf("one %s %d", b, mediasource.ReasonDuplicate),
		fmt.Sprintf("theirs %s %d with Series one", a, mediasource.ReasonSourcesDisagree),
	}
	if got := l.unplaced(); !slices.Equal(got, want) {
		t.Errorf("a place twice and another source: %q, want %q", got, want)
	}
	l.report("sonarr", series("two", 7), ep("3", 2, c))
	for i := range 2 {
		want[i] = fmt.Sprintf("one %s %d with Series two", []string{a, b}[i], mediasource.ReasonConflict)
	}
	want = slices.Insert(want, 3, fmt.Sprintf("two %s %d with Series one", c, mediasource.ReasonConflict))
	if got := l.unplaced(); !slices.Equal(got, want) {
		t.Errorf("and a number twice: %q, want %q", got, want)
	}
}

// TestSharedTitleAfterASourceGoes: a title two sources have shows what the first of them
// says. Without that one it shows the other's name and episodes, and counts those alone.
func TestSharedTitleAfterASourceGoes(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "sonarr", "anime")
	l.recount(policyOf(t, "fr", "en"))
	l.report("sonarr", series("x", 1), ep("1", 1, a), ep("2", 2, b))
	l.report("anime", series("y", 1), ep("9", 1, a), ep("8", 3, c))
	root := key(t, "tvdb-1", 1).Root()
	for _, want := range []struct {
		source, title string
		episodes      []string
	}{
		{"anime", "Series y", []string{"tvdb-1-s01e01 " + a, "tvdb-1-s01e02 " + b, "tvdb-1-s01e03 " + c}},
		{"sonarr", "Series x", []string{"tvdb-1-s01e01 " + a, "tvdb-1-s01e02 " + b}},
	} {
		row, found, err := l.Root(ctx, root)
		if err != nil || !found || string(row.Source) != want.source || row.Root.Title != want.title {
			t.Errorf("the title is %q of %s, %v, %v; want %q of %s", row.Root.Title, row.Source, found, err, want.title, want.source)
		}
		// The languages stand in the order they are wanted in, not in that of their names.
		counts := []CoverageCount{{Target: tag("fr"), Variant: language.Standard}, {Target: tag("en"), Variant: language.Standard}}
		for i := range counts {
			n := len(want.episodes)
			counts[i].Items, counts[i].Missing, counts[i].Unknown = n, n, n
		}
		if !slices.Equal(row.Counts, counts) {
			t.Errorf("counted %+v, want %+v", row.Counts, counts)
		}
		page, err := l.Items(ctx, root, From{}, 10)
		var got []string
		for _, i := range page.Rows {
			got = append(got, i.Key.String()+" "+i.Item.VideoPath)
		}
		if err != nil || !slices.Equal(got, want.episodes) {
			t.Errorf("episodes %q, %v; want %q", got, err, want.episodes)
		}
		if want.source == "anime" {
			l.removed("anime")
		}
	}
	if got := l.texts("select path from videos order by path"); !slices.Equal(got, []string{a, b}) {
		t.Errorf("videos %q, want none of the source that is gone", got)
	}
}

// TestTitlesUnderEveryCatalogue: a series and a film are found under the number of the
// catalogue their title is numbered by, and under none of their others, also after a new
// start; what a source no longer says of them is gone.
func TestTitlesUnderEveryCatalogue(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "sonarr")
	names := map[media.Kind]map[media.Scheme]string{
		media.Episode: {media.TVDB: "tvdb-%d", media.TMDB: "tmdbtv-%d", media.IMDb: "imdbtv-tt%07d"},
		media.Movie:   {media.TVDB: "tvdbmovie-%d", media.TMDB: "tmdb-%d", media.IMDb: "tt%07d"},
	}
	find := func(k media.Key, inst InstanceID) (mediasource.Item, mediasource.Root, bool) {
		t.Helper()
		it, root, found, err := l.Item(ctx, inst, k)
		l.must(err)
		return it, root, found
	}
	type told struct {
		root mediasource.Root
		item mediasource.Item
	}
	all := map[string]told{}
	for kind := range names {
		for scheme := range names[kind] {
			n := uint64(kind)*100 + uint64(scheme)*10
			id := fmt.Sprintf("%d-%d", kind, scheme)
			r := mediasource.Root{Native: mediasource.NativeRef{ID: mediasource.NativeID(id), Kind: kind}, Title: id, Scheme: scheme, External: media.ExternalIDs{TVDB: n + 1, TMDB: n + 2, IMDb: n + 3}, Language: tag("ja")}
			it := mediasource.Item{Native: mediasource.NativeID(id), Variant: "f", Title: id, VideoPath: "/m/" + id + ".mkv", ReleaseName: "r"}
			if kind == media.Episode {
				r.Order = mediasource.Order{ID: "dvd", Label: "DVD", Catalogue: "dvd"}
				it.AirDate, it.Absolute = "2020-01-02", 4
				it.Numbering = media.Numbering{Scheme: scheme, Season: 2, Episode: 3}
				it.SeriesNumbering = media.Numbering{Scheme: scheme, Season: 1, Episode: 9}
			}
			l.report("sonarr", r, it)
			all[id] = told{r, it}
		}
	}
	l = l.reopened()
	for id, want := range all {
		inst := l.video(want.item.VideoPath)
		for scheme, name := range names[want.root.Native.Kind] {
			number, _ := want.root.External.Of(scheme)
			title, err := media.ParseRootKey(fmt.Sprintf(name, number))
			if err != nil {
				t.Fatal(err)
			}
			k, _ := title.At(2, 3)
			it, root, found := find(k, inst)
			if scheme != want.root.Scheme {
				if found {
					t.Errorf("%s is found as %s", id, k)
				}
				continue
			}
			if !found || !reflect.DeepEqual(it, want.item) || !reflect.DeepEqual(root, want.root) {
				t.Errorf("%s reads %v\n%+v\n%+v, want\n%+v\n%+v", k, found, it, root, want.item, want.root)
			}
			if _, _, found := find(k, inst+99); found {
				t.Errorf("%s is found in a video nobody has", k)
			}
			want.root.Order, want.root.Language, want.item.AirDate, want.item.Absolute = mediasource.Order{}, language.Tag{}, "", 0
			l.report("sonarr", want.root, want.item)
			if it, root, _ := find(k, inst); !reflect.DeepEqual(it, want.item) || !reflect.DeepEqual(root, want.root) {
				t.Errorf("%s with less said of it reads\n%+v\n%+v, want\n%+v\n%+v", k, it, root, want.item, want.root)
			}
		}
	}
}
