package statedb

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

func want(tags ...string) []language.Wanted {
	out := []language.Wanted{}
	for _, t := range tags {
		out = append(out, language.Wanted{Tag: tag(t), Variants: []language.Variant{language.Standard}, HICounts: true})
	}
	return out
}

// wanted are the languages root's first episode wants, and those its counts name.
func (l library) wanted(root media.RootKey, k media.Key) (episode, counted []string) {
	l.t.Helper()
	rows, err := l.Copies(l.t.Context(), k)
	l.must(err)
	if len(rows) == 0 {
		return nil, nil
	}
	for _, c := range rows[0].Coverage {
		episode = append(episode, c.Target.String())
	}
	row, _, err := l.Root(l.t.Context(), root)
	l.must(err)
	for _, c := range row.Counts {
		counted = append(counted, c.Target.String())
	}
	return episode, counted
}

// TestTitleLanguages: what a person wants for one title counts there in place of the
// rules, for a search, the counts and a lock, and nowhere else.
func TestTitleLanguages(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "sonarr")
	l.recount(policyOf(t, "en"))
	l.report("sonarr", series("x", 1), ep("1", 1, a))
	l.report("sonarr", series("y", 2), ep("2", 1, b))
	kids, other := key(t, "tvdb-1", 1), key(t, "tvdb-2", 1)
	for _, c := range []struct {
		name string
		own  []language.Wanted
		want []string
	}{
		{"its own", want("fr", "de"), []string{"fr", "de"}},
		{"none at all", want(), nil},
		{"the rules again", nil, []string{"en"}},
	} {
		work, err := l.NextWork(ctx, 100)
		l.must(errors.Join(err, l.AckWork(ctx, work), l.SetTitleLanguages(ctx, kids.Root(), c.own)))
		if episode, counted := l.wanted(kids.Root(), kids); !slices.Equal(episode, c.want) || !slices.Equal(counted, c.want) {
			t.Errorf("%s: the episode wants %q and the counts name %q, want %q", c.name, episode, counted, c.want)
		}
		if row, _, err := l.Root(ctx, kids.Root()); err != nil || !reflect.DeepEqual(row.Own, c.own) {
			t.Errorf("%s: the title's own are %+v, %v; want %+v", c.name, row.Own, err, c.own)
		}
		if episode, _ := l.wanted(other.Root(), other); !slices.Equal(episode, []string{"en"}) {
			t.Errorf("%s: another title wants %q", c.name, episode)
		}
		if work, err := l.NextWork(ctx, 100); err != nil || len(work) != 1 || work[0].Inst != l.video(a) || work[0].Cause != Scan {
			t.Errorf("%s: to be searched are %+v, %v; want its one video", c.name, work, err)
		}
	}
	l.must(l.SetTitleLanguages(ctx, kids.Root(), want("fr")))
	l.must(l.PutExternal(ctx, l.video(a), []LocalFile{{Name: "x.fr.srt", Tag: tag("fr")}}))
	if err := l.SetLock(ctx, l.video(a), tag("en"), language.Standard, true); !errors.Is(err, ErrNotLockable) {
		t.Errorf("a lock on a language the title does not want: %v", err)
	}
	l.must(l.SetLock(ctx, l.video(a), tag("fr"), language.Standard, true))
	if err := l.SetTitleLanguages(ctx, key(t, "tvdb-9", 1).Root(), want("fr")); !errors.Is(err, ErrNoTitle) {
		t.Errorf("a title nobody lists: %v, want ErrNoTitle", err)
	}
}

// TestTitleLanguagesFollow: the choice stays while no source lists the title, follows
// its number, and stays also for another source that has the old one.
func TestTitleLanguagesFollow(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "sonarr", "anime")
	l.recount(policyOf(t, "en"))
	l.report("sonarr", series("x", 1), ep("1", 1, a))
	l.report("anime", series("z", 1), ep("9", 1, b))
	l.must(l.SetTitleLanguages(ctx, key(t, "tvdb-1", 1).Root(), want("fr")))
	l.report("sonarr", series("x", 7), ep("1", 1, a))
	for _, name := range []string{"tvdb-7", "tvdb-1"} {
		if episode, _ := l.wanted(key(t, name, 1).Root(), key(t, name, 1)); !slices.Equal(episode, []string{"fr"}) {
			t.Errorf("%s wants %q after one source has another number for it, want its own", name, episode)
		}
	}
	l.report("anime", series("z", 8), ep("9", 1, b))
	if n := l.texts("select name from title_languages order by name"); !slices.Equal(n, []string{"tvdb-7", "tvdb-8"}) {
		t.Errorf("kept for %q, want the two numbers of today", n)
	}
	l.exec("delete from titles where native = 'x'")
	l.report("sonarr", series("x", 7), ep("1", 1, a))
	if episode, _ := l.wanted(key(t, "tvdb-7", 1).Root(), key(t, "tvdb-7", 1)); !slices.Equal(episode, []string{"fr"}) {
		t.Errorf("back in its source it wants %q, want its own", episode)
	}
}

