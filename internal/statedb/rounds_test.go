package statedb

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/timing"
)

// rounds are all of them, the newest first, without their times.
func (l library) rounds() []Round {
	l.t.Helper()
	page, err := l.Rounds(l.t.Context(), From{}, 10)
	l.must(err)
	for i := range page.Rows {
		if r := &page.Rows[i]; r.Began.IsZero() || r.Last.Before(r.Began) {
			l.t.Errorf("round %d began %v and had its last video %v", r.ID, r.Began, r.Last)
		}
		page.Rows[i].Began, page.Rows[i].Last = time.Time{}, time.Time{}
	}
	return page.Rows
}

func (l library) line() map[InstanceID]Work {
	l.t.Helper()
	works, err := l.NextWork(l.t.Context(), 10)
	l.must(err)
	out := map[InstanceID]Work{}
	for _, w := range works {
		out[w.Inst] = w
	}
	return out
}

// TestRound: a full scan's videos are one round until each was searched, also in vain, put
// off, wished for by a person or gone, and what came of their searches stands with it. The next scan
// has a round of its own, without those that still wait.
func TestRound(t *testing.T) {
	l, ctx := newLibrary(t, "sonarr"), t.Context()
	all := []mediasource.Root{series("v", 1), series("w", 2), series("x", 3), series("y", 4), series("z", 5)}
	l.must(l.read(Scope{}, End{Whole: true}, all...))
	first := []Round{{ID: 1, Source: "sonarr", Left: 5, Runs: true}}
	if got := l.rounds(); !slices.Equal(got, first) {
		t.Fatalf("after the scan: %+v, want %+v", got, first)
	}
	at := func(name string) InstanceID { return l.video("/tv/" + name + ".mkv") }
	works := l.line()
	for inst, w := range works {
		if w.Round != 1 {
			t.Errorf("the search of video %d is of round %d", inst, w.Round)
		}
	}
	l.must(l.RecordAttempts(ctx, []Download{
		{Target: tag("en"), Items: oneKey(t, "tvdb-1"), Round: 1, Attempt: 1, Refusal: "different_cut"},
		{Target: tag("en"), Items: oneKey(t, "tvdb-1"), Round: 1, Attempt: 2, Refusal: writeFailed},
		{Target: tag("en"), Items: oneKey(t, "tvdb-1"), Attempt: 3, Refusal: "different_cut"},
	}))
	l.must(l.AckWork(ctx, []Work{works[at("v")]}))
	l.must(l.AckWork(ctx, []Work{works[at("v")]}))
	l.must(l.RepeatWork(ctx, works[at("w")], time.Unix(1, 0)))
	_, _, err := l.DeferWork(ctx, works[at("x")], time.Unix(1, 0))
	l.must(err)
	l.must(l.EnqueueWork(ctx, []InstanceID{at("y")}, Item))
	l.must(l.AckWork(ctx, []Work{l.line()[at("y")]}))
	if got, want := l.rounds(), []Round{{ID: 1, Source: "sonarr", Left: 1, Searched: 2, Later: 1, Refused: 1, Unsaved: 1, Runs: true}}; !slices.Equal(got, want) {
		t.Errorf("on its way: %+v, want %+v", got, want)
	}
	if got := l.tries(HistoryFilter{Round: 1}); !slices.Equal(got, []int{2, 1}) {
		t.Errorf("the tries of the round are %v", got)
	}

	l.must(l.read(Scope{}, End{Whole: true}, all[:4]...)) // z is gone, w and x still wait
	want := []Round{{ID: 2, Source: "sonarr", Left: 2, Runs: true}, {ID: 1, Source: "sonarr", Searched: 2, Later: 1, Refused: 1, Unsaved: 1}}
	if got := l.rounds(); !slices.Equal(got, want) {
		t.Errorf("after the next scan: %+v, want %+v", got, want)
	}
	l.must(l.read(Scope{Titles: []mediasource.NativeRef{all[0].Native}}, End{Whole: true}, all[0]))
	if w := l.line()[at("v")]; w.Round != 2 || w.Cause != Import {
		t.Errorf("a title with a new download has the search %+v, want it sooner and in its round", w)
	}
	if running, err := l.Running(ctx); err != nil || len(running) != 1 || running[0].ID != 2 || running[0].Left != 2 {
		t.Errorf("running: %+v, %v", running, err)
	}
	l.must(l.edit("sonarr", func(c *mediasource.Config) { c.Enabled = false }))
	if got := l.rounds(); got[0].Runs || got[0].Left != 2 {
		t.Errorf("with its source off: %+v, want it at rest with two left", got[0])
	}
}

