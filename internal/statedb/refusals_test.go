package statedb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/cplieger/go/core/slogx/capture"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/sqlitestore/storetest"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/timing"
)

// all is every row of the store, and how often its listeners were told of each kind.
func (l library) all() []string {
	l.t.Helper()
	var out []string
	tables := l.texts("select name from sqlite_schema where type = 'table' and name not like 'sqlite%'")
	l.must(l.db.Read(l.t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, told, err := tx.Numbers(ctx, "library", "history", changedVideos, ChangedConnections)
		for kind, n := range told {
			out = append(out, fmt.Sprintf("told of %s: %d", kind, n))
		}
		for _, table := range tables {
			err = errors.Join(err, sqlitestore.Each(ctx, tx, func(rs *sql.Rows) error {
				cols, e := rs.Columns()
				row, to := make([]any, len(cols)), make([]any, len(cols))
				for i := range row {
					to[i] = &row[i]
				}
				e = errors.Join(e, rs.Scan(to...))
				out = append(out, fmt.Sprintf("%s %#v", table, row))
				return e
			}, "select * from "+table))
		}
		return err
	}))
	return out
}

// same reports what of the store is another than before.
func (l library) same(what string, before []string) {
	l.t.Helper()
	now := l.all()
	for _, row := range before {
		if !slices.Contains(now, row) {
			l.t.Errorf("%s took away or changed\n%s", what, row)
		}
	}
	for _, row := range now {
		if !slices.Contains(before, row) {
			l.t.Errorf("%s left\n%s", what, row)
		}
	}
}

// told runs do and answers what the store's listeners heard of it.
func (l library) told(do func()) []string {
	l.t.Helper()
	var out []string
	stop := l.db.OnSaved(func(changes []sqlitestore.Change) {
		for _, c := range changes {
			out = append(out, c.Kind+" "+strings.Join(c.Keys, " "))
		}
	})
	do()
	stop()
	return slices.Compact(slices.Sorted(slices.Values(out)))
}

// reopened is the store after an end of the program and a new start.
func (l library) reopened() library {
	l.t.Helper()
	l.must(l.Close(l.t.Context()))
	s, err := Open(l.t.Context(), l.config)
	l.must(err)
	l.t.Cleanup(func() { _ = s.Close(context.WithoutCancel(l.t.Context())) })
	s.now = l.now
	return library{s, l.t}
}

// delivered puts an English subtitle of ours beside the video at path.
func (l library) delivered(path, name string, sum byte, keys ...media.Key) {
	l.t.Helper()
	l.must(l.BeginDeliver(l.t.Context(), path, l.delivery(path, name, sum, keys...)))
	l.must(l.EndDeliver(l.t.Context(), l.video(path), name, true))
}

// timed is the record of a file at another timing.
func timed(inst InstanceID, name string) FileRecord {
	return FileRecord{Inst: inst, Name: name, Tag: tag("en"), Timing: timing.Shift{Ms: 5}, Identity: Identity{Size: 1, SHA256: [32]byte{7}}}
}

