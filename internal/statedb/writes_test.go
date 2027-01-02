package statedb

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/timing"
)

func cues(t *testing.T, line string) timing.Cues {
	t.Helper()
	c, err := timing.ParseCues([]byte("1\n00:00:01,000 --> 00:00:02,000\n" + line + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func key(t *testing.T, name string, e int) media.Key {
	t.Helper()
	r, err := media.ParseRootKey(name)
	if err != nil {
		t.Fatal(err)
	}
	k, ok := r.At(1, e)
	if !ok {
		t.Fatalf("no episode %d of %s", e, name)
	}
	return k
}

func (l library) delivery(path, name string, sum byte, keys ...media.Key) PendingDeliver {
	inst := l.video(path)
	return PendingDeliver{
		Baseline: cues(l.t, "Hi"),
		Attempts: []Download{{At: time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC), Target: tag("en"), Variant: language.Standard, Items: keys, Inst: inst, Delivered: true, Candidate: [32]byte{sum}, Provenance: Provenance{Provider: "p", Release: "r", MatchedBy: 1}}},
		Record: FileRecord{
			Inst: inst, Name: name, Tag: tag("en"), Timing: timing.Shift{Ms: 250}, Identity: Identity{Size: 5, MtimeNs: 7, SHA256: [32]byte{sum}},
			Provenance: &Provenance{Provider: "p", Release: "r", MatchedBy: 1},
		},
	}
}

func (l library) must(err error) {
	l.t.Helper()
	if err != nil {
		l.t.Fatal(err)
	}
}

// writing is a library with one series whose first episode lies at a.
func writing(t *testing.T) library {
	l := newLibrary(t, "sonarr", "anime")
	l.recount(policyOf(t, "en"))
	l.report("sonarr", series("x", 1), ep("1", 1, a), ep("2", 2, b))
	return l
}

func TestDeliver(t *testing.T) {
	l := writing(t)
	ctx := t.Context()
	id, e1 := l.video(a), key(t, "tvdb-1", 1)
	l.must(l.PutExternal(ctx, id, []LocalFile{{Name: "theirs.fr.srt", Tag: tag("fr")}}))
	l.must(l.PutEmbedded(ctx, id, VideoProbe{Stamp: stamp}))
	l.must(l.NoteRefusal(ctx, id, tag("en"), language.Standard, "different_cut"))
	d := l.delivery(a, "a.en.srt", 1, e1)
	d.Record.Locked, d.Record.Rejudged, d.Record.VideoSize = true, instant(5), 8
	d.Attempts = append(d.Attempts, Download{At: d.Attempts[0].At, Target: tag("en"), Items: []media.Key{e1}, Inst: id, Refusal: "different_cut", VideoSize: 9})
	l.must(l.BeginDeliver(ctx, a, d))
	if got, found, err := l.PendingDeliverOf(ctx, id, "a.en.srt"); !found || err != nil || !reflect.DeepEqual(got, d) {
		t.Errorf("the unfinished write reads\n%+v, %v, %v; want\n%+v", got, found, err, d)
	}
	if files, err := l.Files(ctx, id); len(files) > 0 || err != nil {
		t.Errorf("before its end: %+v, %v; want nothing of ours", files, err)
	}
	if err := l.BeginDeliver(ctx, a, d); err == nil {
		t.Error("a second write of the same file is stored")
	}
	l.must(l.EndDeliver(ctx, id, "a.en.srt", true))
	l.must(l.EndDeliver(ctx, id, "a.en.srt", true))
	want := d.Record
	want.Generation = 1
	if files, err := l.Files(ctx, id); err != nil || !reflect.DeepEqual(files, []FileRecord{want}) {
		t.Errorf("ours:\n%+v, %v; want\n%+v", files, err, want)
	}
	if c, found, err := l.Baseline(ctx, id, "a.en.srt"); !found || err != nil || !reflect.DeepEqual(c, d.Baseline) {
		t.Errorf("the text before our timing: %v, %v", found, err)
	}
	if got := l.locks(); !slices.Equal(got, []string{"tvdb-1 1x1 en"}) {
		t.Errorf("locks %q", got)
	}
	if got := l.texts("select refusal from refusals"); len(got) > 0 {
		t.Errorf("the old reason stays: %q", got)
	}
	if got := l.gaps(); !slices.Equal(got, []string{"tvdb-1 en 2: 1 exact, 0 close, 1 lacking, 1 unknown, 1 locked"}) {
		t.Errorf("gaps %q", got)
	}
	logPage, err := l.History(ctx, ItemHistory(e1), From{}, 10)
	log := logPage.Rows
	d.Attempts[0].Title, d.Attempts[0].ID = "Series x", 1
	if err != nil || len(log) != 2 || !reflect.DeepEqual(log[1], d.Attempts[0]) || log[0].Refusal != "different_cut" {
		t.Errorf("history %+v, %v; want both tries once, the newest first", log, err)
	}
	// A better one of another name takes its place, and what somebody else had.
	d2 := l.delivery(a, "a.en.2.srt", 2, e1)
	d2.Removes = []Removal{{Name: "a.en.srt"}, {Name: "theirs.fr.srt"}, {Name: "a.en.2.srt"}}
	l.must(l.BeginDeliver(ctx, a, d2))
	l.must(l.EndDeliver(ctx, id, "a.en.2.srt", true))
	if got := l.texts("select name from subtitles union all select name from beside union all select name from originals"); !slices.Equal(got, []string{"a.en.2.srt", "a.en.2.srt"}) {
		t.Errorf("left: %q, want the new one and its text", got)
	}
}

func TestDeliverNotLanded(t *testing.T) {
	l := writing(t)
	id := l.video(a)
	l.must(l.BeginDeliver(t.Context(), a, l.delivery(a, "a.en.srt", 1, key(t, "tvdb-1", 1))))
	l.must(l.EndDeliver(t.Context(), id, "a.en.srt", false))
	logPage, err := l.History(t.Context(), RootHistory(key(t, "tvdb-1", 1).Root()), From{}, 10)
	log := logPage.Rows
	if err != nil || len(log) != 1 || log[0].Delivered || log[0].Refusal != "write_failed" {
		t.Errorf("history %+v, %v; want one try that could not be written", log, err)
	}
	if ws, err := l.PendingWrites(t.Context()); len(ws) > 0 || err != nil {
		t.Errorf("unfinished %+v, %v", ws, err)
	}
}

func TestDeliverRefused(t *testing.T) {
	e1 := func(t *testing.T) media.Key { return key(t, "tvdb-1", 1) }
	for _, c := range []struct {
		name  string
		after func(l library)
		path  string
		keys  func(t *testing.T) media.Key
		want  error // nil: any
	}{
		{"at another path", func(library) {}, c, e1, ErrVideoMoved},
		{"an episode the file does not hold", func(library) {}, a, func(t *testing.T) media.Key { return key(t, "tvdb-1", 2) }, nil},
		{"the number lost", func(l library) { l.report("sonarr", series("x", 0), ep("1", 1, a), ep("2", 2, b)) }, a, e1, ErrKeyHeld},
		{"the number lost with a better file", func(l library) {
			better := ep("1", 1, c)
			better.Variant = "f99"
			l.report("sonarr", series("x", 0), better, ep("2", 2, b))
		}, a, e1, nil},
		{"another title with the number", func(l library) { l.report("sonarr", series("y", 1), ep("9", 9, c)) }, a, e1, ErrKeyHeld},
		{"another source with another episode", func(l library) { l.report("anime", series("y", 1), ep("9", 7, a)) }, a, e1, ErrKeyHeld},
		{"two files at one episode", func(l library) { l.report("sonarr", series("x", 1), ep("1", 1, a), ep("2", 1, b)) }, a, e1, ErrKeyHeld},
		{"renumbered while the order cannot be read", func(l library) {
			p := series("x", 1)
			p.Outcome = mediasource.Outcome{Preserved: true}
			l.report("sonarr", p, ep("1", 7, a))
		}, a, e1, ErrRootPreserved},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := writing(t)
			d := l.delivery(a, "a.en.srt", 1, c.keys(t))
			c.after(l)
			err := l.BeginDeliver(t.Context(), c.path, d)
			if err == nil || c.want != nil && !errors.Is(err, c.want) {
				t.Errorf("%v, want %v", err, c.want)
			}
			if ws, err := l.PendingWrites(t.Context()); len(ws) > 0 || err != nil {
				t.Errorf("a refused write is stored: %+v, %v", ws, err)
			}
		})
	}
	t.Run("two sources with the same episode are none of it", func(t *testing.T) {
		l := writing(t)
		l.report("anime", series("y", 1), ep("9", 1, a))
		l.must(l.BeginDeliver(t.Context(), a, l.delivery(a, "a.en.srt", 1, e1(t))))
	})
}