// TestRoundOfAllAnew: settings that have everything searched again make a round for each
// source, and leave what waits already where it is.
func TestRoundOfAllAnew(t *testing.T) {
	l, ctx := newLibrary(t, "sonarr", "radarr"), t.Context()
	l.must(l.read(Scope{}, End{Whole: true}, series("x", 1), series("y", 2), series("z", 3)))
	l.report("radarr", film("m", 4), mediasource.Item{Native: "m", Variant: "f", VideoPath: "/m/4.mkv"})
	x, y := l.video("/tv/x.mkv"), l.video("/tv/y.mkv")
	l.must(l.AckWork(ctx, []Work{l.line()[x]}))
	l.must(l.EnqueueWork(ctx, []InstanceID{y}, Item))
	l.must(l.EnqueueAll(ctx))
	want := []Round{{ID: 3, Source: "sonarr", Left: 1, Runs: true}, {ID: 2, Source: "radarr", Left: 1, Runs: true}, {ID: 1, Source: "sonarr", Searched: 1, Left: 1, Runs: true}}
	if got := l.rounds(); !slices.Equal(got, want) {
		t.Errorf("%+v, want %+v", got, want)
	}
	if w := l.line()[y]; w.Cause != Item || w.Round != 0 {
		t.Errorf("a person's wish became %+v", w)
	}
}

// TestRoundWhileItIsRead: a new file is in line while the scan still goes on. One that is
// searched before its end is not brought again, and after a person has dropped the round
// the scan brings nothing more.
func TestRoundWhileItIsRead(t *testing.T) {
	for what, drop := range map[string]bool{"searched": false, "dropped": true} {
		t.Run(what, func(t *testing.T) {
			l, ctx := newLibrary(t, "sonarr"), t.Context()
			l.report("sonarr", series("old", 9), ep("9", 1, "/tv/old.mkv"))
			l.must(l.AckWork(ctx, []Work{l.line()[l.video("/tv/old.mkv")]}))
			read := l.BeginRead("sonarr", Scope{})
			report := func(name string, tvdb uint64) {
				root := series(name, tvdb)
				_, err := read.Report(ctx, &root, []mediasource.Item{ep(name, 1, "/tv/"+name+".mkv")})
				l.must(err)
			}
			report("x", 1)
			report("old", 9)
			if drop {
				l.must(l.DropRound(ctx, 1, nil))
				report("y", 2)
			} else {
				l.must(l.AckWork(ctx, []Work{l.line()[l.video("/tv/x.mkv")]}))
			}
			l.must(read.End(ctx, End{Whole: true}))
			want := []Round{{ID: 1, Source: "sonarr", Searched: 1, Left: 1, Runs: true}}
			if drop {
				want = []Round{{ID: 1, Source: "sonarr", Dropped: 1}}
			}
			if got := l.rounds(); !slices.Equal(got, want) {
				t.Errorf("%+v, want %+v", got, want)
			}
		})
	}
}

// TestDropRoundWithNothingLeft: a round dropped while its only video is being searched gets
// nothing more from the scan that still goes on.
func TestDropRoundWithNothingLeft(t *testing.T) {
	l, ctx := newLibrary(t, "sonarr"), t.Context()
	read := l.BeginRead("sonarr", Scope{})
	report := func(name string, tvdb uint64) {
		root := series(name, tvdb)
		_, err := read.Report(ctx, &root, []mediasource.Item{ep(name, 1, "/tv/"+name+".mkv")})
		l.must(err)
	}
	report("x", 1)
	l.must(l.DropRound(ctx, 1, []InstanceID{l.video("/tv/x.mkv")}))
	report("y", 2)
	l.must(read.End(ctx, End{Whole: true}))
	if got, want := l.rounds(), []Round{{ID: 1, Source: "sonarr", Left: 1, Runs: true}}; !slices.Equal(got, want) {
		t.Errorf("%+v, want the one being searched alone", got)
	}
}

