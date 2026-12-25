package search

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cplieger/bolttable/v2"
	"github.com/cplieger/go/outbound/site"
	"github.com/cplieger/subflux/internal/align"
	"github.com/cplieger/subflux/internal/disk"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/invented"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/library"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/sites"
	"github.com/cplieger/subflux/internal/sitetest"
	"github.com/cplieger/subflux/internal/store"
	"github.com/cplieger/subflux/internal/subsync/ffmpeg"
	"github.com/cplieger/subflux/internal/timing"
	"go.yaml.in/yaml/v4"
)

// house has one film without a subtitle, and two sites.
type house struct {
	*testing.T
	e      *Engine
	store  *store.Store
	lib    *library.Library
	one    *sitetest.Site
	two    *sitetest.Site
	media  string
	data   string
	video  string
	title  store.Title
	langs  string
	timing timing.Config
	least  rank.Fit
	inside []ffmpeg.Stream // beside a picture and English sound
}

const release = "The.Film.1999.1080p.BluRay.x264-GRP"

func newHouse(t *testing.T) *house {
	t.Helper()
	h := &house{T: t, one: &sitetest.Site{}, two: &sitetest.Site{}, media: filepath.Join(t.TempDir(), "films"), data: filepath.Join(t.TempDir(), "subflux.db"), langs: "default: [{tag: fr}]", least: rank.Other}
	h.video = filepath.Join(h.media, "The Film", "The Film.mkv")
	h.must(os.MkdirAll(filepath.Dir(h.video), 0o755))
	h.must(os.WriteFile(h.video, []byte("a video"), 0o644))
	h.title = store.Title{
		Inner: "1", ID: store.MovieID(603), Name: "The Film", Year: 1999, Original: "en", IMDb: "tt0133093", Folder: filepath.Dir(h.video),
		Files: map[string]store.File{"1": {Path: h.video, Release: release, Size: 7}}, Episodes: []store.Listed{{File: "1"}},
	}
	h.start()
	_, err := h.store.Take(t.Context(), store.Reading{Source: "films", Whole: true, Titles: []store.Title{h.title}})
	h.must(err)
	h.title.Source = "films"
	return h
}

func (h *house) must(err error) {
	h.Helper()
	if err != nil {
		h.Fatal(err)
	}
}

// start is a start of the app.
func (h *house) start() {
	h.Helper()
	if h.store != nil {
		h.must(h.store.Close(h.Context()))
	}
	st, err := store.Open(h.Context(), h.data, bolttable.Options{})
	h.must(err)
	h.Cleanup(func() { _ = st.Close(context.Background()) })
	quiet := slog.New(slog.DiscardHandler)
	h.store = st
	d := disk.New(st, func() []string { return []string{h.media} }, quiet)
	h.lib = library.New(st, d, func(context.Context, *os.File) ([]ffmpeg.Stream, error) {
		return append([]ffmpeg.Stream{{Type: "video", FrameRate: 24}, {Type: "audio", Language: "eng", Index: 1}}, h.inside...), nil
	}, quiet)
	h.e = New(st, h.lib, d, align.New(st, d, quiet), nil, quiet)
	h.set()
}

func (h *house) policy() language.Policy {
	h.Helper()
	var n yaml.Node
	h.must(yaml.Unmarshal([]byte(h.langs), &n))
	p, bad := language.ParsePolicy(n.Content[0])
	if len(bad) != 0 {
		h.Fatal(bad)
	}
	return p
}

func (h *house) set() {
	h.Helper()
	p := h.policy()
	h.lib.Set(nil, library.Rules{Languages: p})
	h.e.Set(Settings{
		Languages: p, Least: h.least, Timing: h.timing, Inform: []string{"plex"},
		Sites: &sites.Set{List: []sites.Site{{Adapter: h.one, Entry: invented.Entry("one", "fr", "en", "fr-CA")}, {Adapter: h.two, Entry: invented.Entry("two", "fr", "en")}}},
	})
}