// TestTagLanguages: a tag of a title in any of its sources brings the languages of its
// rule, from the next report on that names it, and what a person wants for the title
// goes before it.
func TestTagLanguages(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "sonarr", "anime")
	rules := language.Settings{Default: want("en"), Tagged: []language.TagRule{{Label: "kids", Targets: want("fr")}}}
	l.recount(language.NewPolicy(&rules))
	x, k := series("x", 1), key(t, "tvdb-1", 1)
	check := func(step string, labels []string, want ...string) {
		t.Helper()
		episode, counted := l.wanted(k.Root(), k)
		if !slices.Equal(episode, want) || !slices.Equal(counted, want) {
			t.Errorf("%s: the episode wants %q and the counts name %q, want %q", step, episode, counted, want)
		}
		if row, _, err := l.Root(ctx, k.Root()); err != nil || !slices.Equal(row.Labels, labels) {
			t.Errorf("%s: labels %q, %v; want %q", step, row.Labels, err, labels)
		}
	}
	l.report("sonarr", x, ep("1", 1, a))
	check("no tag", nil, "en")
	x.Labels = []string{"4k", "kids"}
	l.report("sonarr", x, ep("1", 1, a))
	check("tagged", x.Labels, "fr")
	l.must(l.SetTitleLanguages(ctx, k.Root(), want("de")))
	check("its own first", x.Labels, "de")
	l.must(l.SetTitleLanguages(ctx, k.Root(), nil))

	x.Labels = nil
	l.report("sonarr", x, ep("1", 1, a))
	check("the tag taken away", nil, "en")
	y := series("y", 1)
	l.report("anime", y, ep("9", 1, b))
	work, err := l.NextWork(ctx, 100)
	l.must(errors.Join(err, l.AckWork(ctx, work)))
	y.Labels = []string{"kids"}
	if _, err := l.Store.report(ctx, "anime", 0, &y, []mediasource.Item{ep("9", 1, b)}, Import, nil); err != nil {
		t.Fatal(err)
	}
	if work, err := l.NextWork(ctx, 100); err != nil || len(work) != 2 {
		t.Errorf("to be searched after a new tag are %+v, %v; want the copy of each source", work, err)
	}
	check("tagged in another source", y.Labels, "fr")

	x.Labels, x.Outcome = []string{"kids", "new"}, mediasource.Outcome{Preserved: true}
	l.report("sonarr", x, ep("1", 1, a))
	check("tagged while its order cannot be read", x.Labels, "fr")
}

// TestTitleLanguagesOfANewInstall: behind the address stands a new install, whose number
// for one film is another film. What was chosen for the first waits for it.
func TestTitleLanguagesOfANewInstall(t *testing.T) {
	l := newLibrary(t, "radarr")
	l.recount(policyOf(t, "en"))
	first := mediasource.Item{Native: "1", Variant: "f1", VideoPath: "/m/a.mkv"}
	l.report("radarr", film("1", 603), first)
	l.must(l.SetTitleLanguages(t.Context(), key(t, "tmdb-603", 0).Root(), want("fr")))
	l.report("radarr", film("1", 700), mediasource.Item{Native: "1", Variant: "f1", VideoPath: "/m/z.mkv"})
	l.report("radarr", film("2", 603), first)
	for name, want := range map[string]string{"tmdb-603": "fr", "tmdb-700": "en"} {
		k := key(t, name, 0)
		if episode, _ := l.wanted(k.Root(), k); !slices.Equal(episode, []string{want}) {
			t.Errorf("%s wants %q, want %s", name, episode, want)
		}
	}
}

// TestTitleLanguagesMeetOlderOnes: a title whose number is corrected keeps its languages
// where a title that is long gone had left some, but not where another one stands.
func TestTitleLanguagesMeetOlderOnes(t *testing.T) {
	ctx := t.Context()
	for _, c := range []struct {
		name string
		gone bool
		want string
	}{{"nobody goes by that number", true, "fr"}, {"another source has the title", false, "de"}} {
		l := newLibrary(t, "sonarr", "anime")
		l.recount(policyOf(t, "en"))
		l.report("anime", series("z", 2), ep("9", 1, b))
		l.must(l.SetTitleLanguages(ctx, key(t, "tvdb-2", 1).Root(), want("de")))
		if c.gone {
			l.exec("delete from titles where native = 'z'")
		}
		l.report("sonarr", series("x", 1), ep("1", 1, a))
		l.must(l.SetTitleLanguages(ctx, key(t, "tvdb-1", 1).Root(), want("fr")))
		l.report("sonarr", series("x", 2), ep("1", 1, a))
		if episode, _ := l.wanted(key(t, "tvdb-2", 1).Root(), key(t, "tvdb-2", 1)); !slices.Equal(episode, []string{c.want}) {
			t.Errorf("%s: it wants %q, want %s", c.name, episode, c.want)
		}
	}
}