// TestReplacedOfTheSameCopy: of two copies of an episode that had the same subtitle, each
// names its own line as the one that was replaced.
func TestReplacedOfTheSameCopy(t *testing.T) {
	l, e1 := newLibrary(t, "sonarr", "anime"), key(t, "tvdb-1", 1)
	l.recount(policyOf(t, "en"))
	l.report("sonarr", series("x", 1), ep("1", 1, a))
	l.report("anime", series("y", 1), ep("9", 1, b))
	l.delivered(a, "a.en.srt", 1, e1)
	l.delivered(b, "b.en.srt", 1, e1)
	l.delivered(a, "a.en.srt", 2, e1)
	page, err := l.History(t.Context(), ItemHistory(e1), From{}, 10)
	if err != nil || len(page.Rows) != 3 || page.Rows[0].ReplacedID != page.Rows[2].ID {
		t.Errorf("%+v, %v; want the newest to name the oldest", page.Rows, err)
	}
}

// TestDropRound: a person takes a round out of the line, but for what is being searched
// and what belongs to no round.
func TestDropRound(t *testing.T) {
	l, ctx := newLibrary(t, "sonarr"), t.Context()
	l.must(l.read(Scope{}, End{Whole: true}, series("x", 1), series("y", 2), series("z", 3)))
	x, y := l.video("/tv/x.mkv"), l.video("/tv/y.mkv")
	l.must(l.EnqueueWork(ctx, []InstanceID{y}, Item))
	for range 2 {
		l.must(l.DropRound(ctx, 1, []InstanceID{x}))
	}
	works := l.line()
	if len(works) != 2 || works[x].Round != 1 || works[y].Cause != Item {
		t.Errorf("left in line: %+v, want the one being searched and the wish", works)
	}
	l.must(l.AckWork(ctx, []Work{works[x]}))
	if got, want := l.rounds(), []Round{{ID: 1, Source: "sonarr", Searched: 1, Dropped: 1}}; !slices.Equal(got, want) {
		t.Errorf("%+v, want %+v", got, want)
	}
	if err := l.DropRound(ctx, 9, nil); !errors.Is(err, ErrNoRound) {
		t.Errorf("a round there is not: %v", err)
	}
}

// TestPause: while the searches are halted only what a person asked for is next, over a
// restart too, and afterwards all of it is.
func TestPause(t *testing.T) {
	l, ctx := newLibrary(t, "sonarr"), t.Context()
	l.must(l.read(Scope{}, End{Whole: true}, series("x", 1), series("y", 2)))
	y := l.video("/tv/y.mkv")
	l.must(l.EnqueueWork(ctx, []InstanceID{y}, Item))
	l.must(l.Pause(ctx, 7))
	before, err := l.Line(ctx, nil, 3)
	l.must(err)
	l.must(l.Pause(ctx, 8))
	l = l.reopened()
	if got := l.line(); len(got) != 1 || got[y].Cause != Item {
		t.Errorf("halted, next is %+v, want the wish alone", got)
	}
	after, err := l.Line(ctx, nil, 3)
	if err != nil || before.PausedSince.IsZero() || !after.PausedSince.Equal(before.PausedSince) || after.Left != 2 {
		t.Errorf("halted since %v, %d left, %v; want %v and both", after.PausedSince, after.Left, err, before.PausedSince)
	}
	for len(l.WorkReady()) > 0 {
		<-l.WorkReady()
	}
	l.must(l.Resume(ctx))
	if len(l.WorkReady()) != 1 || len(l.line()) != 2 {
		t.Errorf("going on: woken %d times, next is %+v", len(l.WorkReady()), l.line())
	}
}

// TestLine: what is searched and what comes next are told by title, each video once.
func TestLine(t *testing.T) {
	l, ctx := newLibrary(t, "sonarr"), t.Context()
	l.must(l.read(Scope{}, End{Whole: true}, series("v", 1), series("w", 2), series("x", 3), series("y", 4)))
	v, y := l.video("/tv/v.mkv"), l.video("/tv/y.mkv")
	l.must(l.EnqueueWork(ctx, []InstanceID{y}, Item))
	got, err := l.Line(ctx, []InstanceID{v, 99}, 2)
	l.must(err)
	want := Line{
		Now:  []Waiting{{Title: "Series v", Item: key(t, "tvdb-1", 1), Inst: v, Cause: Scan}},
		Next: []Waiting{{Title: "Series y", Item: key(t, "tvdb-4", 1), Inst: y, Cause: Item}, {Title: "Series w", Item: key(t, "tvdb-2", 1), Inst: l.video("/tv/w.mkv"), Cause: Scan}},
		Left: 3,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%+v, want %+v", got, want)
	}
}

