package syncsched_test

import (
	"testing"

	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/subsync/ffmpeg/ffmpegtest"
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
	for r.left(t) != 2 {
		<-r.status.Changed()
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
	if j := r.wait(t, next); !ended(&j, status.Partial, "stale_version") || j.Total != 2 || j.Done != 2 || j.Owner != owner {
		t.Errorf("the job after the restart: %+v, want Partial with one changed file, 2 of 2", j)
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
	if n := r.left(t); n != 1 {
		t.Errorf("%d files are left, want 1", n)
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
	// The save that forgets the files failed: they are still noted.
	all := statedb.Resync{Job: job.ID, Owner: owner, Files: []statedb.ResyncFile{{Name: f.File.Name(), Version: f.Expect.Version(), Inst: r.inst}}}
	if err := r.store.KeepResync(t.Context(), &all, ""); err != nil {
		t.Fatal(err)
	}
	r.stopRun()
	if n := r.goOn(t); n != 0 || r.left(t) != 0 {
		t.Errorf("%d jobs go on with %d files left, want none and none", n, r.left(t))
	}
}