// TestRefusalsChangeNothing: a call that is refused leaves every row as it was,
// wakes nobody, and says no name a source or a file has given.
func TestRefusalsChangeNothing(t *testing.T) {
	const hostile = "made-up"
	l := writing(t)
	ctx := t.Context()
	e1, e2 := key(t, "tvdb-1", 1), key(t, "tvdb-1", 2)
	ia, ib := l.video(a), l.video(b)
	gone := ia + 99
	l.must(errors.Join(l.PutEmbedded(ctx, ia, VideoProbe{Stamp: stamp, Tracks: english}), l.PutExternal(ctx, ia, []LocalFile{{Name: "theirs.fr.srt", Tag: tag("fr")}})))
	l.delivered(a, "ours.srt", 1, e1)
	l.must(l.BeginDeliver(ctx, b, l.delivery(b, "waits.srt", 2, e2)))
	l.must(l.SetLock(ctx, ia, tag("en"), language.Standard, true))
	l.must(l.PutCredentialDisable(ctx, CredentialDisable{Provider: "p", Reason: "401"}))
	job := status.Job{ID: "1", Owner: 1, Rev: 5, Kind: status.Scan, State: status.Running, Started: l.now()}
	lim := status.JobLimits{PerOwner: 9, Total: 9}
	l.must(l.InsertJob(ctx, job, lim))

	mine := cues(t, "mine")
	deliver := func(edit func(*PendingDeliver)) func() error {
		return func() error {
			d := l.delivery(a, hostile+".srt", 3, e1)
			edit(&d)
			return l.BeginDeliver(ctx, a, d)
		}
	}
	report := func(src string, number int64, edit func(*mediasource.Root, []mediasource.Item)) func() error {
		return func() error {
			root, items := series("x", 1), []mediasource.Item{ep(hostile+"1", 1, a), ep(hostile+"2", 5, b)}
			edit(&root, items)
			_, err := l.Store.report(ctx, media.SourceID(src), number, &root, items, Item, nil)
			return err
		}
	}
	asIs := func(*mediasource.Root, []mediasource.Item) {}
	number := l.row("sonarr").Number
	for _, c := range []struct {
		name string
		call func() error
		want error // nil: any
	}{
		{"a delivery without its text", deliver(func(d *PendingDeliver) { d.Baseline = timing.Cues{} }), nil},
		{"a delivery without a try", deliver(func(d *PendingDeliver) { d.Attempts = nil }), nil},
		{"a delivery for no episode", deliver(func(d *PendingDeliver) { d.Attempts[0].Items = nil }), nil},
		{"a delivery with a try for another video", deliver(func(d *PendingDeliver) { d.Attempts = append(d.Attempts, Download{Target: tag("en"), Inst: ib}) }), nil},
		{"a delivery to an unknown video", deliver(func(d *PendingDeliver) { d.Record.Inst, d.Attempts[0].Inst = gone, gone }), nil},
		{"a delivery of no file", deliver(func(d *PendingDeliver) { d.Record.Name = "" }), nil},
		{"a delivery at no timing", deliver(func(d *PendingDeliver) { d.Record.Timing = timing.Shift{} }), nil},
		{"a delivery of a file that is being written", func() error { return l.BeginDeliver(ctx, b, l.delivery(b, "waits.srt", 3, e2)) }, nil},
		{"a retime of a person's file as ours", func() error { return l.BeginRetime(ctx, a, timed(ia, hostile+".srt"), nil) }, nil},
		{"a retime of our file as a person's", func() error { return l.BeginRetime(ctx, a, timed(ia, "ours.srt"), &mine) }, nil},
		{"a retime without the text before it", func() error { return l.BeginRetime(ctx, a, timed(ia, hostile+".srt"), new(timing.Cues)) }, nil},
		{"a retime at no timing", func() error {
			r := timed(ia, "ours.srt")
			r.Timing = timing.Shift{}
			return l.BeginRetime(ctx, a, r, nil)
		}, nil},
		{"a retime at an unknown video", func() error { return l.BeginRetime(ctx, a, timed(gone, hostile+".srt"), &mine) }, nil},
		{"a retime at a video that has moved", func() error { return l.BeginRetime(ctx, c, timed(ia, hostile+".srt"), &mine) }, ErrVideoMoved},
		{"a removal of no file", func() error { return l.BeginDelete(ctx, a, ia, "", [32]byte{}) }, nil},
		{"a removal at an unknown video", func() error { return l.BeginDelete(ctx, a, gone, hostile+".srt", [32]byte{}) }, nil},
		{"a removal at a video that has moved", func() error { return l.BeginDelete(ctx, c, ia, hostile+".srt", [32]byte{}) }, ErrVideoMoved},
		{"a delivery ended as a retime", func() error { return l.EndRetime(ctx, ib, "waits.srt", true) }, nil},
		{"a delivery ended as a removal", func() error { return l.EndDelete(ctx, ib, "waits.srt", false) }, nil},
		{"a new name for a file we have not written", func() error { return l.MoveRecord(ctx, a, ia, hostile+".srt", hostile+"2.srt", Identity{}) }, nil},
		{"a new name at a video that has moved", func() error {
			return l.MoveRecord(ctx, c, ia, "ours.srt", hostile+".srt", Identity{Size: 5, SHA256: [32]byte{1}})
		}, ErrVideoMoved},

		{"a title with no number of its source", report("sonarr", 0, func(r *mediasource.Root, _ []mediasource.Item) { r.Native.ID = "" }), nil},
		{"a title of no kind", report("sonarr", 0, func(r *mediasource.Root, _ []mediasource.Item) { r.Native.Kind = 0 }), nil},
		{"an episode with no number of its source", report("sonarr", 0, func(_ *mediasource.Root, i []mediasource.Item) { i[1].Native = "" }), nil},
		{"an episode twice", report("sonarr", 0, func(_ *mediasource.Root, i []mediasource.Item) { i[1] = i[0] }), nil},
		{"a file at half a path", report("sonarr", 0, func(_ *mediasource.Root, i []mediasource.Item) { i[1].VideoPath = hostile + ".mkv" }), nil},
		{"a file at a path that goes back", report("sonarr", 0, func(_ *mediasource.Root, i []mediasource.Item) { i[1].VideoPath = "/tv/../" + hostile + ".mkv" }), nil},
		{"lists of another series", report("sonarr", 0, func(r *mediasource.Root, _ []mediasource.Item) {
			r.Evidence = &mediasource.RootEvidence{Bound: mediasource.SeriesEvidence{Catalogue: mediasource.Catalogue{Scheme: media.TVDB, ID: 2}}}
		}), nil},
		{"a title of a source that is gone", report("gone", 0, asIs), ErrSourceInactive},
		{"a title of a source that was changed since", report("sonarr", number+1, asIs), ErrSourceInactive},

		{"a file beside a video with no name", func() error { return l.PutExternal(ctx, ia, []LocalFile{{Name: hostile + ".srt"}, {}}) }, nil},
		{"a file beside a video twice", func() error {
			return l.PutExternal(ctx, ia, []LocalFile{{Name: hostile + ".srt"}, {Name: hostile + ".srt"}})
		}, nil},
		{"what is beside an unknown video", func() error { return l.PutExternal(ctx, gone, []LocalFile{{Name: hostile + ".srt"}}) }, nil},
		{"what is inside an unknown video", func() error {
			return l.PutEmbedded(ctx, gone, VideoProbe{Stamp: stamp, Tracks: []EmbeddedTrack{{Title: hostile}}})
		}, nil},
		{"a lock nobody asks for", func() error { return l.SetLock(ctx, ia, tag("fr"), language.Standard, true) }, ErrNotLockable},
		{"a lock at an unknown video", func() error { return l.SetLock(ctx, gone, tag("en"), language.Standard, false) }, ErrNotLockable},
		{"a refusal without a reason", func() error { return l.NoteRefusal(ctx, ia, tag("en"), language.Standard, "") }, nil},
		{"a cause below the first", func() error { return l.EnqueueWork(ctx, []InstanceID{ia}, Scan-1) }, nil},
		{"a cause above the last", func() error { return l.EnqueueWork(ctx, []InstanceID{ia}, Item+1) }, nil},
		{"a delivered try without its delivery", func() error {
			return l.RecordAttempts(ctx, []Download{{Target: tag("en"), Items: []media.Key{e1}}, {Target: tag("en"), Items: []media.Key{e1}, Delivered: true}})
		}, nil},
		{"a try for no episode", func() error {
			return l.RecordAttempts(ctx, []Download{{Target: tag("en"), Items: []media.Key{e1}}, {Target: tag("en")}})
		}, nil},
		{"fewer than no searches", func() error {
			return l.PutNoResults(ctx, []NoResult{{Key: e1, Tag: tag("en"), Provider: "p", Count: 1}, {Key: e1, Tag: tag("fr"), Provider: "p", Count: -1}})
		}, nil},
		{"no site switched off", func() error { return l.PutCredentialDisable(ctx, CredentialDisable{Reason: "401"}) }, nil},
		{"no site switched on", func() error { return l.DeleteCredentialDisable(ctx, "") }, nil},
		{"a job under a name that is taken", func() error { return l.InsertJob(ctx, job, lim) }, nil},
		{"a job where none may be", func() error {
			j := job
			j.ID = "2"
			return l.InsertJob(ctx, j, status.JobLimits{PerOwner: 0, Total: 9})
		}, nil},
		{"a job nobody has started", func() error {
			j := job
			j.ID, j.Rev = "2", 9
			return l.PutJob(ctx, j)
		}, nil},
		{"an older state of a job", func() error {
			j := job
			j.Rev--
			return l.PutJob(ctx, j)
		}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := library{l.Store, t}
			select {
			case <-l.WorkReady():
			default:
			}
			before := l.all()
			err := c.call()
			if err == nil || c.want != nil && !errors.Is(err, c.want) {
				t.Errorf("answered %v, want a refusal (%v)", err, c.want)
			}
			if err != nil && strings.Contains(err.Error(), hostile) {
				t.Errorf("the refusal says what it was given: %v", err)
			}
			l.same("a refused call", before)
			select {
			case <-l.WorkReady():
				t.Error("a refused call wakes the search")
			default:
			}
		})
	}
}