// TestLineNamesWhatItCan: videos without a known number are left, and what comes next is
// the first that can be told.
func TestLineNamesWhatItCan(t *testing.T) {
	l, ctx := newLibrary(t, "sonarr"), t.Context()
	for _, name := range []string{"p", "q", "r"} {
		l.report("sonarr", series(name, 0), ep(name, 1, "/tv/"+name+".mkv"))
	}
	l.report("sonarr", series("x", 1), ep("x", 1, "/tv/x.mkv"))
	got, err := l.Line(ctx, nil, 3)
	if err != nil || got.Left != 4 || len(got.Next) != 1 || got.Next[0].Title != "Series x" {
		t.Errorf("%+v, %v; want Series x next and four left", got, err)
	}
}

// TestEarlierKeepsThePauseOfToday: going back to an older file, which has a pause of its
// own, leaves the searches as they are today.
func TestEarlierKeepsThePauseOfToday(t *testing.T) {
	for what, halted := range map[string]bool{"halted": true, "not halted": false} {
		t.Run(what, func(t *testing.T) {
			old, now, ctx := newLibrary(t, "sonarr"), newLibrary(t, "sonarr"), t.Context()
			l := old
			l.must(old.Pause(ctx, 7))
			var want time.Time
			if halted {
				l.must(now.Pause(ctx, 8))
				var err error
				want, err = now.PausedSince(ctx)
				l.must(err)
			}
			l.must(now.db.Read(ctx, func(ctx context.Context, today *sqlitestore.Tx) error {
				return old.db.Save(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error { return earlier(ctx, today, tx) })
			}))
			if got, err := old.PausedSince(ctx); err != nil || !got.Equal(want) {
				t.Errorf("halted since %v, %v; want %v", got, err, want)
			}
		})
	}
}

// TestReplacedInHistory: a subtitle that takes the place of one of ours says of which, and
// one saved where there was none does not.
func TestReplacedInHistory(t *testing.T) {
	l, ctx := writing(t), t.Context()
	id, e1 := l.video(a), key(t, "tvdb-1", 1)
	l.delivered(a, "a.en.srt", 1, e1)
	for i, name := range []string{"a.en.srt", "a.en.sdh.srt"} {
		d := l.delivery(a, name, byte(i+2), e1)
		from := Provenance{Provider: "better", Release: name, MatchedBy: 1}
		d.Attempts[0].Provenance, d.Record.Provenance, d.Attempts[0].Attempt = from, &from, i+1
		d.Attempts[0].Account, d.Attempts[0].Again = 7, fmt.Appendf(nil, `{"n":%d}`, i+1)
		d.Removes = []Removal{{Name: "a.en.srt"}}
		l.must(l.BeginDeliver(ctx, a, d))
		l.must(l.EndDeliver(ctx, id, name, true))
	}
	page, err := l.History(ctx, ItemHistory(e1), From{}, 10)
	if err != nil || len(page.Rows) != 3 {
		t.Fatalf("%+v, %v", page.Rows, err)
	}
	for i, want := range []*Provenance{{Provider: "better", Release: "a.en.srt", MatchedBy: 1}, {Provider: "p", Release: "r", MatchedBy: 1}, nil} {
		if got := page.Rows[i]; !got.Delivered || got.Retimed || !reflect.DeepEqual(got.Replaced, want) {
			t.Errorf("line %d: %+v in place of %+v, want %+v", i, got, got.Replaced, want)
		}
	}
	for i, want := range []int64{page.Rows[1].ID, page.Rows[2].ID, 0} {
		if got := page.Rows[i].ReplacedID; got != want || page.Rows[i].ID == 0 {
			t.Errorf("line %d took the place of what line %d had brought, want %d", page.Rows[i].ID, got, want)
		}
	}
	if d, found, err := l.Try(ctx, page.Rows[1].ID); err != nil || !found || !reflect.DeepEqual(d, page.Rows[1]) || string(d.Again) != `{"n":1}` {
		t.Errorf("the line alone: %+v, %v, %v; want %+v with what its site needs", d, found, err, page.Rows[1])
	}
	if _, found, err := l.Try(ctx, 99); found || err != nil {
		t.Errorf("a line there is not: %v, %v", found, err)
	}
	if page.Rows[0].Account != 7 || page.Rows[2].Account != 0 {
		t.Errorf("picked by %d and %d", page.Rows[0].Account, page.Rows[2].Account)
	}
	for r, want := range map[TryResult][]int{TryDelivered: {2, 1, 0}, tryAdded: {0}, tryReplaced: {2, 1}, TryRefused: nil, TryRetimed: nil} {
		if got := l.tries(HistoryFilter{Results: []TryResult{r}}); !slices.Equal(got, want) {
			t.Errorf("%v: %v, want %v", r, got, want)
		}
	}
}