func srt(words string) string { return "1\n00:00:01,000 --> 00:00:02,000\n" + words + "\n\n" }

func sub(lang, name, text string) sitetest.Subtitle {
	tag, _ := language.Parse(lang)
	return sitetest.Subtitle{Lang: tag, Release: name, Title: "The Film", Year: 1999, MatchedBy: rank.ID, MatchedID: 2, Text: text}
}

func (h *house) search() []Outcome {
	h.Helper()
	got, err := h.e.Search(h.Context(), &h.title, h.video, "")
	h.must(err)
	return got
}

// want is one search and what it came to: "saved The Film.fr.srt", or why not.
func (h *house) want(want ...string) {
	h.Helper()
	var got []string
	for _, o := range h.search() {
		if o.Why == "" {
			got = append(got, "saved "+filepath.Base(o.Path))
			continue
		}
		got = append(got, string(o.Why))
	}
	if !slices.Equal(got, want) {
		h.Errorf("%q, want %q", got, want)
	}
}

func (h *house) wantFile(name, words string) {
	h.Helper()
	b, err := os.ReadFile(filepath.Join(filepath.Dir(h.video), name))
	if err != nil || !strings.Contains(string(b), words) {
		h.Errorf("%s holds %q, %v; want %q in it", name, b, err, words)
	}
}

func TestTheBestIsSaved(t *testing.T) {
	h := newHouse(t)
	h.one.Has = []sitetest.Subtitle{sub("fr", "The.Film.1999.WEB-DL-OTHER", srt("loin")), sub("fr", release, srt("juste"))}
	machine := sub("fr", release, srt("machine"))
	machine.MachineTranslated = true
	h.two.Has = []sitetest.Subtitle{machine}
	h.want("saved The Film.fr.srt")
	h.wantFile("The Film.fr.srt", "juste")
	h.want() // nothing is missing any more
	if !slices.Equal(h.one.Fetched, []string{release}) || len(h.two.Fetched) != 0 {
		t.Errorf("fetched %q and %q", h.one.Fetched, h.two.Fetched)
	}
	list, err := h.store.SubtitlesIn(t.Context(), filepath.Dir(h.video))
	h.must(err)
	if len(list) != 1 || list[0].Site != "one" || list[0].Release != release || list[0].Lang != "fr" || list[0].ByHand || list[0].Doubtful {
		t.Errorf("%+v", list)
	}
	if locks, err := h.store.Locks(t.Context()); err != nil || len(locks) != 0 {
		t.Errorf("locked %+v, %v", locks, err)
	}
	if news, err := h.store.News(t.Context()); err != nil || len(news) != 1 || news[0].Who != "plex" {
		t.Errorf("news %+v, %v", news, err)
	}
	q := h.one.Searches[0]
	if q.External.TMDB != 603 || q.External.IMDb != 133093 || q.Video != release || q.Year != 1999 {
		t.Errorf("asked %+v", q)
	}
}

func TestWhatIsNotTakenWithoutAPerson(t *testing.T) {
	for _, c := range []struct {
		name  string
		spoil func(*house, *sitetest.Subtitle)
		want  Why
	}{
		{"another film", func(_ *house, s *sitetest.Subtitle) { s.Title = "Another" }, Nothing},
		{"another year", func(_ *house, s *sitetest.Subtitle) { s.Year = 2012 }, Nothing},
		{"another cut", func(h *house, s *sitetest.Subtitle) {
			f := h.title.Files["1"]
			f.Release = "The.Film.1999.Directors.Cut.1080p.BluRay-GRP"
			h.title.Files["1"], s.Release = f, "The.Film.1999.Extended.1080p.BluRay-GRP"
		}, OtherCut},
		{"from a camera", func(_ *house, s *sitetest.Subtitle) { s.Release = "The.Film.1999.CAM-GRP" }, BeforeRelease},
		{"no year", func(_ *house, s *sitetest.Subtitle) { s.Year, s.MatchedBy = 0, rank.Title }, Unconfirmed},
		{"too far", func(h *house, s *sitetest.Subtitle) {
			h.least, s.Release = rank.SameRelease, "The.Film.1999.WEB-DL-OTHER"
			h.set()
		}, TooFar},
		{"for the deaf", func(_ *house, s *sitetest.Subtitle) { s.Flags.HI = true }, Nothing},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHouse(t)
			s := sub("fr", release, srt("x"))
			c.spoil(h, &s)
			h.one.Has = []sitetest.Subtitle{s}
			h.want(string(c.want))
			if len(h.one.Fetched) != 0 {
				t.Error("it was fetched")
			}
		})
	}
}