// TestFailedSaves: a write that ends, or a lock on the episodes of one file, is
// stored whole or not at all. What the disk refused can be done again.
func TestFailedSaves(t *testing.T) {
	disk := fmt.Errorf("%w", sqlitestore.ErrFull)
	double := func(t *testing.T) (library, InstanceID) {
		l := newLibrary(t, "sonarr")
		l.recount(policyOf(t, "en"))
		l.report("sonarr", series("x", 1), ep("1", 1, a), ep("2", 2, a))
		return l, l.video(a)
	}
	both := []string{"tvdb-1 1x1 en", "tvdb-1 1x2 en"}
	for _, c := range []struct {
		name   string
		before func(l library, id InstanceID)
		call   func(l library, id InstanceID) error
		locks  []string // once the disk takes it
		ours   []string
	}{
		{"a delivery", func(l library, _ InstanceID) {
			d := l.delivery(a, "a.en.srt", 1, key(l.t, "tvdb-1", 1), key(l.t, "tvdb-1", 2))
			d.Record.Locked = true
			l.must(l.BeginDeliver(l.t.Context(), a, d))
		}, func(l library, id InstanceID) error { return l.EndDeliver(l.t.Context(), id, "a.en.srt", true) }, both, []string{"a.en.srt"}},
		{"a retime", func(l library, id InstanceID) {
			mine := cues(l.t, "mine")
			l.must(l.BeginRetime(l.t.Context(), a, timed(id, "a.en.srt"), &mine))
		}, func(l library, id InstanceID) error { return l.EndRetime(l.t.Context(), id, "a.en.srt", true) }, both, []string{"a.en.srt"}},
		{"a removal", func(l library, id InstanceID) {
			l.delivered(a, "a.en.srt", 1, key(l.t, "tvdb-1", 1))
			l.must(errors.Join(l.PutEmbedded(l.t.Context(), id, VideoProbe{Stamp: stamp}), l.PutExternal(l.t.Context(), id, nil), l.SetLock(l.t.Context(), id, tag("en"), language.Standard, true)))
			l.must(l.BeginDelete(l.t.Context(), a, id, "a.en.srt", [32]byte{1}))
		}, func(l library, id InstanceID) error { return l.EndDelete(l.t.Context(), id, "a.en.srt", true) }, nil, nil},
		{"a lock", func(l library, _ InstanceID) { l.delivered(a, "a.en.srt", 1, key(l.t, "tvdb-1", 1)) }, func(l library, id InstanceID) error {
			return l.SetLock(l.t.Context(), id, tag("en"), language.Standard, true)
		}, both, []string{"a.en.srt"}},
		{"the end of a lock", func(l library, id InstanceID) {
			l.delivered(a, "a.en.srt", 1, key(l.t, "tvdb-1", 1))
			l.must(l.SetLock(l.t.Context(), id, tag("en"), language.Standard, true))
		}, func(l library, id InstanceID) error {
			return l.SetLock(l.t.Context(), id, tag("en"), language.Standard, false)
		}, nil, []string{"a.en.srt"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			l, id := double(t)
			c.before(l, id)
			before := l.all()
			undo := storetest.RefuseSaves(t, l.db.DB, disk)
			if err := c.call(l, id); !errors.Is(err, ErrCommit) {
				t.Errorf("on a full disk: %v, want ErrCommit", err)
			}
			undo()
			l.same("a save the disk refused", before)
			l.must(c.call(l, id))
			if got := l.locks(); !slices.Equal(got, c.locks) {
				t.Errorf("done again: locks %q, want %q", got, c.locks)
			}
			if got := l.texts("select name from subtitles"); !slices.Equal(got, c.ours) {
				t.Errorf("done again: ours %q, want %q", got, c.ours)
			}
			if ws, err := l.PendingWrites(t.Context()); len(ws) > 0 || err != nil {
				t.Errorf("done again: unfinished %+v, %v", ws, err)
			}
		})
	}
}