// TestRetimedInHistory: a corrected time is a line with what the subtitle was before and
// who did it. One that did not land, or that changed nothing, is none.
func TestRetimedInHistory(t *testing.T) {
	l, ctx := writing(t), t.Context()
	id, e1 := l.video(a), key(t, "tvdb-1", 1)
	l.delivered(a, "a.en.srt", 1, e1)
	rec := timed(id, "a.en.srt")
	rec.Account, rec.Provenance = 7, &Provenance{Provider: "p", Release: "r", MatchedBy: 1, Timing: timing.Outcome{OffsetMs: 5}}
	l.must(l.BeginRetime(ctx, a, rec, nil))
	l.must(l.EndRetime(ctx, id, rec.Name, false))
	for range 2 {
		l.must(l.BeginRetime(ctx, a, rec, nil))
		l.must(l.EndRetime(ctx, id, rec.Name, true))
	}
	mine := cues(t, "mine")
	l.must(l.BeginRetime(ctx, b, timed(l.video(b), "b.en.srt"), &mine))
	l.must(l.EndRetime(ctx, l.video(b), "b.en.srt", true))
	page, err := l.History(ctx, HistoryFilter{Results: []TryResult{TryRetimed}}, From{}, 10)
	if err != nil || len(page.Rows) != 2 {
		t.Fatalf("%+v, %v; want one line for each of the two", page.Rows, err)
	}
	theirs, ours := page.Rows[0], page.Rows[1]
	if theirs.Replaced != nil || theirs.Provenance.Timing.OffsetMs != 5 || theirs.Title != "Series x" || !slices.Equal(theirs.Items, oneKey(t, "tvdb-1", 2)) {
		t.Errorf("a person's file: %+v", theirs)
	}
	if !ours.Retimed || ours.Delivered || ours.Account != 7 || ours.Provenance != *rec.Provenance || ours.Target != tag("en") || ours.Replaced == nil || ours.Replaced.Timing.OffsetMs != 0 {
		t.Errorf("ours: %+v, before %+v", ours, ours.Replaced)
	}
	if files, err := l.Files(ctx, id); err != nil || len(files) != 1 || files[0].Account != 0 {
		t.Errorf("the record: %+v, %v", files, err)
	}
}

// TestRetimedWhileUnplaced: the time of a subtitle whose series has lost its number is
// corrected under the last place the episode had.
func TestRetimedWhileUnplaced(t *testing.T) {
	l, ctx := writing(t), t.Context()
	id, e1 := l.video(a), key(t, "tvdb-1", 1)
	l.delivered(a, "a.en.srt", 1, e1)
	l.report("sonarr", series("x", 0), ep("1", 1, a), ep("2", 2, b))
	l.must(l.BeginRetime(ctx, a, timed(id, "a.en.srt"), nil))
	l.must(l.EndRetime(ctx, id, "a.en.srt", true))
	page, err := l.History(ctx, ItemHistory(e1), From{}, 10)
	if err != nil || len(page.Rows) != 2 || !page.Rows[0].Retimed || page.Rows[0].Title != "Series x" {
		t.Errorf("%+v, %v; want the correction first, with the title", page.Rows, err)
	}
}

// TestTitleInHistory: a line has the title of today, and the last one once no source
// lists it.
func TestTitleInHistory(t *testing.T) {
	l := newLibrary(t, "sonarr")
	x := series("x", 1)
	x.Year = 1999
	l.report("sonarr", x, ep("1", 1, a))
	l.tried(1, key(t, "tvdb-1", 1))
	title := func() (string, int) {
		page, err := l.History(t.Context(), HistoryFilter{}, From{}, 10)
		l.must(err)
		return page.Rows[0].Title, page.Rows[0].Year
	}
	x.Title, x.Year = "Renamed", 2000
	l.report("sonarr", x, ep("1", 1, a))
	if name, year := title(); name != "Renamed" || year != 2000 {
		t.Errorf("%q of %d, want the title of today", name, year)
	}
	l.tried(2, key(t, "tvdb-1", 1))
	l.gone(x)
	if name, year := title(); name != "Renamed" || year != 2000 {
		t.Errorf("%q of %d, want the last title it had", name, year)
	}
}

