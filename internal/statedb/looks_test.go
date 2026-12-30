package statedb

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

func (l library) video(path string) InstanceID {
	l.t.Helper()
	ids := l.texts("select cast(id as text) from videos where path = ?", path)
	if len(ids) != 1 {
		l.t.Fatalf("%d videos at %s", len(ids), path)
	}
	n, err := strconv.ParseUint(ids[0], 10, 64)
	if err != nil {
		l.t.Fatal(err)
	}
	return InstanceID(n)
}

func (l library) locks() []string {
	l.t.Helper()
	return l.texts("select name || ' ' || season || 'x' || episode || ' ' || target from locks order by name, season, episode, target")
}

var (
	english = []EmbeddedTrack{{Codec: "subrip", Tag: tag("en")}}
	stamp   = VideoStamp{Size: 1, MtimeNs: 1}
)

func TestLooks(t *testing.T) {
	l := newLibrary(t, "sonarr")
	l.recount(policyOf(t, "en"))
	l.report("sonarr", series("x", 1), ep("1", 1, a))
	id := l.video(a)
	if _, found, err := l.Embedded(t.Context(), id); found || err != nil {
		t.Errorf("a video nobody has read: %v, %v", found, err)
	}
	want := func(what, want string) {
		t.Helper()
		if got := l.gaps(); !slices.Equal(got, []string{"tvdb-1 en 1: " + want}) {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	want("new", "0 exact, 0 close, 1 lacking, 1 unknown, 0 locked")
	p := VideoProbe{Tracks: english, Stamp: stamp, FPS: 23.976, Length: 44*time.Minute + 5*time.Millisecond}
	if err := l.PutEmbedded(t.Context(), id, p); err != nil {
		t.Fatal(err)
	}
	if got, found, err := l.Embedded(t.Context(), id); !found || err != nil || !reflect.DeepEqual(got, p) {
		t.Errorf("read back %+v, %v, %v; want %+v", got, found, err, p)
	}
	want("a track inside", "1 exact, 0 close, 0 lacking, 0 unknown, 0 locked")
	if err := l.PutEmbedded(t.Context(), id, VideoProbe{Stamp: stamp, Speechless: true}); err != nil {
		t.Fatal(err)
	}
	if got := l.gaps(); len(got) > 0 {
		t.Errorf("nobody speaks in it: %q, want nothing counted", got)
	}
	if err := l.PutEmbedded(t.Context(), id, VideoProbe{}); err != nil {
		t.Fatal(err)
	}
	if err := l.PutExternal(t.Context(), id, nil); err != nil {
		t.Fatal(err)
	}
	want("a failed reading is not known", "0 exact, 0 close, 1 lacking, 1 unknown, 0 locked")
	if err := l.PutExternal(t.Context(), id, []LocalFile{{Name: "a.en.srt", Tag: tag("en")}}); err != nil {
		t.Fatal(err)
	}
	want("a file beside it", "1 exact, 0 close, 0 lacking, 0 unknown, 0 locked")
	if err := l.PutExternal(t.Context(), id, []LocalFile{{Name: "a.en.srt"}, {Name: "a.en.srt"}}); err == nil {
		t.Error("one file twice is stored")
	}
	if err := l.PutExternal(t.Context(), id+99, nil); err == nil {
		t.Error("a look at an unknown video is stored")
	}
}

func TestLocks(t *testing.T) {
	std := language.Standard
	start := func(t *testing.T) (library, InstanceID) {
		l := newLibrary(t, "sonarr", "anime")
		l.recount(policyOf(t, "en"))
		l.report("sonarr", series("x", 1), ep("1", 1, a), ep("2", 2, a))
		id := l.video(a)
		if err := errors.Join(l.PutEmbedded(t.Context(), id, VideoProbe{Stamp: stamp}), l.PutExternal(t.Context(), id, []LocalFile{{Name: "a.en.srt", Tag: tag("en")}})); err != nil {
			t.Fatal(err)
		}
		return l, id
	}
	both := []string{"tvdb-1 1x1 en", "tvdb-1 1x2 en"}
	t.Run("all episodes of a file or none", func(t *testing.T) {
		l, id := start(t)
		if err := l.SetLock(t.Context(), id, tag("en"), std, true); err != nil || !slices.Equal(l.locks(), both) {
			t.Errorf("%v, locks %q, want %q", err, l.locks(), both)
		}
		if err := l.SetLock(t.Context(), id, tag("en"), std, false); err != nil || len(l.locks()) > 0 {
			t.Errorf("ended: %v, locks %q", err, l.locks())
		}
	})
	t.Run("refused where nothing serves it, or nobody wants it", func(t *testing.T) {
		l, id := start(t)
		if err := l.SetLock(t.Context(), id, tag("fr"), std, true); !errors.Is(err, ErrNotLockable) {
			t.Errorf("a language nobody wants: %v", err)
		}
		if err := l.PutExternal(t.Context(), id, nil); err != nil {
			t.Fatal(err)
		}
		if err := l.SetLock(t.Context(), id, tag("en"), std, true); !errors.Is(err, ErrNotLockable) {
			t.Errorf("nothing there: %v", err)
		}
	})
	t.Run("ends when a whole look finds nothing left", func(t *testing.T) {
		l, id := start(t)
		if err := errors.Join(l.SetLock(t.Context(), id, tag("en"), std, true), l.PutExternal(t.Context(), id, nil)); err != nil || len(l.locks()) > 0 {
			t.Errorf("%v, locks %q, want none", err, l.locks())
		}
		if got := l.texts("select e.name || ' ' || e.season || 'x' || e.episode || ' ' || h.target from history h join history_episodes e on e.try = h.id where h.state = 4 order by 1"); !slices.Equal(got, both) {
			t.Errorf("the history says %q, want %q", got, both)
		}
	})
	t.Run("stays while the inside could not be read", func(t *testing.T) {
		l, id := start(t)
		if err := errors.Join(l.SetLock(t.Context(), id, tag("en"), std, true), l.PutEmbedded(t.Context(), id, VideoProbe{}), l.PutExternal(t.Context(), id, nil)); err != nil || !slices.Equal(l.locks(), both) {
			t.Errorf("%v, locks %q, want both", err, l.locks())
		}
	})
	t.Run("stays while another copy has one", func(t *testing.T) {
		l, id := start(t)
		l.report("anime", series("y", 1), ep("9", 1, c))
		other := l.video(c)
		if err := errors.Join(l.PutEmbedded(t.Context(), other, VideoProbe{Stamp: stamp, Tracks: english}), l.PutExternal(t.Context(), other, nil),
			l.SetLock(t.Context(), id, tag("en"), std, true), l.PutExternal(t.Context(), id, nil)); err != nil || !slices.Equal(l.locks(), both[:1]) {
			t.Errorf("%v, locks %q, want the one episode with another copy", err, l.locks())
		}
	})
	t.Run("sleeps while nobody wants the language", func(t *testing.T) {
		l, id := start(t)
		if err := l.SetLock(t.Context(), id, tag("en"), std, true); err != nil {
			t.Fatal(err)
		}
		l.recount(policyOf(t, "fr"))
		if err := l.PutExternal(t.Context(), id, nil); err != nil || !slices.Equal(l.locks(), both) {
			t.Errorf("%v, locks %q, want both", err, l.locks())
		}
	})
}

func TestQueue(t *testing.T) {
	l := newLibrary(t, "sonarr")
	now := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return now }
	<-l.WorkReady()
	l.report("sonarr", series("x", 1), ep("1", 1, a), ep("2", 2, b), ep("3", 3, c))
	select {
	case <-l.WorkReady():
	default:
		t.Error("new files wake nobody")
	}
	ia, ib, ic := l.video(a), l.video(b), l.video(c)
	next := func() (ids []InstanceID, all []Work) {
		t.Helper()
		all, err := l.NextWork(t.Context(), 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range all {
			ids = append(ids, w.Inst)
		}
		return ids, all
	}
	do := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	do(l.EnqueueWork(t.Context(), []InstanceID{ic, 999}, Item))
	do(l.EnqueueWork(t.Context(), []InstanceID{ib}, Import))
	ids, works := next()
	if want := []InstanceID{ic, ib, ia}; !slices.Equal(ids, want) {
		t.Fatalf("in line %v, want the wish, the download, then the scan: %v", ids, want)
	}
	do(l.EnqueueWork(t.Context(), []InstanceID{ic}, Scan))
	do(l.AckWork(t.Context(), works))
	if ids, works = next(); !slices.Equal(ids, []InstanceID{ic}) || works[0].Cause != Item {
		t.Fatalf("after their end %v, want the one wished for again meanwhile", works)
	}
	first, ok, err := l.DeferWork(t.Context(), works[0], now.Add(time.Hour))
	do(err)
	if ids, _ := next(); !ok || !first.Equal(now) || len(ids) > 0 {
		t.Errorf("put off at %v, %v, in line %v; want it out of the line", first, ok, ids)
	}
	start := now
	now = now.Add(2 * time.Hour)
	if first, _, err = l.DeferWork(t.Context(), works[0], now); err != nil || !first.Equal(start) {
		t.Errorf("put off again: first %v, %v; want %v", first, err, start)
	}
	do(l.RepeatWork(t.Context(), works[0], now.Add(time.Hour)))
	if _, ok, err := l.DeferWork(t.Context(), works[0], now); ok || err != nil {
		t.Errorf("an old turn is put off: %v, %v", ok, err)
	}
	now = now.Add(time.Hour)
	if _, works = next(); len(works) != 1 || works[0].Cause != Scan {
		t.Errorf("repeated: %v, want it as a scan", works)
	}
}

func TestNoResultsAndSites(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	series, err := media.ParseRootKey("tvdb-1")
	if err != nil {
		t.Fatal(err)
	}
	movie, err := media.ParseRootKey("tmdb-603")
	if err != nil {
		t.Fatal(err)
	}
	e2, _ := series.At(1, 2)
	m, _ := movie.At(0, 0)
	next := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	rows := []NoResult{{Key: e2, Tag: tag("en"), Provider: "p", Count: 2, Next: next}, {Key: m, Tag: tag("en"), Provider: "p", Count: 1, Next: next}}
	if err := s.PutNoResults(ctx, rows); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		root   media.RootKey
		season uint16
		want   []NoResult
	}{{series, 1, rows[:1]}, {series, 2, nil}, {movie, 0, rows[1:]}} {
		if got, err := s.NoResults(ctx, c.root, c.season); err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s season %d: %+v, %v; want %+v", c.root, c.season, got, err, c.want)
		}
	}
	if err := s.PutNoResults(ctx, []NoResult{{Key: e2, Tag: tag("en"), Provider: "p"}}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.NoResults(ctx, series, 1); len(got) > 0 || err != nil {
		t.Errorf("after a find: %+v, %v", got, err)
	}
	d := CredentialDisable{At: next, Provider: "p", Fingerprint: "f", Reason: "401"}
	if err := s.PutCredentialDisable(ctx, d); err != nil {
		t.Fatal(err)
	}
	if got, found, err := s.CredentialDisable(ctx, "p"); got != d || !found || err != nil {
		t.Errorf("switched off: %+v, %v, %v; want %+v", got, found, err, d)
	}
	if err := s.DeleteCredentialDisable(ctx, "p"); err != nil {
		t.Fatal(err)
	}
	if _, found, err := s.CredentialDisable(ctx, "p"); found || err != nil {
		t.Errorf("switched on again: %v, %v", found, err)
	}
}

// TestHalfALook: a lock does not end when only the inside of a new version of the video
// has been looked at, since what serves it may lie beside it.
func TestHalfALook(t *testing.T) {
	l := writing(t)
	ctx := t.Context()
	id := l.video(a)
	l.must(l.PutEmbedded(ctx, id, VideoProbe{Stamp: stamp, Tracks: english}))
	l.must(l.PutExternal(ctx, id, nil))
	l.must(l.SetLock(ctx, id, tag("en"), language.Standard, true))
	l.must(l.PutEmbedded(ctx, id, VideoProbe{Stamp: VideoStamp{Size: stamp.Size + 1, MtimeNs: stamp.MtimeNs}}))
	if len(l.locks()) != 1 {
		t.Error("the lock ends before anybody looked beside the video")
	}
	l.must(l.PutExternal(ctx, id, []LocalFile{{Name: "a.en.srt", Tag: tag("en")}}))
	if len(l.locks()) != 1 {
		t.Error("the lock ends though a file serves it")
	}
	l.must(l.PutExternal(ctx, id, nil))
	if got := l.locks(); len(got) > 0 {
		t.Errorf("locks %q stay with nothing to protect", got)
	}
}

// inLine are the videos waiting to be searched with their causes, in their order.
func (l library) inLine() []string {
	l.t.Helper()
	works, err := l.NextWork(l.t.Context(), maxWorkLimit)
	l.must(err)
	var out []string
	for _, w := range works {
		out = append(out, l.texts("select path || ' ' || ? from videos where id = ?", int(w.Cause), w.Inst)...)
	}
	return out
}

func (l library) allDone() {
	l.t.Helper()
	works, err := l.NextWork(l.t.Context(), maxWorkLimit)
	l.must(err)
	l.must(l.AckWork(l.t.Context(), works))
}

// TestPlaceInLine: a video that waits keeps its place and its best reason when it is asked
// for again, and a page of the line holds as many as were asked for, 1 to 1,000.
func TestPlaceInLine(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "sonarr")
	var items []mediasource.Item
	for i := range maxWorkLimit + 1 {
		items = append(items, ep(fmt.Sprint(i), i, fmt.Sprintf("/tv/%04d.mkv", i)))
	}
	l.report("sonarr", series("x", 1), items...)
	for limit, want := range map[int]int{-1: 0, 0: 0, 1: 1, 1000: 1000, 1001: 0} {
		if works, err := l.NextWork(ctx, limit); len(works) != want || (err != nil) != (want == 0) {
			t.Errorf("%d asked for: %d, %v; want %d", limit, len(works), err, want)
		}
	}
	l.report("sonarr", series("x", 1), items[:3]...)
	l.allDone()
	ids := []InstanceID{l.video("/tv/0000.mkv"), l.video("/tv/0001.mkv"), l.video("/tv/0002.mkv")}
	for _, id := range ids {
		l.must(l.EnqueueWork(ctx, []InstanceID{id}, Import))
	}
	line := func(what string, want ...string) {
		t.Helper()
		if got := l.inLine(); !slices.Equal(got, want) {
			t.Errorf("%s: in line %q, want %q", what, got, want)
		}
	}
	l.must(l.EnqueueWork(ctx, ids[:1], Scan))
	line("the first again, for less", "/tv/0000.mkv 2", "/tv/0001.mkv 2", "/tv/0002.mkv 2")
	l.must(l.EnqueueWork(ctx, ids[:1], Import))
	line("the first again", "/tv/0000.mkv 2", "/tv/0001.mkv 2", "/tv/0002.mkv 2")
	l.must(l.EnqueueWork(ctx, ids[2:], Item))
	line("a wish for the last", "/tv/0002.mkv 3", "/tv/0000.mkv 2", "/tv/0001.mkv 2")
}