func TestRetimeAndDelete(t *testing.T) {
	l := writing(t)
	ctx := t.Context()
	id := l.video(a)
	l.must(l.PutExternal(ctx, id, []LocalFile{{Name: "mine.en.srt", Tag: tag("en")}}))
	rec := FileRecord{Inst: id, Name: "mine.en.srt", Tag: tag("en"), Timing: timing.Shift{Ms: 500}, Identity: Identity{Size: 5, MtimeNs: 8, SHA256: [32]byte{3}}}
	if err := l.BeginRetime(ctx, a, rec, nil); err == nil {
		t.Error("a file that is not ours is timed as if it were")
	}
	old := cues(t, "theirs")
	l.must(l.BeginRetime(ctx, a, rec, &old))
	l.must(l.EndRetime(ctx, id, rec.Name, true))
	if c, found, err := l.Baseline(ctx, id, rec.Name); !found || err != nil || !reflect.DeepEqual(c, old) {
		t.Errorf("a person's text before our timing: %v, %v", found, err)
	}
	if got := l.locks(); !slices.Equal(got, []string{"tvdb-1 1x1 en"}) {
		t.Errorf("locks %q, want the person's file locked", got)
	}
	first, err := l.Files(ctx, id)
	l.must(err)
	rec.Timing = timing.Shift{Ms: 900}
	l.must(l.BeginRetime(ctx, a, rec, nil))
	l.must(l.EndRetime(ctx, id, rec.Name, false))
	l.must(l.BeginRetime(ctx, a, rec, nil))
	l.must(l.EndRetime(ctx, id, rec.Name, true))
	files, err := l.Files(ctx, id)
	if err != nil || len(files) != 1 || files[0].Generation <= first[0].Generation || files[0].Timing != (timing.Shift{Ms: 900}) {
		t.Errorf("ours %+v, %v; want a later turn than %d at 900 ms", files, err, first[0].Generation)
	}
	if c, _, err := l.Baseline(ctx, id, rec.Name); err != nil || !reflect.DeepEqual(c, old) {
		t.Errorf("the text before the first timing is gone: %v", err)
	}
	l.must(l.PutEmbedded(ctx, id, VideoProbe{Stamp: stamp}))
	l.must(l.PutExternal(ctx, id, nil))
	l.must(l.BeginDelete(ctx, a, id, rec.Name, [32]byte{3}))
	if err := l.EndRetime(ctx, id, rec.Name, true); err == nil {
		t.Error("a removal is ended as a retime")
	}
	l.must(l.EndDelete(ctx, id, rec.Name, true))
	if left := l.texts("select name from subtitles union all select target from locks"); len(left) > 0 {
		t.Errorf("left: %q", left)
	}
}

