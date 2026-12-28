package statedb

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/cplieger/go/sqlitestore/storetest"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/status"
)

func cursorAt(t *testing.T, s string) mediasource.Cursor {
	t.Helper()
	var c mediasource.Cursor
	if err := c.UnmarshalBinary([]byte(s)); err != nil {
		t.Fatal(err)
	}
	return c
}

// TestAnotherInstallWithoutCursor: a source without a place in its changes, as after a
// restore, is still known by its own id, and nothing is saved or asked for by the
// numbers of the one before.
func TestAnotherInstallWithoutCursor(t *testing.T) {
	l := writing(t)
	ctx := t.Context()
	e1 := key(t, "tvdb-1", 1)
	for _, id := range []string{"i", "i"} {
		if other, err := l.ConfirmScope(ctx, "sonarr", 0, id); other || err != nil {
			t.Fatalf("the same install: %v, %v", other, err)
		}
	}
	l.must(l.BeginRead("sonarr", Scope{Titles: []mediasource.NativeRef{}}).End(ctx, End{}))
	l.exec("update sources set read_whole = 1")
	if got, err := l.RootTargets(ctx, e1.Root()); len(got) != 1 || err != nil {
		t.Fatalf("targets %+v, %v; want the series", got, err)
	}
	if other, err := l.ConfirmScope(ctx, "sonarr", 0, "j"); !other || err != nil {
		t.Fatalf("another install: %v, %v", other, err)
	}
	l.exec("update sources set read_whole = 1")
	if got, err := l.RootTargets(ctx, e1.Root()); len(got) > 0 || err != nil {
		t.Errorf("asked for by the old number: %+v, %v", got, err)
	}
	if err := l.BeginDeliver(ctx, a, l.delivery(a, "a.en.srt", 1, e1)); !errors.Is(err, ErrKeyHeld) {
		t.Errorf("a save for a title not read again: %v, want ErrKeyHeld", err)
	}
	if other, err := l.ConfirmScope(ctx, "sonarr", 0, "j"); other || err != nil {
		t.Errorf("the new one again: %v, %v", other, err)
	}
	l.report("sonarr", series("x", 1), ep("1", 1, a), ep("2", 2, b))
	l.must(l.BeginDeliver(ctx, a, l.delivery(a, "a.en.srt", 1, e1)))
}

func TestSourceConditions(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "sonarr")
	l.report("sonarr", series("one", 7), ep("3", 1, a))
	l.report("sonarr", series("two", 7), ep("4", 1, b))
	dvd := series("dvd", 8)
	dvd.Order = mediasource.Order{ID: "dvd", Catalogue: "dvd"}
	l.report("sonarr", dvd, ep("5", 1, c))
	l.report("sonarr", series("off", 9), ep("6", 1, "/tv/6.mkv"))
	off := series("off", 9)
	off.Outcome = mediasource.Outcome{Preserved: true, Cause: &mediasource.SourceError{Cause: mediasource.Unauthorized}}
	l.report("sonarr", off, ep("6", 1, "/tv/6.mkv"))
	got, err := l.SourceConditions(ctx, "sonarr")
	want := StoredConditions{Conflicts: 1, Preserved: []PreservedRoot{{Title: "Series off", Root: off.Native, Cause: mediasource.Unauthorized, Scheme: media.TVDB}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%+v, %v; want %+v", got, err, want)
	}
	again, err := l.RereadRoots(ctx, "sonarr", media.TVDB)
	if err != nil || !slices.Equal(again, []mediasource.NativeRef{dvd.Native, off.Native}) {
		t.Errorf("read again %+v, %v", again, err)
	}
	if again, err = l.RereadRoots(ctx, "sonarr", media.TMDB); err != nil || len(again) > 0 {
		t.Errorf("for another catalogue %+v, %v", again, err)
	}
}

func TestRootEvidence(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "sonarr")
	x := series("x", 1)
	reading := mediasource.SeriesEvidence{
		Catalogue: mediasource.Catalogue{Scheme: media.TVDB, ID: 1, Fetched: time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC), Episodes: []mediasource.CatalogueEpisode{{ID: 5, Season: 1, Episode: 1}}},
		Titles:    []mediasource.TitleSet{{Language: "eng", Titles: []mediasource.EpisodeTitle{{ID: 5, Title: "Pilot"}}}},
	}
	x.Evidence = &mediasource.RootEvidence{Bound: reading, Held: &reading}
	l.report("sonarr", x, ep("1", 1, a))
	if got, found, err := l.RootEvidence(ctx, "sonarr", x.Native); !found || err != nil || !reflect.DeepEqual(got, *x.Evidence) {
		t.Errorf("read back %+v, %v, %v; want %+v", got, found, err, *x.Evidence)
	}
	other := x
	other.External.TVDB = 2
	if _, err := l.Store.report(ctx, "sonarr", 0, &other, nil, 0); err == nil {
		t.Error("the lists of another series are stored")
	}
	x.Evidence, x.Year = nil, 2020
	l.report("sonarr", x, ep("1", 1, a))
	if _, found, err := l.RootEvidence(ctx, "sonarr", x.Native); found || err != nil {
		t.Errorf("after a report without them: %v, %v", found, err)
	}
}