// TestTallies: each try counts for the day it was made on and for its site, by the same
// choice as the list.
func TestTallies(t *testing.T) {
	l := newLibrary(t, "sonarr")
	l.report("sonarr", series("x", 1), ep("1", 1, a))
	day := func(d, h int) time.Time { return time.Date(2026, 12, d, h, 0, 0, 0, time.UTC) }
	for _, c := range []struct {
		at    time.Time
		site  string
		state int
	}{
		{day(1, 23), "p", stateDelivered},
		{day(2, 0), "p", stateDelivered},
		{day(2, 23), "q", stateReplaced},
		{day(2, 5), "q", stateRefused},
		{day(3, 0), "q", stateReplaced},
		{day(3, 1), "q", stateDelivered},
		{day(3, 2), "p", stateRetimed},
		{day(3, 3), "", stateLockEnded},
		{day(4, 0), "p", stateDelivered},
	} {
		l.tried(1, key(t, "tvdb-1", 1))
		l.exec("update history set at = ?, site = ?, state = ? where id = (select max(id) from history)", c.at.UnixMilli(), c.site, c.state)
	}
	starts := []time.Time{day(2, 0), day(3, 0), day(4, 0)}
	days, sites, err := l.Tallies(t.Context(), HistoryFilter{}, starts)
	l.must(err)
	if want := []Tally{{Day: day(2, 0), Added: 1, Replaced: 1, Refused: 1}, {Day: day(3, 0), Added: 1, Replaced: 1, Retimed: 1}}; !slices.Equal(days, want) {
		t.Errorf("days %+v, want %+v", days, want)
	}
	if want := []Tally{{Site: "q", Added: 1, Replaced: 2, Refused: 1}, {Site: "p", Added: 1, Retimed: 1}}; !slices.Equal(sites, want) {
		t.Errorf("sites %+v, want %+v", sites, want)
	}
	if days, _, err = l.Tallies(t.Context(), HistoryFilter{Site: "p"}, starts); err != nil || days[0] != (Tally{Day: day(2, 0), Added: 1}) {
		t.Errorf("of one site: %+v, %v", days, err)
	}
}

// oneKey is the episode e of the title name, the first without one.
func oneKey(t *testing.T, name string, e ...int) []media.Key {
	return []media.Key{key(t, name, append(e, 1)[0])}
}

// TestNewFilesWaitForTheHour: what a download brings is searched from the hour its read
// names, unless the video is due sooner already; a person's wish does not wait.
func TestNewFilesWaitForTheHour(t *testing.T) {
	l, ctx := newLibrary(t, "sonarr"), t.Context()
	hour := l.now().Add(time.Hour)
	x := series("x", 1)
	report := func(items ...mediasource.Item) {
		_, err := l.BeginRead("sonarr", Scope{Titles: []mediasource.NativeRef{x.Native}, NotBefore: hour}).Report(ctx, &x, items)
		l.must(err)
	}
	report(ep("1", 1, a))
	if got := l.line(); len(got) != 0 {
		t.Errorf("due at once: %+v, want nothing before the hour", got)
	}
	l.must(l.EnqueueWork(ctx, []InstanceID{l.video(a)}, Item))
	report(ep("1", 1, a), ep("2", 2, b))
	if got := l.line(); len(got) != 1 || got[l.video(a)].Cause != Item {
		t.Errorf("due: %+v, want the wish alone", got)
	}
	l.must(l.MoveWaiting(ctx, hour.Add(time.Hour)))
	l.now = func() time.Time { return hour }
	if got := l.line(); len(got) != 1 {
		t.Errorf("at the old hour: %+v, want the wish alone", got)
	}
	whole := func(asked bool) {
		read := l.BeginRead("sonarr", Scope{})
		_, err := read.Report(ctx, &x, []mediasource.Item{ep("1", 1, a), ep("2", 2, b)})
		l.must(err)
		l.must(read.End(ctx, End{Whole: true, Asked: asked}))
	}
	if whole(false); len(l.line()) != 1 {
		t.Errorf("after a full scan by itself: %+v, want the wish alone", l.line())
	}
	if whole(true); len(l.line()) != 2 {
		t.Errorf("after one a person asked for: %+v, want both", l.line())
	}
	l.exec("update queue set not_before = ? where cause = ?", hour.Add(time.Hour).UnixMilli(), int(Import))
	l.must(l.MoveWaiting(ctx, time.Time{}))
	if got := l.line(); len(got) != 2 || got[l.video(b)].Cause != Import {
		t.Errorf("without an hour: %+v, want both", got)
	}
}