// TestWriteThroughAReport: a report waits for a write at work, and takes one that
// waits for its folder along, with the episode it is for.
func TestWriteThroughAReport(t *testing.T) {
	l := writing(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return now }
	d := l.delivery(a, "a.en.srt", 1, key(t, "tvdb-1", 1))
	d.Record.Locked = true
	id := d.Record.Inst
	l.must(l.BeginDeliver(ctx, a, d))
	x := series("x", 1)
	moved := []mediasource.Item{ep("1", 2, c), ep("2", 1, b)}
	if _, err := l.Store.report(ctx, "sonarr", 0, &x, moved, 0, nil); !errors.Is(err, ErrWriting) {
		t.Fatalf("a report during the write: %v, want ErrWriting", err)
	}
	now = now.Add(time.Hour)
	l.report("sonarr", x, moved...)
	ws, err := l.PendingWrites(ctx)
	if err != nil || len(ws) != 1 || ws[0].Inst != l.video(c) {
		t.Fatalf("unfinished %+v, %v; want it at the video's new path", ws, err)
	}
	l.must(l.EndDeliver(ctx, id, "a.en.srt", true))
	if got := l.texts("select name from subtitles union all select target from locks"); len(got) > 0 {
		t.Errorf("ours or locked: %q, want nothing, since the file is not beside the video", got)
	}
	logPage, err := l.History(ctx, ItemHistory(key(t, "tvdb-1", 2)), From{}, 10)
	log := logPage.Rows
	if err != nil || len(log) != 1 || log[0].Delivered || log[0].Refusal != "write_failed" {
		t.Errorf("history of the episode's new number %+v, %v; want one try that brought nothing", log, err)
	}
}