func TestTheNextIsTakenWhenOneIsNoGood(t *testing.T) {
	h := newHouse(t)
	h.one.Has = []sitetest.Subtitle{sub("fr", release, "<html>no</html>"), sub("fr", "The.Film.1999.BluRay-B", ""), sub("fr", "The.Film.1999.WEB-DL-C", srt("bon"))}
	h.want("saved The Film.fr.srt")
	h.wantFile("The Film.fr.srt", "bon")
	if len(h.one.Fetched) != 3 {
		t.Errorf("fetched %q", h.one.Fetched)
	}
}

func TestNoMoreThanThreeAtATimeAndNoneTwice(t *testing.T) {
	h := newHouse(t)
	for i := range 5 {
		h.one.Has = append(h.one.Has, sub("fr", fmt.Sprintf("The.Film.1999.BluRay-%d", i), "no"))
	}
	h.want("unreadable")
	h.want("unreadable")
	h.want("all_tried")
	h.want("waiting") // there was nothing that was not tried
	if len(h.one.Fetched) != 5 {
		t.Errorf("fetched %q", h.one.Fetched)
	}
	h.start()
	h.want("waiting")
}

func TestASiteThatHadNothingIsLeftAlone(t *testing.T) {
	h := newHouse(t)
	h.want("nothing_found")
	h.want("waiting")
	if len(h.one.Searches) != 1 {
		t.Errorf("asked %d times", len(h.one.Searches))
	}
	h.one.Has = []sitetest.Subtitle{sub("fr", release, srt("x"))}
	got, err := h.e.Search(t.Context(), &h.title, h.video, "somebody")
	if err != nil || len(got) != 1 || got[0].Why != "" {
		t.Errorf("for a person %+v, %v", got, err)
	}
	if locks, err := h.store.Locks(t.Context()); err != nil || len(locks) != 0 {
		t.Errorf("a search locked %+v, %v", locks, err)
	}
	for n, want := range map[int]int{1: 7, 2: 14, 3: 28, 4: 56, 5: 91, 60: 91} {
		if got := again(n); got != time.Duration(want)*24*time.Hour {
			t.Errorf("after %d times nothing: %v, want %d days", n, got, want)
		}
	}
}

func TestASiteThatFailsSaysNothing(t *testing.T) {
	h := newHouse(t)
	h.one.Fails = provider.Fail(provider.Transient, errtext.Say("down"))
	h.want("sites_failed")
	h.one.Fails = nil
	h.one.Has = []sitetest.Subtitle{sub("fr", release, srt("x"))}
	h.one.Refuses = &provider.Failure{Kind: provider.RateLimited, Paused: &site.Error{Code: site.UsedUp}}
	h.want("site_failed")
	h.one.Refuses = nil
	h.want("saved The Film.fr.srt") // what was never sent was not tried
	h.one.Refuses = provider.Fail(provider.NotFound, errtext.Say("gone"))
}