// TestReadOfOneTitle: a title a source says has changed goes to the head of the line with
// its own videos and no others. A read answers which titles of its scope it has not heard
// of yet, of the kinds it is asked for.
func TestReadOfOneTitle(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "sonarr", "anime")
	x, y, z, movie := series("x", 1), series("y", 2), series("z", 3), film("m", 4)
	l.report("sonarr", x, ep("1", 1, a), ep("2", 2, b))
	l.report("sonarr", y, ep("3", 1, c))
	l.report("sonarr", z)
	l.report("sonarr", movie)
	l.report("anime", series("theirs", 5))
	l.allDone()
	<-l.WorkReady()

	unseen := func(what string, r *Read, kinds []media.Kind, want ...mediasource.NativeRef) {
		t.Helper()
		if got, err := r.Unseen(ctx, kinds); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: not heard of %v, %v; want %v", what, got, err, want)
		}
	}
	both := []media.Kind{media.Episode, media.Movie}
	whole, one := l.BeginRead("sonarr", Scope{}), l.BeginRead("sonarr", Scope{Titles: []mediasource.NativeRef{x.Native, y.Native}})
	unseen("at the start", whole, both, x.Native, y.Native, z.Native, movie.Native)
	x.Title = "Another"
	if _, err := one.Report(ctx, &x, []mediasource.Item{ep("1", 1, a), ep("2", 2, b)}); err != nil {
		t.Fatal(err)
	}
	if got := l.inLine(); !slices.Equal(got, []string{a + " 2", b + " 2"}) {
		t.Errorf("in line %q, want the title's own videos as a download", got)
	}
	select {
	case <-l.WorkReady():
	default:
		t.Error("nobody is woken")
	}
	unseen("of two titles", one, both, y.Native)
	unseen("of all", whole, both, y.Native, z.Native, movie.Native)
	unseen("of the series", whole, both[:1], y.Native, z.Native)
	unseen("of the films", whole, both[1:], movie.Native)
	l.must(errors.Join(one.End(ctx, End{}), whole.End(ctx, End{})))
}