// TestTimedAndRenamed: a person's file that was timed while its folder was away, and
// whose video has another name since, is theirs, and its old text is kept.
func TestTimedAndRenamed(t *testing.T) {
	l := writing(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return now }
	old := cues(t, "theirs")
	id := l.video(a)
	l.must(l.BeginRetime(ctx, a, FileRecord{Inst: id, Name: "a.en.srt", Tag: tag("en"), Timing: timing.Shift{Ms: 5}, Identity: Identity{Size: 1, SHA256: [32]byte{7}}}, &old))
	now = now.Add(time.Hour)
	l.report("sonarr", series("x", 1), ep("1", 1, c), ep("2", 2, b))
	l.must(l.EndRetime(ctx, id, "a.en.srt", true))
	if got := l.texts("select folder || '/' || name || ' ' || (subtitle is null) from originals union all select name from subtitles"); !slices.Equal(got, []string{"/tv/X/a.en.srt 1"}) {
		t.Errorf("kept %q, want the text alone", got)
	}
}

// TestRecordOfAnotherVideo: a record whose video has gone is in nobody's way, and a
// person's text in it stays.
func TestRecordOfAnotherVideo(t *testing.T) {
	const other = "/tv/X/a.mp4"
	mine := cues(t, "mine")
	start := func(t *testing.T) (library, InstanceID) {
		l := writing(t)
		ctx := t.Context()
		rec := FileRecord{Inst: l.video(a), Name: "a.en.srt", Tag: tag("en"), Timing: timing.Shift{Ms: 5}, Identity: Identity{Size: 1, SHA256: [32]byte{7}}}
		l.must(l.BeginRetime(ctx, a, rec, &mine))
		l.must(l.EndRetime(ctx, rec.Inst, rec.Name, true))
		it := ep("1", 1, other)
		it.Variant = "new"
		l.report("sonarr", series("x", 1), it, ep("2", 2, b))
		return l, l.video(other)
	}
	texts := func(l library) []string {
		return l.texts("select o.name || ' ' || coalesce(s.video, 'none') from originals o left join subtitles s on s.id = o.subtitle order by o.id")
	}
	t.Run("timed by hand", func(t *testing.T) {
		l, id := start(t)
		again := cues(t, "again")
		rec := FileRecord{Inst: id, Name: "a.en.srt", Tag: tag("en"), Timing: timing.Shift{Ms: 9}, Identity: Identity{Size: 1, SHA256: [32]byte{8}}}
		l.must(l.BeginRetime(t.Context(), other, rec, &again))
		l.must(l.EndRetime(t.Context(), id, rec.Name, true))
		if got := texts(l); !slices.Equal(got, []string{"a.en.srt none", "a.en.srt " + other}) {
			t.Errorf("texts %q, want both", got)
		}
	})
	t.Run("a download takes the name", func(t *testing.T) {
		l, id := start(t)
		l.must(l.BeginDeliver(t.Context(), other, l.delivery(other, "a.en.srt", 1, key(t, "tvdb-1", 1))))
		l.must(l.EndDeliver(t.Context(), id, "a.en.srt", true))
		if got := texts(l); !slices.Equal(got, []string{"a.en.srt none", "a.en.srt " + other}) {
			t.Errorf("texts %q, want both", got)
		}
	})
	t.Run("a download takes the name beside the same video", func(t *testing.T) {
		l := writing(t)
		ctx, id := t.Context(), l.video(a)
		rec := FileRecord{Inst: id, Name: "a.en.srt", Tag: tag("en"), Timing: timing.Shift{Ms: 5}, Identity: Identity{Size: 1, SHA256: [32]byte{7}}}
		l.must(l.BeginRetime(ctx, a, rec, &mine))
		l.must(l.EndRetime(ctx, id, rec.Name, true))
		l.must(l.BeginDeliver(ctx, a, l.delivery(a, "a.en.srt", 1, key(t, "tvdb-1", 1))))
		l.must(l.EndDeliver(ctx, id, "a.en.srt", true))
		if got := texts(l); !slices.Equal(got, []string{"a.en.srt none", "a.en.srt " + a}) {
			t.Errorf("texts %q, want both", got)
		}
	})
	t.Run("a file is renamed to it", func(t *testing.T) {
		l, id := start(t)
		l.must(l.BeginDeliver(t.Context(), other, l.delivery(other, "a.en.2.srt", 1, key(t, "tvdb-1", 1))))
		l.must(l.EndDeliver(t.Context(), id, "a.en.2.srt", true))
		l.must(l.MoveRecord(t.Context(), other, id, "a.en.2.srt", "a.en.srt", Identity{Size: 5, SHA256: [32]byte{1}}))
		if got := texts(l); !slices.Equal(got, []string{"a.en.srt none", "a.en.2.srt " + other}) {
			t.Errorf("texts %q, want both", got)
		}
	})
}