func TestAKillAfterAFetchPaysOnce(t *testing.T) {
	h := newHouse(t)
	h.one.Has = []sitetest.Subtitle{sub("fr", release, srt("une fois"))}
	// The folder takes no file at the moment of the save, so what was paid for waits.
	at := func(why string) store.Try {
		tries, err := h.store.TriesOf(t.Context(), h.video, h.version())
		h.must(err)
		if len(tries) != 1 || tries[0].Why != why {
			t.Fatalf("%+v, want one %q", tries, why)
		}
		return tries[0]
	}
	h.want("saved The Film.fr.srt")
	done := at("saved")
	// As a kill between the fetch and the save leaves it.
	h.must(os.Remove(filepath.Join(filepath.Dir(h.video), "The Film.fr.srt")))
	done.Why, done.Text = "", []byte(srt("une fois"))
	h.must(h.store.SetTry(t.Context(), &done))
	h.start()
	h.want("saved The Film.fr.srt")
	h.wantFile("The Film.fr.srt", "une fois")
	if len(h.one.Fetched) != 1 {
		t.Errorf("fetched %d times", len(h.one.Fetched))
	}
	if t := at("saved"); t.Text != nil {
		h.Error("its text is still kept")
	}
	// As a kill before the answer leaves it: it counts as used.
	h.must(os.Remove(filepath.Join(filepath.Dir(h.video), "The Film.fr.srt")))
	done.Text = nil
	h.must(h.store.SetTry(t.Context(), &done))
	h.want("all_tried")
}

func (h *house) version() store.Version {
	h.Helper()
	f, v, err := disk.New(h.store, func() []string { return []string{h.media} }, slog.New(slog.DiscardHandler)).Open(h.video)
	h.must(err)
	h.must(f.Close())
	return v
}

// zip is an archive of subtitles, each a name and its words.
func (h *house) zip(files ...[2]string) string {
	h.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, f := range files {
		at, err := w.Create(f[0])
		h.must(err)
		_, err = at.Write([]byte(srt(f[1])))
		h.must(err)
	}
	h.must(w.Close())
	return b.String()
}

func TestTheFileInAnArchive(t *testing.T) {
	h := newHouse(t)
	h.langs = "default: [{tag: fr, variants: [standard, hi]}]"
	h.set()
	files := h.zip([2]string{"The.Film.en.srt", "english"}, [2]string{"The.Film.fr.srt", "simple"}, [2]string{"The.Film.fr.sdh.srt", "sourds"}, [2]string{"read.txt", "x"})
	h.one.Has = []sitetest.Subtitle{sub("fr", release, files)}
	h.want("saved The Film.fr.srt", "nothing_found")
	h.wantFile("The Film.fr.srt", "simple")
}

func TestTheRightFilmOfAnArchive(t *testing.T) {
	c := &provider.Candidate{Flags: language.Flags{}}
	c.Lang, _ = language.Parse("fr")
	w := wantOf(store.Speech{Lang: "fr"})
	for _, x := range []struct {
		names  []string
		want   int
		person int
	}{
		{[]string{"whatever.srt"}, 0, 0},
		{[]string{"Other.Film.fr.srt", "The.Film.fr.srt"}, 1, 1},
		{[]string{"Other.Film.fr.srt", "Another.fr.srt"}, -1, 0},
		{[]string{"The.Film.en.srt", "x.fr.srt"}, 1, 1},
		{nil, -1, -1},
	} {
		titles := []string{"The Film"}
		if got, person := w.member(titles, c, x.names, false), w.member(titles, c, x.names, true); got != x.want || person != x.person {
			t.Errorf("%q: %d and for a person %d, want %d and %d", x.names, got, person, x.want, x.person)
		}
	}
}

