package syncsched_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/subsync/ffmpeg/ffmpegtest"
	"github.com/cplieger/subflux/internal/syncsched"
	"github.com/cplieger/subflux/internal/timing"
)

// begun waits until job id runs.
func (r *rig) begun(t *testing.T, id status.JobID) {
	t.Helper()
	for {
		changed := r.status.Changed()
		if j, _, err := r.status.Get(t.Context(), id); err != nil {
			t.Fatal(err)
		} else if j.State == status.Running {
			return
		}
		<-changed
	}
}

// left is how many files of syncs are still noted.
func (r *rig) left(t *testing.T) (n int) {
	t.Helper()
	all, err := r.store.Resyncs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for i := range all {
		n += len(all[i].Files)
	}
	return n
}

// TestResumeGoesOnWithWhatIsLeft: the program ends while the second of three
// files runs. The next start does that one and the third under a new job, and
// leaves the one alone that changed in between.
func TestResumeGoesOnWithWhatIsLeft(t *testing.T) {
	video := episode(42, 150)
	r := newRig(t)
	first := r.subtitle(t, "Show S01E01.en.srt", []byte("no cues")) // skipped before it runs
	second := r.subtitle(t, "Show S01E01.fr.srt", srt(shifted(video, 900)))
	third := r.subtitle(t, "Show S01E01.de.srt", srt(shifted(video, -700)))
	ffmpegtest.UseFor(t, ffmpegtest.Probe, "hang")
	job, err := r.a.Resync(t.Context(), resyncOf(first, second, third))
	if err != nil {
		t.Fatal(err)
	}
	r.begun(t, job.ID)
	for changed := r.status.Changed(); r.left(t) != 2; changed = r.status.Changed() {
		<-changed
	}
	r.stopRun()
	if j := r.wait(t, job.ID); !ended(&j, status.Interrupted, "") || j.Done != 1 {
		t.Fatalf("the job at the end of the program: %+v, want Interrupted, 1 done", j)
	}
	if n := r.left(t); n != 2 {
		t.Fatalf("%d files are left, want 2", n)
	}
	r.subtitle(t, "Show S01E01.fr.srt", srt(shifted(video, 4_000)))
	withReference(t, map[int][]byte{2: srt(video)}, japanese)
	r.again(t)
	if err := r.a.Resume(t.Context()); err != nil {
		t.Fatal(err)
	}
	var next status.JobID
	for _, j := range snapshotJobs(r) {
		if j.ID != job.ID {
			next = j.ID
		}
	}
	if j := r.wait(t, next); j.Scope != string(job.ID) || !ended(&j, status.Partial, "stale_version") || j.Total != 2 || j.Done != 2 || j.Owner != owner {
		t.Errorf("the job after the restart: %+v, want Partial with one changed file, 2 of 2, the first job as scope", j)
	}
	var results []string
	for _, id := range []status.JobID{job.ID, next} {
		files, err := r.store.ResyncedFiles(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			results = append(results, f.Result)
		}
	}
	if want := []string{"continued", "continued", "stale_version", "synced"}; !slices.Equal(results[1:], want) {
		t.Errorf("the files of the two jobs ended %q, want %q after the first", results, want)
	}
	if got, _ := r.current(t, third); got.Timing != (timing.Shift{Ms: 700}) {
		t.Errorf("the third file's timing %#v, want Shift{700}", got.Timing)
	}
	if n := r.left(t); n != 0 {
		t.Errorf("%d files are left, want none", n)
	}
}