// TestTwoPlacesOfOnePlan: an unfinished write for both episodes of a file goes along
// when one of them gets the other's number.
func TestTwoPlacesOfOnePlan(t *testing.T) {
	l := newLibrary(t, "sonarr")
	l.recount(policyOf(t, "en"))
	ctx := t.Context()
	now := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return now }
	x := series("x", 1)
	second := ep("2", 2, a)
	second.Variant = "f1"
	l.report("sonarr", x, ep("1", 1, a), second)
	l.must(l.BeginDeliver(ctx, a, l.delivery(a, "a.en.srt", 1, key(t, "tvdb-1", 1), key(t, "tvdb-1", 2))))
	now = now.Add(time.Hour)
	l.report("sonarr", x, ep("1", 2, a))
	if got := l.texts("select name || ' ' || season || 'x' || episode from plan_episodes"); !slices.Equal(got, []string{"tvdb-1 1x2"}) {
		t.Errorf("the write is for %q, want the one episode", got)
	}
}

func TestMoveRecord(t *testing.T) {
	l := writing(t)
	ctx := t.Context()
	id := l.video(a)
	l.must(l.BeginDeliver(ctx, a, l.delivery(a, "a.en.srt", 1, key(t, "tvdb-1", 1))))
	at := Identity{Size: 5, MtimeNs: 99, SHA256: [32]byte{1}}
	if err := l.MoveRecord(ctx, a, id, "a.en.srt", "a.srt", at); err == nil {
		t.Error("a record moves during a write")
	}
	l.must(l.EndDeliver(ctx, id, "a.en.srt", true))
	if err := l.MoveRecord(ctx, a, id, "a.en.srt", "a.srt", Identity{Size: 5, SHA256: [32]byte{9}}); err == nil {
		t.Error("a record moves to a file of another content")
	}
	l.must(l.MoveRecord(ctx, a, id, "a.en.srt", "a.srt", at))
	files, err := l.Files(ctx, id)
	if err != nil || len(files) != 1 || files[0].Name != "a.srt" || files[0].Identity != at {
		t.Errorf("ours %+v, %v", files, err)
	}
	if _, found, err := l.Baseline(ctx, id, "a.srt"); !found || err != nil {
		t.Errorf("its text before our timing: %v, %v", found, err)
	}
}

func TestHistoryPages(t *testing.T) {
	l := writing(t)
	ctx := t.Context()
	e1, e2 := key(t, "tvdb-1", 1), key(t, "tvdb-1", 2)
	for i := range 5 {
		k := e1
		if i%2 == 1 {
			k = e2
		}
		l.must(l.RecordAttempts(ctx, []Download{{Target: tag("en"), Items: []media.Key{k}, Attempt: i}}))
	}
	for what, c := range map[string]struct {
		scope HistoryFilter
		want  []int
	}{"all": {HistoryFilter{}, []int{4, 3, 2, 1, 0}}, "the series": {RootHistory(e1.Root()), []int{4, 3, 2, 1, 0}}, "an episode": {ItemHistory(e1), []int{4, 2, 0}}} {
		var got []int
		for _, d := range everyPage(t, func(from From) (Page[Download], error) { return l.History(ctx, c.scope, from, 2) }) {
			got = append(got, d.Attempt)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", what, got, c.want)
		}
	}
}