func TestAPersonsChoiceReplacesOurs(t *testing.T) {
	h := newHouse(t)
	h.one.Has = []sitetest.Subtitle{sub("fr", release, srt("de la machine")), sub("fr", "The.Film.1999.WEB-DL-OTHER", srt("choisi"))}
	h.want("saved The Film.fr.srt")
	take := func(name string) {
		t.Helper()
		offers, _, err := h.e.Offers(t.Context(), &h.title, h.video, store.Speech{Lang: "fr"}, "ann")
		h.must(err)
		i := slices.IndexFunc(offers, func(o Offer) bool { return o.Release == name })
		_, err = h.e.Take(t.Context(), &h.title, h.video, offers[i].ID, "ann")
		h.must(err)
	}
	take("The.Film.1999.WEB-DL-OTHER")
	h.wantFile("The Film.fr.srt", "choisi")
	list, err := h.store.SubtitlesIn(t.Context(), filepath.Dir(h.video))
	if err != nil || len(list) != 1 || list[0].Release != "The.Film.1999.WEB-DL-OTHER" {
		t.Errorf("%+v, %v", list, err)
	}
	take(release) // now it is locked: what a person chose stays, too
	h.wantFile("The Film.fr.srt", "choisi")
	h.wantFile("The Film.fr.2.srt", "de la machine")
}

func TestASaveThatWaitsIsNotSearchedAgain(t *testing.T) {
	h := newHouse(t)
	h.one.Has = []sitetest.Subtitle{sub("fr", release, srt("x"))}
	p := &store.Plan{Job: store.Save, Path: strings.TrimSuffix(h.video, "mkv") + "fr.srt", Video: h.video, For: h.title.At(h.video), At: time.Now(), Text: []byte("x"), After: &store.Subtitle{Lang: "fr", Video: h.video}}
	h.must(h.store.Begin(t.Context(), p))
	h.want()
	if len(h.one.Searches) != 0 {
		t.Error("a site was asked")
	}
}

func TestLookOnly(t *testing.T) {
	h := newHouse(t)
	h.one.Has = []sitetest.Subtitle{sub("fr", "The.Film.1999.WEB-DL-OTHER", srt("x"))}
	h.e.set.LookOnly = true
	h.want("look_only")
	french := store.Speech{Lang: "fr"}
	if c, known, err := h.store.ChoiceOf(t.Context(), h.video, french); err != nil || !known || !strings.Contains(string(c.Text), "x") || !c.Version.Same(h.version()) || c.Checked {
		t.Errorf("%+v, known %t, %v", c, known, err)
	}
	if _, err := os.Stat(strings.TrimSuffix(h.video, "mkv") + "fr.srt"); err == nil {
		t.Error("it lies beside the video")
	}
	if list, err := h.store.History(t.Context(), h.title.ID, 9); err != nil || len(list) != 1 || list[0].What != "chosen" || list[0].Release != "The.Film.1999.WEB-DL-OTHER" {
		t.Errorf("the history says %+v, %v", list, err)
	}
	h.want("look_only")
	h.e.set.LookOnly = false
	h.two.Has = []sitetest.Subtitle{sub("fr", release, srt("another"))} // which nobody looked at
	h.want("saved The Film.fr.srt")
	h.wantFile("The Film.fr.srt", "x")
	if len(h.one.Fetched) != 1 {
		t.Errorf("fetched %d times, want once for all three", len(h.one.Fetched))
	}
	if _, known, err := h.store.ChoiceOf(t.Context(), h.video, french); known || err != nil {
		t.Errorf("saved, and still a choice: %t, %v", known, err)
	}
}