// goOn has a new start of the program go on, twice, and answers how many jobs
// it began.
func (r *rig) goOn(t *testing.T) int {
	t.Helper()
	before := len(snapshotJobs(r))
	r.again(t)
	for range 2 {
		if err := r.a.Resume(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	return len(snapshotJobs(r)) - before
}

func TestResumeTwiceStartsOnce(t *testing.T) {
	r := newRig(t)
	f := hung(t, r)
	job, err := r.a.Resync(t.Context(), resyncOf(f))
	if err != nil {
		t.Fatal(err)
	}
	r.begun(t, job.ID)
	r.stopRun()
	if n := r.goOn(t); n != 1 {
		t.Errorf("%d jobs go on, want 1", n)
	}
}

// TestResyncWaitsForAFolderThatIsAway: a share that is not mounted costs no
// file its turn.
func TestResyncWaitsForAFolderThatIsAway(t *testing.T) {
	r := newRig(t, func(s *rigSetup) { s.empty = true })
	ref, err := mediawrite.DecodeRef(r.inst, "Show S01E01.en.srt")
	if err != nil {
		t.Fatal(err)
	}
	job := r.resync(t, timing.MethodReference, target{File: ref, Expect: mediawrite.Expectation{SHA256: [32]byte{1}}})
	if !ended(&job, status.Interrupted, "media_root_unavailable") {
		t.Errorf("the job: %+v, want Interrupted, media_root_unavailable", job)
	}
	if n := r.left(t); n != 1 || job.Done != 0 {
		t.Errorf("%d files are left with %d done, want 1 and 0", n, job.Done)
	}
}

// TestStoppedResyncIsNotResumed: what a person stopped stays stopped.
func TestStoppedResyncIsNotResumed(t *testing.T) {
	r := newRig(t)
	f := hung(t, r)
	job, err := r.a.Resync(t.Context(), resyncOf(f, f))
	if err != nil {
		t.Fatal(err)
	}
	r.begun(t, job.ID)
	if err := r.status.Cancel(job.ID, status.Caller{Owner: owner}); err != nil {
		t.Fatal(err)
	}
	if j := r.wait(t, job.ID); !ended(&j, status.Cancelled, "") {
		t.Errorf("the job: %+v, want Cancelled", j)
	}
	if n := r.left(t); n != 0 {
		t.Errorf("%d files are left, want none", n)
	}
	r.stopRun()
	// The save that forgets the files failed: they are still noted, under a job
	// that was stopped.
	if _, err := r.status.Begin(t.Context(), status.Job{Kind: status.Sync, Owner: owner, Rest: restOf(f)}, nil); err != nil {
		t.Fatal(err)
	}
	for _, j := range snapshotJobs(r) {
		r.status.Update(j.ID, func(j *status.Job) { j.State, j.Outcome = status.Done, status.Cancelled })
	}
	if n := r.left(t); n != 1 {
		t.Fatalf("%d files are noted, want 1", n)
	}
	if n := r.goOn(t); n != 0 || r.left(t) != 0 {
		t.Errorf("%d jobs go on with %d files left, want none and none", n, r.left(t))
	}
}

func restOf(files ...target) *statedb.Resync {
	r := &statedb.Resync{Owner: owner}
	for i, f := range files {
		r.Files = append(r.Files, statedb.ResyncFile{Name: f.File.Name(), Version: f.Expect.Version(), Inst: f.File.Inst(), Place: i})
	}
	return r
}

// TestResyncSeesAFolderGo: the share goes away while a sync runs, which no
// probe has noticed yet. No file loses its turn.
func TestResyncSeesAFolderGo(t *testing.T) {
	r := newRig(t)
	f := r.subtitle(t, "Show S01E01.en.srt", srt(episode(42, 50)))
	g := r.subtitle(t, "Show S01E01.fr.srt", srt(episode(43, 50)))
	if err := os.Rename(filepath.Dir(r.video), filepath.Join(t.TempDir(), "gone")); err != nil {
		t.Fatal(err)
	}
	job := r.resync(t, timing.MethodReference, f, g)
	if !ended(&job, status.Interrupted, "media_root_unavailable") || r.left(t) != 2 {
		t.Errorf("the job: %+v with %d files left, want Interrupted, media_root_unavailable, 2 left", job, r.left(t))
	}
}

// TestResumeAfterDays: the record of the job is long gone, its files are not.
func TestResumeAfterDays(t *testing.T) {
	r := newRig(t)
	f := hung(t, r)
	job, err := r.a.Resync(t.Context(), resyncOf(f))
	if err != nil {
		t.Fatal(err)
	}
	r.begun(t, job.ID)
	r.stopRun()
	r.wait(t, job.ID)
	if n, err := r.store.DeleteJobsEndedBefore(t.Context(), time.Now().Add(time.Hour)); err != nil || n != 1 {
		t.Fatalf("%d records deleted, %v; want 1", n, err)
	}
	if r.status, err = status.New(t.Context(), r.store); err != nil {
		t.Fatal(err)
	}
	r.deps.Status = r.status
	if n := r.goOn(t); n != 1 {
		t.Errorf("%d jobs go on, want 1", n)
	}
}

// TestResumeGoesPastOneThatCannotBegin: one person's full quota holds up nobody
// else.
func TestResumeGoesPastOneThatCannotBegin(t *testing.T) {
	r := newRig(t)
	f := hung(t, r)
	r.stopRun()
	for i := range syncsched.MaxQueuedPerOwner + 3 {
		rest := restOf(f)
		if i == 0 {
			rest.Owner = owner + 1
		}
		if _, err := r.status.Begin(t.Context(), status.Job{Kind: status.Sync, Owner: rest.Owner, Rest: rest}, nil); err != nil {
			t.Fatal(err)
		}
	}
	var err error
	if r.status, err = status.New(t.Context(), r.store); err != nil { // the next start: they read Interrupted
		t.Fatal(err)
	}
	r.deps.Status = r.status
	r.again(t)
	if err := r.a.Resume(t.Context()); !errors.Is(err, syncsched.ErrSyncCapacity) {
		t.Errorf("Resume = %v, want ErrSyncCapacity for those past the quota", err)
	}
	running := map[int64]int{}
	for _, j := range snapshotJobs(r) {
		if j.State != status.Done {
			running[j.Owner]++
		}
	}
	if running[owner] != syncsched.MaxQueuedPerOwner || running[owner+1] != 1 {
		t.Errorf("jobs under way %v, want %d and 1", running, syncsched.MaxQueuedPerOwner)
	}
}