// TestListLimits: a list answers the limit's own error, not an empty page.
func TestListLimits(t *testing.T) {
	ctx := t.Context()
	l := writing(t)
	l.report("sonarr", series("none", 0), ep("9", 1, c))
	l.tried(1, key(t, "tvdb-1", 1))
	for what, list := range map[string]func(From, int) error{
		"titles":              func(f From, n int) error { _, err := l.Roots(ctx, RootFilter{}, f, n); return err },
		"episodes":            func(f From, n int) error { _, err := l.Items(ctx, key(t, "tvdb-1", 1).Root(), f, n); return err },
		"history":             func(f From, n int) error { _, err := l.History(ctx, HistoryFilter{}, f, n); return err },
		"those with no place": func(f From, n int) error { _, err := l.Unidentified(ctx, f, n); return err },
	} {
		for limit, ok := range map[int]bool{-1: false, 0: false, 1: true, 500: true, 501: false} {
			if err := list(From{}, limit); (err == nil) != ok || errors.Is(err, ErrCorrupt) {
				t.Errorf("%s, %d of them: %v", what, limit, err)
			}
		}
		if err := list(From{Place: "x"}, 1); err == nil {
			t.Errorf("%s are answered at no place", what)
		}
	}
}

// TestTheirTextStays: the text a person's own file had before we timed it is kept
// when our record of the file goes; that of a download goes with it.
func TestTheirTextStays(t *testing.T) {
	l := writing(t)
	ctx := t.Context()
	l.must(l.BeginDeliver(ctx, a, l.delivery(a, "a.en.srt", 1, key(t, "tvdb-1", 1))))
	l.must(l.EndDeliver(ctx, l.video(a), "a.en.srt", true))
	mine := cues(t, "mine")
	rec := FileRecord{Inst: l.video(b), Name: "b.en.srt", Tag: tag("en"), Timing: timing.Shift{Ms: 5}, Identity: Identity{Size: 1, SHA256: [32]byte{7}}}
	l.must(l.BeginRetime(ctx, b, rec, &mine))
	l.must(l.EndRetime(ctx, rec.Inst, rec.Name, true))
	l.must(l.BeginDelete(ctx, a, l.video(a), "a.en.srt", [32]byte{1}))
	l.must(l.EndDelete(ctx, l.video(a), "a.en.srt", true))
	l.must(l.BeginDelete(ctx, b, rec.Inst, rec.Name, rec.Identity.SHA256))
	l.must(l.EndDelete(ctx, rec.Inst, rec.Name, true))
	if got := l.texts("select name || ' ' || (subtitle is null) from originals"); !slices.Equal(got, []string{"b.en.srt 1"}) {
		t.Errorf("texts %q, want the person's alone", got)
	}
}

// TestSharedFileIsCountedForBoth: a rename that ends at a file another title lists
// brings our subtitle there, and both numbers say so.
func TestSharedFileIsCountedForBoth(t *testing.T) {
	l := writing(t)
	ctx := t.Context()
	l.report("sonarr", series("y", 9), ep("7", 1, c))
	l.must(l.BeginDeliver(ctx, a, l.delivery(a, "a.en.srt", 1, key(t, "tvdb-1", 1))))
	l.must(l.EndDeliver(ctx, l.video(a), "a.en.srt", true))
	l.now = func() time.Time { return time.Now().Add(time.Hour) }
	l.report("sonarr", series("x", 1), ep("1", 1, c), ep("2", 2, b))
	if wrong, err := l.recheck(ctx); wrong > 0 || err != nil {
		t.Errorf("%d numbers are wrong, %v; now %q", wrong, err, l.gaps())
	}
}