func TestJobs(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	at := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	lim := status.JobLimits{PerOwner: 2, Total: 3}
	job := func(id string, owner int64) status.Job {
		return status.Job{ID: status.JobID(id), Owner: owner, Rev: 1, Kind: status.Scan, State: status.Queued, Started: at, Source: "sonarr", Total: 3}
	}
	insert := func(j status.Job) error { return s.InsertJob(ctx, j, lim) }
	first := job("1", 1)
	if err := insert(first); err != nil {
		t.Fatal(err)
	}
	if got, found, err := s.GetJob(ctx, "1"); err != nil || !found || !reflect.DeepEqual(got, first) {
		t.Fatalf("new: %+v, %v, %v; want %+v", got, found, err, first)
	}
	if err := insert(job("2", 1)); err != nil {
		t.Fatal(err)
	}
	if err := insert(job("3", 1)); !errors.Is(err, status.ErrJobCapacity) {
		t.Errorf("a third while two run: %v", err)
	}
	done := first
	done.State, done.Outcome, done.Ended, done.Rev = status.Done, status.Succeeded, at.Add(time.Minute), 2
	if err := s.PutJob(ctx, done); err != nil {
		t.Fatal(err)
	}
	if err := s.PutJob(ctx, done); err == nil {
		t.Error("the same revision is stored again")
	}
	if got, found, err := s.GetJob(ctx, "1"); err != nil || !found || !reflect.DeepEqual(got, done) {
		t.Errorf("read back %+v, %v, %v; want %+v", got, found, err, done)
	}
	if err := insert(job("3", 1)); err != nil {
		t.Errorf("a third once one has ended: %v", err)
	}
	if _, found, err := s.GetJob(ctx, "1"); found || err != nil {
		t.Errorf("the ended one is still there: %v, %v", found, err)
	}
	if err := insert(job("4", 2)); err != nil {
		t.Fatal(err)
	}
	if err := insert(job("5", 3)); !errors.Is(err, status.ErrJobCapacity) {
		t.Errorf("more than all people may have: %v", err)
	}
	if err := insert(job("6", status.SystemOwner)); err != nil {
		t.Errorf("the schedule's own: %v", err)
	}
	left, err := s.UnfinishedJobs(ctx)
	if err != nil || len(left) != 4 {
		t.Errorf("unfinished %d, %v; want 4", len(left), err)
	}
	end := left[0]
	end.State, end.Ended, end.Rev = status.Done, at, 9
	if err := s.PutJob(ctx, end); err != nil {
		t.Fatal(err)
	}
	if n, err := s.DeleteJobsEndedBefore(ctx, at.Add(time.Second)); n != 1 || err != nil {
		t.Errorf("deleted %d, %v; want 1", n, err)
	}
}

func TestBackupAndCheck(t *testing.T) {
	ctx := t.Context()
	l := writing(t)
	l.must(l.db.Backup(ctx, filepath.Join(t.TempDir(), "b.db")))
	in, err := l.Inspect(ctx, true)
	if err != nil || !in.Verified || in.Miscounted != 0 || len(in.Damage) > 0 || in.FileBytes == 0 {
		t.Errorf("%+v, %v; want a sound store", in, err)
	}
	if i := slices.IndexFunc(in.Tables, func(s TableStat) bool { return s.Name == "entries" }); i < 0 || in.Tables[i].Rows != 2 {
		t.Errorf("tables %+v, want 2 entries", in.Tables)
	}
	l.exec("update missing set lacking = 77")
	if in, err := l.Inspect(ctx, true); err != nil || in.Miscounted != 1 {
		t.Errorf("%d wrong, %v; want 1", in.Miscounted, err)
	}
	undo := storetest.RefuseSaves(t, l.db.DB, fmt.Errorf("%w", failed[0]))
	if err := l.DropCursor(ctx, "sonarr"); err == nil || !l.WriteHealth().Failing() || l.WriteHealth().Failures != 1 {
		t.Errorf("a full disk: %v, %+v", err, l.WriteHealth())
	}
	undo()
	if l.must(l.DropCursor(ctx, "sonarr")); l.WriteHealth().Failing() {
		t.Error("still failing after a save")
	}
}
