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
	if _, err := l.Store.report(ctx, "sonarr", 0, &other, nil, 0, nil); err == nil {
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
	done.State, done.Outcome, done.Ended, done.Rev, done.Found = status.Done, status.Succeeded, at.Add(time.Minute), 2, 4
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
	failing := func() (uint64, bool) {
		s, err := l.db.State(ctx)
		l.must(err)
		return s.Failed, !s.FailingSince.IsZero()
	}
	if err := l.DropCursor(ctx, "sonarr"); err == nil {
		t.Error("a full disk takes a save")
	}
	if n, now := failing(); n != 1 || !now {
		t.Errorf("a full disk: %d saves failed, failing %v; want 1, true", n, now)
	}
	undo()
	l.must(l.DropCursor(ctx, "sonarr"))
	if _, now := failing(); now {
		t.Error("still failing after a save")
	}
}

// TestConditionsClear: a title whose order cannot be read is told of with the reason and
// the catalogue, until a report brings it whole, or leaves it out by a tag, or its source
// is gone. What is wrong in another title's row hides none of it.
func TestConditionsClear(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "sonarr", "anime")
	l.recount(policyOf(t, "en"))
	x, rival := series("x", 1), series("rival", 1)
	files := func() []mediasource.Item { return []mediasource.Item{ep("1", 1, a), ep("2", 2, b)} }
	l.report("sonarr", x, files()...)
	l.report("sonarr", series("odd", 9), ep("9", 1, c))
	l.exec(`update titles set facts = '{"Form":1,"Titles":7}' where native = 'odd'`)
	want := func(what string, conflicts int, roots ...PreservedRoot) {
		t.Helper()
		got, err := l.SourceConditions(ctx, "sonarr")
		if err != nil || got.Conflicts != conflicts || !slices.Equal(got.Preserved, roots) {
			t.Errorf("%s: %+v, %v; want %d conflicts and %+v", what, got, err, conflicts, roots)
		}
	}
	unread := func(cause mediasource.Cause, scheme media.Scheme) PreservedRoot {
		r := x
		r.Scheme, r.Outcome = scheme, mediasource.Outcome{Preserved: true}
		if cause != 0 {
			r.Outcome.Cause = &mediasource.SourceError{Cause: cause}
		}
		l.report("sonarr", r, files()...)
		return PreservedRoot{Title: x.Title, Root: x.Native, Cause: cause, Scheme: scheme}
	}
	want("at first", 0)
	for cause := mediasource.Unreachable; cause <= mediasource.Shrunk; cause++ {
		for _, scheme := range []media.Scheme{media.TVDB, media.TMDB, media.IMDb} {
			want(cause.String(), 0, unread(cause, scheme))
		}
	}
	unsaid := unread(0, media.TVDB)
	unsaid.Cause = mediasource.Unreachable
	want("without a reason", 0, unsaid)

	l.report("sonarr", x, files()...)
	want("read whole again", 0)

	unread(mediasource.Unauthorized, media.TVDB)
	left := x
	left.Outcome = mediasource.Outcome{Excluded: true}
	all := append(files(), ep("3", 3, "/tv/X/new.mkv"))
	for i := range all {
		all[i].Excluded = true
	}
	l.report("sonarr", left, all...)
	want("left out by a tag", 0)
	if got := l.texts("select native || ' ' || excluded from entries where native <> '9' order by native"); !slices.Equal(got, []string{"1 1", "2 1"}) {
		t.Errorf("episodes %q, want the two known ones left out and no new one", got)
	}

	l.report("sonarr", x, files()...)
	l.report("sonarr", rival, ep("7", 1, "/tv/7.mkv"))
	want("two titles with one number", 1, unread(mediasource.Unauthorized, media.TVDB))
	l.removed("sonarr")
	want("the source removed", 0)
}