func TestAPersonChooses(t *testing.T) {
	h := newHouse(t)
	h.one.Has = []sitetest.Subtitle{sub("fr", "The.Film.1999.CAM-X", srt("quand même")), sub("fr-CA", release, srt("canada"))}
	h.two.Fails = &provider.Failure{Kind: provider.RateLimited, Paused: &site.Error{Code: site.Stopped}}
	offers, answers, err := h.e.Offers(t.Context(), &h.title, h.video, store.Speech{Lang: "fr"}, "ann")
	h.must(err)
	if len(offers) != 2 || offers[0].Lang != "fr-CA" || offers[0].Why != "" && offers[0].Why != OtherForm || offers[1].Why != BeforeRelease {
		t.Fatalf("%+v", offers)
	}
	if answers[0].State != Answered || answers[0].Count != 2 || answers[1].State != Refused {
		t.Errorf("%+v", answers)
	}
	cam := offers[1].ID
	if _, err := h.e.Take(t.Context(), &h.title, h.video, cam, "bob"); !errors.Is(err, ErrNoOffer) {
		t.Errorf("somebody else took it: %v", err)
	}
	got, err := h.e.Take(t.Context(), &h.title, h.video, cam, "ann")
	if err != nil || got.Why != "" {
		t.Fatalf("%+v, %v", got, err)
	}
	h.wantFile("The Film.fr.srt", "quand même")
	locks, err := h.store.Locks(t.Context())
	if err != nil || len(locks) != 1 || locks[0].By != "ann" || locks[0].Lang != "fr" {
		t.Errorf("%+v, %v", locks, err)
	}
	h.want() // locked and there
}

func TestAnUpload(t *testing.T) {
	h := newHouse(t)
	h.must(os.WriteFile(filepath.Join(filepath.Dir(h.video), "The Film.fr.srt"), []byte(srt("de quelqu'un")), 0o644))
	got, err := h.e.Upload(t.Context(), &h.title, h.video, store.Speech{Lang: "fr", Kind: "sdh"}, []byte(srt("à moi")), "ann")
	if err != nil || filepath.Base(got.Path) != "The Film.fr.sdh.srt" {
		t.Fatalf("%+v, %v", got, err)
	}
	got, err = h.e.Upload(t.Context(), &h.title, h.video, store.Speech{Lang: "fr"}, []byte(srt("à moi")), "ann")
	if err != nil || filepath.Base(got.Path) != "The Film.fr.2.srt" {
		t.Fatalf("%+v, %v", got, err)
	}
	h.wantFile("The Film.fr.srt", "de quelqu'un")
	if _, err := h.e.Upload(t.Context(), &h.title, h.video, store.Speech{Lang: "fr"}, []byte("no"), "ann"); !errors.Is(err, timing.ErrFormatUnsupported) {
		t.Errorf("%v, want ErrFormatUnsupported", err)
	}
	if _, err := h.e.Upload(t.Context(), &h.title, h.video, store.Speech{Lang: "?"}, []byte(srt("x")), "ann"); !errors.Is(err, ErrLanguage) {
		t.Errorf("%v, want ErrLanguage", err)
	}
}

func TestWhatCannotBeSearched(t *testing.T) {
	h := newHouse(t)
	none := h.title
	none.ID = ""
	if _, err := h.e.Search(t.Context(), &none, h.video, ""); !errors.Is(err, ErrNotReady) {
		t.Errorf("without a number: %v", err)
	}
	out := h.title
	out.LeftOut = true
	if _, err := h.e.Search(t.Context(), &out, h.video, ""); !errors.Is(err, ErrNotReady) {
		t.Errorf("left out: %v", err)
	}
	other := store.Title{ID: store.MovieID(1), Name: "Another", Files: map[string]store.File{"9": {Path: "/x.mkv"}}, Episodes: []store.Listed{{File: "9"}}}
	if _, err := h.e.Search(t.Context(), &other, h.video, ""); !errors.Is(err, ErrNotReady) {
		t.Errorf("a video of another title: %v", err)
	}
	h.must(os.WriteFile(strings.TrimSuffix(h.video, "mkv")+"mp4", []byte("another"), 0o644))
	if _, err := h.e.Search(t.Context(), &h.title, h.video, ""); !errors.Is(err, ErrNotReady) || !strings.Contains(err.Error(), string(library.Shared)) {
		t.Errorf("two with one name: %v", err)
	}
}

// timesOf are when the first and the last line of a file begin.
func (h *house) timesOf(name string) (first, last time.Duration, sum string) {
	h.Helper()
	b, sum, err := h.e.disk.Read(filepath.Join(filepath.Dir(h.video), name))
	h.must(err)
	c, err := timing.ParseCues(b)
	h.must(err)
	list := c.Events()
	return time.Duration(list[0].StartMs) * time.Millisecond, time.Duration(list[len(list)-1].StartMs) * time.Millisecond, sum
}