// TestCopies: two files of one film, or of one episode, each get a subtitle of
// their own, and "leave this one alone" holds for both.
func TestCopies(t *testing.T) {
	const hd, uhd = "/films/F/F 1080p.mkv", "/films/F/F 2160p.mkv"
	l := writing(t)
	ctx := t.Context()
	l.rulesOf(policyOf(t, "en"))
	file := func(path, variant string) mediasource.Item {
		return mediasource.Item{Native: "f", VideoPath: path, Variant: mediasource.NativeID(variant), ReleaseName: filepath.Base(path)}
	}
	l.report("sonarr", film("f", 603), file(hd, "1"), file(uhd, "2"))
	k, err := media.ParseKey("tmdb-603")
	l.must(err)
	if page, err := l.Unidentified(ctx, From{}, 10); err != nil || len(page.Rows) > 0 {
		t.Errorf("not placed: %+v, %v", page.Rows, err)
	}
	for i, path := range []string{hd, uhd} {
		name := stemOf(path) + ".en.srt"
		l.must(l.BeginDeliver(ctx, path, l.delivery(path, name, byte(i+1), k)))
		l.must(l.EndDeliver(ctx, l.video(path), name, true))
		want := fmt.Sprintf("tmdb-603 en 2: %d exact, 0 close, %d lacking, %d unknown, 0 locked", i+1, 1-i, 1-i)
		if got := l.texts("select name || ' ' || target || ' ' || counted || ': ' || exact || ' exact, ' || close || ' close, ' || lacking || ' lacking, ' || unknown || ' unknown, ' || locked || ' locked' from missing where name = 'tmdb-603'"); !slices.Equal(got, []string{want}) {
			t.Errorf("after %d subtitles: %q, want %q", i+1, got, want)
		}
	}
	l.must(l.BeginDelete(ctx, hd, l.video(hd), stemOf(hd)+".en.srt", [32]byte{1}))
	l.must(l.EndDelete(ctx, l.video(hd), stemOf(hd)+".en.srt", true))
	for path, want := range map[string]Coverage{hd: Missing, uhd: Exact} {
		rows, err := l.Coverage(ctx, l.video(path), k)
		if err != nil || len(rows) != 1 || rows[0].Coverage != want {
			t.Errorf("%s: %+v, %v; want %v", path, rows, err, want)
		}
		it, root, found, err := l.Item(ctx, l.video(path), k)
		if err != nil || !found || it.VideoPath != path || root.Native.ID != "f" {
			t.Errorf("%s is %+v of %+v, %v, %v", path, it, root.Native, found, err)
		}
	}
	l.must(l.SetLock(ctx, l.video(uhd), tag("en"), language.Standard, true))
	if got := l.texts("select locked from missing where name = 'tmdb-603'"); !slices.Equal(got, []string{"2"}) {
		t.Errorf("a lock covers %q of the two files, want both", got)
	}
}

// TestAnotherCopyIsNoRename: when a source names another source's copy of an episode
// from now on, as after an edit of its path mappings, what was timed beside its own
// copy stays with that file. A file that has moved takes it along.
func TestAnotherCopyIsNoRename(t *testing.T) {
	const theirs = "/anime/X/a.mkv"
	for name, c := range map[string]struct {
		there bool
		want  string
	}{
		"both files are there":  {true, "/tv/X/a.en.srt of " + a},
		"the old one has moved": {false, "/anime/X/a.en.srt of " + theirs},
	} {
		t.Run(name, func(t *testing.T) {
			l := writing(t)
			l.there = func(_ context.Context, path string) bool { return path == a && c.there }
			l.report("anime", series("y", 1), ep("9", 1, theirs))
			mine := cues(t, "mine")
			rec := FileRecord{Inst: l.video(a), Name: "a.en.srt", Tag: tag("en"), Timing: timing.Shift{Ms: 5}, Identity: Identity{Size: 1, SHA256: [32]byte{7}}}
			l.must(l.BeginRetime(t.Context(), a, rec, &mine))
			l.must(l.EndRetime(t.Context(), rec.Inst, rec.Name, true))
			l.report("sonarr", series("x", 1), ep("1", 1, theirs), ep("2", 2, b))
			if got := l.texts("select folder || '/' || name || ' of ' || video from subtitles"); !slices.Equal(got, []string{c.want}) {
				t.Errorf("the record is at %q, want %q", got, c.want)
			}
		})
	}
}