// TestFailedSaveIsLogged: what the disk refused stands in the log once, with what was
// to be done and why. A refusal of ours is no fault of the disk and stands nowhere.
func TestFailedSaveIsLogged(t *testing.T) {
	l := writing(t)
	ctx := t.Context()
	logs := capture.Default(t)
	if err := l.DropCursor(ctx, "sonarr"); err != nil {
		t.Fatal(err)
	}
	if err := l.SetLock(ctx, l.video(a), tag("fr"), language.Standard, true); err == nil {
		t.Fatal("a lock nobody asks for is set")
	}
	if n := logs.Len(); n != 0 {
		t.Errorf("a save and a refusal wrote %d lines", n)
	}
	undo := storetest.RefuseSaves(t, l.db.DB, fmt.Errorf("made-up words of SQLite: %w", sqlitestore.ErrFull))
	if err := l.DropCursor(ctx, "sonarr"); err == nil {
		t.Fatal("a full disk takes a save")
	}
	undo()
	if n := logs.CountLevel(slog.LevelError, ""); n != 1 || logs.Len() != 1 {
		t.Errorf("%d errors in %d lines, want one", n, logs.Len())
	}
	for key, want := range map[capture.AttrName]string{"op": "ask for a whole read", "error": "the disk is full"} {
		if got, _ := logs.AttrValue("", key); got != want {
			t.Errorf("%s is %q, want %q", key, got, want)
		}
	}
}