func TestTimingByHand(t *testing.T) {
	const name = "The Film.fr.srt"
	near := func(a, b time.Duration) bool { return (a - b).Abs() <= 6*time.Millisecond }
	for _, whose := range []string{"ours", "somebody's"} {
		t.Run(whose, func(t *testing.T) {
			h := newHouse(t)
			path := filepath.Join(filepath.Dir(h.video), name)
			text := invented.Lines("ligne", 300, 0)
			if whose == "ours" {
				h.one.Has = []sitetest.Subtitle{sub("fr", release, text)}
				h.want("saved " + name)
			} else {
				h.must(os.WriteFile(path, []byte(text), 0o644))
			}
			first, last, sum := h.timesOf(name)
			if err := h.e.Original(t.Context(), &h.title, h.video, path, sum, "ann"); !errors.Is(err, ErrNoOriginal) {
				t.Errorf("nothing was changed: %v", err)
			}
			if err := h.e.Retime(t.Context(), &h.title, h.video, path, "another", time.Second, 1, "ann"); !errors.Is(err, disk.ErrChanged) {
				t.Errorf("of another content: %v", err)
			}
			h.must(h.e.Retime(t.Context(), &h.title, h.video, path, sum, 1500*time.Millisecond, 1, "ann"))
			_, _, sum = h.timesOf(name)
			h.must(h.e.Retime(t.Context(), &h.title, h.video, path, sum, -200*time.Millisecond, 1.04, "ann"))
			f, l, sum := h.timesOf(name)
			by := func(d time.Duration) time.Duration {
				return time.Duration(float64(d+1500*time.Millisecond)*1.04) - 200*time.Millisecond
			}
			if !near(f, by(first)) || !near(l, by(last)) {
				t.Errorf("begins at %v and %v, want %v and %v", f, l, by(first), by(last))
			}
			list, err := h.store.SubtitlesIn(t.Context(), filepath.Dir(h.video))
			if err != nil || len(list) != 1 || list[0].SHA256 != sum || (whose == "ours") == (list[0].Original != nil) {
				t.Errorf("%+v, %v", list, err)
			}
			if locks, err := h.store.Locks(t.Context()); err != nil || len(locks) != 1 || locks[0].By != "ann" {
				t.Errorf("%+v, %v", locks, err)
			}
			h.must(h.e.Original(t.Context(), &h.title, h.video, path, sum, "ann"))
			if f, l, _ := h.timesOf(name); !near(f, first) || !near(l, last) {
				t.Errorf("back at %v and %v, want %v and %v", f, l, first, last)
			}
		})
	}
}

func TestWhenATriedOneIsOpenAgain(t *testing.T) {
	const hour = time.Hour
	for _, c := range []struct {
		why  string
		text []byte
		age  time.Duration
		want bool
	}{
		{"", []byte("x"), 0, true}, // it came, and was not saved
		{"", nil, hour, false},     // a kill in the middle of the fetch
		{"", nil, 25 * hour, true},
		{"site_failed", nil, hour, false},
		{"site_failed", nil, 25 * hour, true},
		{"not_certain", nil, 25 * hour, false},
		{"not_certain", nil, 31 * 24 * hour, true},
		{"unreadable", nil, 1000 * hour, false},
	} {
		o := &offer{site: &sites.Site{Entry: provider.Entry{ID: "one"}}, key: "k"}
		r := &run{tries: map[string]store.Try{"one\x00k": {At: time.Now().Add(-c.age), Why: c.why, Text: c.text}}}
		if got := r.open(o); got != c.want {
			t.Errorf("%q with %q after %v: open %t, want %t", c.why, c.text, c.age, got, c.want)
		}
	}
}