// TestTriesOfADelivery: each try of a write stays a line of its own with its reason, its
// candidate and what is known of where it came from. When the file does not land, only the
// one to be delivered turns into a failed one, and no later try takes an earlier one away.
func TestTriesOfADelivery(t *testing.T) {
	ctx := t.Context()
	l := writing(t)
	id, e1 := l.video(a), key(t, "tvdb-1", 1)
	d := l.delivery(a, "a.en.srt", 1, e1)
	from := Provenance{Provider: "p", Release: "r", MatchedBy: 1, Manual: true, Uploaded: true, MachineTranslated: true}
	d.Attempts[0].Provenance, d.Record.Provenance = from, &from
	for i, reason := range []string{"different_cut", "a made-up reason"} {
		d.Attempts = append(d.Attempts, Download{At: d.Attempts[0].At, Target: tag("en"), Items: []media.Key{e1}, Inst: id, Refusal: reason, Candidate: [32]byte{byte(i + 2)}, Attempt: i + 2, Provenance: Provenance{Provider: "q", Release: "r", Manual: i == 1}})
	}
	want := slices.Clone(d.Attempts)
	want[0].Delivered, want[0].Refusal = false, "write_failed"
	log := func(what string, want ...Download) {
		t.Helper()
		page, err := l.History(ctx, ItemHistory(e1), From{}, 10)
		slices.Reverse(want)
		for i := range want {
			want[i].Title = "Series x"
		}
		for i := range page.Rows {
			page.Rows[i].ID, page.Rows[i].ReplacedID = 0, 0
		}
		if err != nil || !reflect.DeepEqual(page.Rows, want) {
			t.Errorf("%s: %v\n%+v, want\n%+v", what, err, page.Rows, want)
		}
	}
	l.must(l.BeginDeliver(ctx, a, d))
	l.must(l.EndDeliver(ctx, id, "a.en.srt", false))
	log("not landed", slices.Clone(want)...)

	l.must(l.BeginDeliver(ctx, a, d))
	l.must(l.EndDeliver(ctx, id, "a.en.srt", true))
	want = append(want, d.Attempts...)
	again := d.Attempts[1]
	for range 3 {
		l.must(l.RecordAttempts(ctx, []Download{again}))
		want = append(want, again)
	}
	l = l.reopened()
	log("landed, refused three times more, and a new start", slices.Clone(want)...)
	if files, err := l.Files(ctx, id); err != nil || len(files) != 1 || !reflect.DeepEqual(files[0].Provenance, &from) {
		t.Errorf("ours %+v, %v; want it from %+v", files, err, from)
	}
}

// TestReasonStaysUntilDelivered: why the last search took nothing stays while its write has
// not landed, and goes with a subtitle for that video, language and variant alone.
func TestReasonStaysUntilDelivered(t *testing.T) {
	ctx := t.Context()
	l := writing(t)
	id := l.video(a)
	for _, inst := range []InstanceID{id, l.video(b)} {
		for _, lang := range []string{"en", "fr"} {
			l.must(l.NoteRefusal(ctx, inst, tag(lang), language.Standard, "different_cut"))
		}
	}
	l.must(l.NoteRefusal(ctx, id, tag("en"), language.HI, "different_cut"))
	reasons := func() []string {
		return l.texts("select v.path || ' ' || r.target || ' ' || r.variant from refusals r join videos v on v.id = r.video order by 1")
	}
	all := reasons()
	for _, landed := range []bool{false, true} {
		l.must(l.BeginDeliver(ctx, a, l.delivery(a, "a.en.srt", 1, key(t, "tvdb-1", 1))))
		l.must(l.EndDeliver(ctx, id, "a.en.srt", landed))
		want := all
		if landed {
			gone := fmt.Sprintf("%s en %d", a, language.Standard)
			want = slices.DeleteFunc(slices.Clone(all), func(s string) bool { return s == gone })
		}
		if got := reasons(); len(all) != 5 || !slices.Equal(got, want) {
			t.Errorf("landed %v: reasons %q, want %q", landed, got, want)
		}
	}
}

// TestOwnFileLocksWhatItServes: timing a person's file locks the language it is in and no
// other one that is wanted. Files answers ours by name, and none for a video nobody has.
func TestOwnFileLocksWhatItServes(t *testing.T) {
	ctx := t.Context()
	l := writing(t)
	l.recount(policyOf(t, "en", "fr"))
	id, mine := l.video(a), cues(t, "mine")
	for _, name := range []string{"b.srt", "a.srt"} {
		l.must(l.BeginRetime(ctx, a, timed(id, name), &mine))
		l.must(l.EndRetime(ctx, id, name, true))
	}
	if got := l.locks(); !slices.Equal(got, []string{"tvdb-1 1x1 en"}) {
		t.Errorf("locks %q, want English alone", got)
	}
	if text, found, err := l.Baseline(ctx, id, "a.srt"); !found || err != nil || !reflect.DeepEqual(text, mine) {
		t.Errorf("the text before our timing: %v, %v", found, err)
	}
	files, err := l.Files(ctx, id)
	if err != nil || len(files) != 2 || files[0].Name != "a.srt" || files[1].Name != "b.srt" || files[0].Provenance != nil {
		t.Errorf("ours %+v, %v; want both by name, from nowhere", files, err)
	}
	if files, err := l.Files(ctx, id+99); err != nil || len(files) > 0 {
		t.Errorf("of a video nobody has: %+v, %v", files, err)
	}
	if in, found, err := l.Instance(ctx, id+99); err != nil || found {
		t.Errorf("a video nobody has: %+v, %v, %v", in, found, err)
	}
}