// TestEndedTwice: the end of a write that has ended already, as a new start may send it,
// writes nothing and tells nobody.
func TestEndedTwice(t *testing.T) {
	l := writing(t)
	ctx := t.Context()
	id, mine := l.video(a), cues(t, "mine")
	ends := map[string]func(landed bool) error{
		"a delivery": func(landed bool) error { return l.EndDeliver(ctx, id, "a.en.srt", landed) },
		"a retime":   func(landed bool) error { return l.EndRetime(ctx, id, "mine.srt", landed) },
		"a removal":  func(landed bool) error { return l.EndDelete(ctx, id, "gone.srt", landed) },
	}
	l.must(errors.Join(l.BeginDeliver(ctx, a, l.delivery(a, "a.en.srt", 1, key(t, "tvdb-1", 1))),
		l.BeginRetime(ctx, a, timed(id, "mine.srt"), &mine), l.BeginDelete(ctx, a, id, "gone.srt", [32]byte{})))
	for _, end := range ends {
		l.must(end(true))
	}
	before := l.all()
	stop := l.OnWritten(func(roots []media.RootKey, videos []string) { t.Errorf("told of %v, %v", roots, videos) })
	defer stop()
	for what, end := range ends {
		for _, landed := range []bool{true, false} {
			if err := end(landed); err != nil {
				t.Errorf("%s ended again: %v", what, err)
			}
		}
	}
	l.same("the end of what has ended", before)
}