// TestEvidenceOfEachSource: the episode lists a source came with are its own. They go when
// it no longer has the title, names another series or comes without them, and those of
// another source for the same series stay.
func TestEvidenceOfEachSource(t *testing.T) {
	ctx := t.Context()
	reading := func(tvdb uint64, title string) *mediasource.RootEvidence {
		return &mediasource.RootEvidence{Bound: mediasource.SeriesEvidence{
			Catalogue: mediasource.Catalogue{Scheme: media.TVDB, ID: tvdb, Fetched: time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC), Episodes: []mediasource.CatalogueEpisode{{ID: 5, Season: 1, Episode: 1}}},
			Titles:    []mediasource.TitleSet{{Language: "eng", Titles: []mediasource.EpisodeTitle{{ID: 5, Title: title}}}},
		}}
	}
	mine, theirs := series("x", 1), series("x", 1)
	mine.Evidence, theirs.Evidence = reading(1, "Mine"), reading(1, "Theirs")
	corrected, without := series("x", 2), series("x", 1)
	corrected.Evidence = reading(2, "Corrected")
	for what, c := range map[string]struct {
		do   func(l library)
		want *mediasource.RootEvidence
	}{
		"nothing happens":     {func(library) {}, mine.Evidence},
		"the title is gone":   {func(l library) { l.gone(mine) }, nil},
		"the source is gone":  {func(l library) { l.removed("sonarr") }, nil},
		"it is another title": {func(l library) { l.report("sonarr", corrected, ep("1", 1, a)) }, corrected.Evidence},
		"it comes without":    {func(l library) { l.report("sonarr", without, ep("1", 1, a)) }, nil},
	} {
		t.Run(what, func(t *testing.T) {
			l := newLibrary(t, "sonarr", "anime")
			l.recount(policyOf(t, "en"))
			l.report("sonarr", mine, ep("1", 1, a))
			l.report("anime", theirs, ep("1", 1, a))
			c.do(l)
			for src, want := range map[string]*mediasource.RootEvidence{"sonarr": c.want, "anime": theirs.Evidence} {
				got, found, err := l.RootEvidence(ctx, media.SourceID(src), mine.Native)
				if err != nil || found != (want != nil) || want != nil && !reflect.DeepEqual(got, *want) {
					t.Errorf("%s has %+v, %v, %v; want %+v", src, got, found, err, want)
				}
			}
		})
	}
}

// TestDoubtOutlivesAStart: a source with another key is asked for nothing by its numbers,
// also after a new start, until it has said which install it is. The same one goes on; of
// another one the place in its changes is forgotten and its titles are read again first.
func TestDoubtOutlivesAStart(t *testing.T) {
	ctx := t.Context()
	root := key(t, "tvdb-1", 1).Root()
	anime := RootTarget{Source: "anime", Root: series("y", 1).Native, VideoPaths: []string{a}}
	sonarr := RootTarget{Source: "sonarr", Root: series("x", 1).Native, VideoPaths: []string{a, b}}
	for install, c := range map[string]struct {
		other bool
		want  []RootTarget
	}{"the same": {false, []RootTarget{anime, sonarr}}, "another": {true, []RootTarget{anime}}} {
		t.Run(install, func(t *testing.T) {
			l := writing(t)
			l.report("anime", series("y", 1), ep("9", 1, a))
			targets := func(what string, want ...RootTarget) {
				t.Helper()
				if got, err := l.RootTargets(ctx, root); err != nil || !reflect.DeepEqual(got, want) {
					t.Errorf("%s: %+v, %v; want %+v", what, got, err, want)
				}
			}
			at := &Cursor{Proof: "the same", Kinds: []media.Kind{media.Episode}, Position: cursorAt(t, "7")}
			l.must(l.BeginRead("sonarr", Scope{Kinds: []media.Kind{media.Movie}}).End(ctx, End{Whole: true, Cursor: at}))
			l.must(l.BeginRead("anime", Scope{Kinds: []media.Kind{media.Movie}}).End(ctx, End{Whole: true}))
			targets("both known", anime, sonarr)
			l.must(l.edit("sonarr", otherKey))
			targets("another key", anime)
			l = l.reopened()
			targets("another key and a new start", anime)
			other, err := l.ConfirmScope(ctx, "sonarr", 0, install)
			if err != nil || other != c.other {
				t.Errorf("another install: %v, %v; want %v", other, err, c.other)
			}
			targets("it has said who it is", c.want...)
			if _, found, err := l.SourceCursor(ctx, "sonarr"); err != nil || found == c.other {
				t.Errorf("its place in the changes is known: %v, %v", found, err)
			}
		})
	}
}

