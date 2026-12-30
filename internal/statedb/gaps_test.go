package statedb

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/language/languagetest"
	"github.com/cplieger/subflux/internal/mediasource"
)

func tag(s string) language.Tag {
	t, ok := language.Parse(s)
	if !ok {
		panic(s)
	}
	return t
}

// policyOf wants langs for every video.
func policyOf(t *testing.T, langs ...string) language.Policy {
	t.Helper()
	return languagetest.Policy(t, langs...)
}

// looked stores what is inside and beside the video at path.
func (l library) looked(path string, tracks []EmbeddedTrack, beside ...string) {
	l.t.Helper()
	b, err := json.Marshal(tracks)
	if err != nil {
		l.t.Fatal(err)
	}
	l.exec("insert into looks(video, folder_at, probed_at, tracks) select id, 1, 1, ? from videos where path = ?", string(b), path)
	for _, lang := range beside {
		l.exec("insert into beside(video, name, language, flags, size, modified) select id, ?, ?, 0, 0, 0 from videos where path = ?", "x."+lang+".srt", lang, path)
	}
}

func (l library) gaps() []string {
	l.t.Helper()
	return l.texts("select name || ' ' || target || ' ' || counted || ': ' || exact || ' exact, ' || close || ' close, ' || lacking || ' lacking, ' || unknown || ' unknown, ' || locked || ' locked' from missing order by name, target, variant")
}

// rulesOf puts rules in force and leaves the sources as they are.
func (l library) rulesOf(policy language.Policy, ignored ...string) {
	l.t.Helper()
	r := l.newRules(policy, ignored)
	if err := l.save(l.t.Context(), "rules", r.put); err != nil {
		l.t.Fatal(err)
	}
	l.rules.Store(r)
}

func (l library) recount(policy language.Policy, ignored ...string) {
	l.t.Helper()
	l.rulesOf(policy, ignored...)
	if err := l.Recount(l.t.Context()); err != nil {
		l.t.Fatal(err)
	}
}

func TestGaps(t *testing.T) {
	x := series("x", 1)
	l := newLibrary(t, "sonarr", "anime")
	l.report("sonarr", x, ep("1", 1, a), ep("2", 2, b), ep("3", 3, c), ep("4", 4, ""))
	l.report("anime", series("y", 1), ep("9", 1, a))
	l.looked(a, []EmbeddedTrack{{Codec: "subrip", Tag: tag("en")}})
	l.looked(b, []EmbeddedTrack{{Codec: "hdmv_pgs_subtitle", Tag: tag("en")}}, "fr")
	l.exec("insert into locks values('tvdb-1', 1, 2, 'en', ?, 0, '')", int(language.Standard))
	want := func(what string, want ...string) {
		t.Helper()
		if got := l.gaps(); !slices.Equal(got, want) {
			t.Errorf("%s:\n%q, want\n%q", what, got, want)
		}
	}
	want("no rules yet")
	l.recount(policyOf(t, "en"))
	want("a file of two sources counts once, one nobody has looked at is not known", "tvdb-1 en 3: 2 exact, 0 close, 1 lacking, 1 unknown, 1 locked")
	l.recount(policyOf(t, "en"), "hdmv_pgs_subtitle")
	want("pictures ignored", "tvdb-1 en 3: 1 exact, 0 close, 2 lacking, 1 unknown, 1 locked")
	l.recount(policyOf(t, "en", "fr"), "hdmv_pgs_subtitle")
	want("another language wanted", "tvdb-1 en 3: 1 exact, 0 close, 2 lacking, 1 unknown, 1 locked", "tvdb-1 fr 3: 1 exact, 0 close, 2 lacking, 1 unknown, 0 locked")
	l.report("sonarr", series("x", 2), ep("1", 1, a), ep("2", 2, b), ep("3", 3, c))
	want("a number corrected counts both",
		"tvdb-1 en 1: 1 exact, 0 close, 0 lacking, 0 unknown, 0 locked", "tvdb-1 fr 1: 0 exact, 0 close, 1 lacking, 0 unknown, 0 locked",
		"tvdb-2 en 3: 1 exact, 0 close, 2 lacking, 1 unknown, 1 locked", "tvdb-2 fr 3: 1 exact, 0 close, 2 lacking, 1 unknown, 0 locked")
	if err := l.read(Scope{Titles: []mediasource.NativeRef{x.Native}}, End{Whole: true}); err != nil {
		t.Fatal(err)
	}
	want("a title gone", "tvdb-1 en 1: 1 exact, 0 close, 0 lacking, 0 unknown, 0 locked", "tvdb-1 fr 1: 0 exact, 0 close, 1 lacking, 0 unknown, 0 locked")
}

// TestStoredLanguages: a language another name of which is stored counts as itself, and one
// that says nothing or that nobody knows counts as none.
func TestStoredLanguages(t *testing.T) {
	const d = "/tv/X/d.mkv"
	l := newLibrary(t, "sonarr")
	l.recount(policyOf(t, "en"))
	l.report("sonarr", series("x", 1), ep("1", 1, a), ep("2", 2, b), ep("3", 3, c), ep("4", 4, d))
	for path, lang := range map[string]string{a: "en", b: "eng", c: "", d: "no language"} {
		l.looked(path, nil, lang)
	}
	l.exec("update rules set counted = 0")
	l.must(l.Recount(t.Context()))
	if got := l.gaps(); !slices.Equal(got, []string{"tvdb-1 en 4: 2 exact, 0 close, 2 lacking, 0 unknown, 0 locked"}) {
		t.Errorf("counted %q, want two files with English", got)
	}
}

// TestSameRulesAgain: the rules in force put in force again, as each start does, write no
// row and tell nobody.
func TestSameRulesAgain(t *testing.T) {
	ctx := t.Context()
	l := writing(t)
	in := Activation{Languages: policyOf(t, "en"), IgnoredCodecs: []string{"vobsub", "pgs"}}
	l.must(l.Activate(ctx, in))
	before := l.all()
	l = l.reopened()
	in.IgnoredCodecs = []string{"pgs", "vobsub", "pgs"}
	if told := l.told(func() { l.must(l.Activate(ctx, in)) }); len(told) > 0 {
		t.Errorf("told of %q", told)
	}
	l.same("the same rules", before)
}