// TestEndedJobs: the last to end comes first, each condition narrows the list, and a page
// goes on where the one before stopped.
func TestEndedJobs(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	at := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	put := func(id string, kind status.Kind, src media.SourceID, outcome status.Outcome, minute int) {
		j := status.Job{ID: status.JobID(id), Rev: 1, Kind: kind, State: status.Queued, Started: at, Source: src}
		if err := s.InsertJob(ctx, j, status.DefaultLimits); err != nil {
			t.Fatal(err)
		}
		if outcome == status.None {
			return
		}
		j.Rev, j.State, j.Outcome, j.Ended = 2, status.Done, outcome, at.Add(time.Duration(minute)*time.Minute)
		if err := s.PutJob(ctx, j); err != nil {
			t.Fatal(err)
		}
	}
	put("1", status.Scan, "sonarr", status.Succeeded, 5)
	put("2", status.Scan, "radarr", status.Failed, 2)
	put("3", status.Backup, "", status.Succeeded, 3)
	put("4", status.Import, "sonarr", status.Failed, 2)
	put("5", status.Scan, "sonarr", status.None, 0)
	list := func(f JobFilter, from From, limit int) (ids string, p Page[status.Job]) {
		p, err := s.EndedJobs(ctx, f, from, limit)
		if err != nil {
			t.Fatal(err)
		}
		for i := range p.Rows {
			ids += string(p.Rows[i].ID)
		}
		return ids, p
	}
	for want, f := range map[string]JobFilter{
		"1342": {}, "12": {Kinds: []status.Kind{status.Scan}}, "132": {Kinds: []status.Kind{status.Scan, status.Backup}},
		"14": {Source: "sonarr"}, "42": {Outcome: new(status.Failed)}, "4": {Source: "sonarr", Outcome: new(status.Failed)}, "": {Outcome: new(status.None)},
	} {
		if got, _ := list(f, From{}, 10); got != want {
			t.Errorf("%+v: %q, want %q", f, got, want)
		}
	}
	first, p := list(JobFilter{}, From{}, 3)
	next, _ := p.Next()
	if second, _ := list(JobFilter{}, next, 3); first+"/"+second != "134/2" || p.Total != 4 {
		t.Errorf("two pages: %s/%s of %d, want 134/2 of 4", first, second, p.Total)
	}
}

// TestJobsAtTheirEdges: a job that has made room or was cleared away does not come back by
// a late report of it. Of the ended ones the one that ended first makes room, whenever it
// began, and a clearing keeps the one that ended at that very moment.
func TestJobsAtTheirEdges(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	at := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	lim := status.JobLimits{PerOwner: 3, Total: 9}
	job := func(id string) status.Job {
		return status.Job{ID: status.JobID(id), Owner: 1, Rev: 1, Kind: status.Scan, State: status.Running, Started: at}
	}
	there := func(what string, want ...string) {
		t.Helper()
		var got []string
		for _, id := range []string{"1", "2", "3", "4"} {
			if _, found, err := s.GetJob(ctx, status.JobID(id)); err != nil {
				t.Fatal(err)
			} else if found {
				got = append(got, id)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: jobs %q, want %q", what, got, want)
		}
	}
	end := func(id string, after time.Duration) status.Job {
		j := job(id)
		j.State, j.Outcome, j.Ended, j.Rev = status.Done, status.Succeeded, at.Add(after), 2
		return j
	}
	for _, id := range []string{"1", "2", "3"} {
		if err := s.InsertJob(ctx, job(id), lim); err != nil {
			t.Fatal(err)
		}
	}
	for id, after := range map[string]time.Duration{"1": 3 * time.Millisecond, "2": time.Millisecond, "3": 2 * time.Millisecond} {
		if err := s.PutJob(ctx, end(id, after)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.InsertJob(ctx, job("4"), lim); err != nil {
		t.Fatal(err)
	}
	there("a fourth", "1", "3", "4")
	if n, err := s.DeleteJobsEndedBefore(ctx, at.Add(3*time.Millisecond)); n != 1 || err != nil {
		t.Errorf("cleared %d, %v; want the one that ended before", n, err)
	}
	there("a clearing", "1", "4")
	for _, id := range []string{"2", "3"} {
		late := end(id, time.Hour)
		late.Rev = 9
		if err := s.PutJob(ctx, late); err == nil {
			t.Errorf("job %s, which is gone, is stored again", id)
		}
	}
	there("late reports", "1", "4")
}

// TestSitesSwitchedOff: a site keeps its newest stop, and no other site's changes with it.
func TestSitesSwitchedOff(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	at := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	want := map[string]CredentialDisable{"p": {At: at.Add(time.Hour), Provider: "p", Fingerprint: "second", Reason: "403"}, "q": {At: at, Provider: "q", Fingerprint: "first", Reason: "401"}}
	check := func(what string) {
		t.Helper()
		for _, site := range []string{"p", "q", "r"} {
			if got, found, err := s.CredentialDisable(ctx, site); err != nil || got != want[site] || found != (want[site] != CredentialDisable{}) {
				t.Errorf("%s: %s is %+v, %v, %v; want %+v", what, site, got, found, err, want[site])
			}
		}
	}
	if err := errors.Join(s.PutCredentialDisable(ctx, CredentialDisable{At: at, Provider: "p", Fingerprint: "first", Reason: "401"}), s.PutCredentialDisable(ctx, want["q"]), s.PutCredentialDisable(ctx, want["p"])); err != nil {
		t.Fatal(err)
	}
	check("stopped again")
	if err := errors.Join(s.DeleteCredentialDisable(ctx, "r"), s.DeleteCredentialDisable(ctx, "p")); err != nil {
		t.Fatal(err)
	}
	delete(want, "p")
	check("one switched on")
}
