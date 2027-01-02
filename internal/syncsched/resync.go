package syncsched

import (
	"context"
	"errors"
	"slices"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/timing"
)

// Target is one file of a Resync, in the version its caller saw.
type Target struct {
	Version string
	File    mediawrite.FileRef
}

// ResyncRequest asks for its Files' alignment by Method, MethodReference or
// Audio, for the owner status.Job.Owner names.
type ResyncRequest struct {
	Files  []Target
	Owner  int64
	Method timing.Method
}

// Resync starts one Sync job over 1 to MaxBatch files (more is
// ErrBatchTooLarge). Each file is read at its turn, aligned in the batch class
// as Propose's job aligns it, and applied with Retime only when Verified; a file
// that changed, is refused or does not verify is skipped, and the job's cause is
// the first skip's. One whose media folder is away stays to be done, and the job
// then ends Interrupted. Else it ends Succeeded when every file applied, Partial
// when some did, else Failed; a stop takes effect between files and inside one.
// What the end of the program leaves undone is Resume's.
func (a *Aligner) Resync(ctx context.Context, req ResyncRequest) (status.Job, error) {
	switch {
	case len(req.Files) == 0:
		return status.Job{}, errtext.New("a resync names no file")
	case len(req.Files) > MaxBatch:
		return status.Job{}, errtext.Errorf("%w: %d files, at most %d", ErrBatchTooLarge, len(req.Files), MaxBatch)
	}
	if err := validMethod(req.Method); err != nil {
		return status.Job{}, err
	}
	r := &statedb.Resync{Owner: req.Owner, Audio: req.Method == timing.Audio, Files: make([]statedb.ResyncFile, len(req.Files))}
	for i, f := range req.Files {
		r.Files[i] = statedb.ResyncFile{Name: f.File.Name(), Version: f.Version, Inst: f.File.Inst(), Place: i}
	}
	return a.startResync(ctx, r)
}

// startResync starts r's files, which are stored with their job.
func (a *Aligner) startResync(ctx context.Context, r *statedb.Resync) (status.Job, error) {
	job, st, _, err := a.begin(ctx, status.Job{Kind: status.Sync, Owner: r.Owner, Scope: string(r.Replaces), Total: len(r.Files), Rest: r}, nil)
	if err != nil {
		return job, err
	}
	r.Job = job.ID
	a.start(job, st, func(ctx context.Context, running func()) ending { return a.resync(ctx, r, running) })
	return job, nil
}

// Resume goes on with what the end of the program or a media folder that was
// away left undone, under a new job each, whose scope is the one it goes on
// with. Call it again and again once the media folders are known, never twice at
// a time: one whose folders are all away, or that cannot begin, waits for the
// next call, and the error of the latter is answered. A sync that ended in any other way is
// not gone on with, whatever is still noted of it.
func (a *Aligner) Resume(ctx context.Context) error {
	left, err := a.store.Resyncs(ctx)
	if err != nil {
		return errtext.Errorf("could not read the syncs under way: %w", err)
	}
	var failed []error
	for i := range left {
		if err := a.resume(ctx, &left[i]); err != nil {
			failed = append(failed, errtext.Errorf("could not go on with the sync job %s: %w", errtext.Own(string(left[i].Job)), err))
		}
	}
	return errors.Join(failed...)
}

func (a *Aligner) resume(ctx context.Context, r *statedb.Resync) error {
	was, found, err := a.status.Get(ctx, r.Job)
	switch {
	case err != nil:
		return err
	case found && was.State != status.Done:
		return nil
	case found && was.Outcome != status.Interrupted: // the record of one long ago is gone
		return a.store.ForgetResync(ctx, r.Job)
	}
	if !slices.ContainsFunc(r.Files, func(f statedb.ResyncFile) bool { return !a.writer.Away(ctx, f.Inst) }) {
		return nil
	}
	r.Replaces = r.Job
	job, err := a.startResync(ctx, r)
	if err == nil {
		a.log.Info("sync.job.resumed", "job_id", job.ID, "earlier_job_id", r.Replaces, "files", len(r.Files))
	}
	return err
}

func (a *Aligner) resync(ctx context.Context, r *statedb.Resync, running func()) ending {
	method := timing.MethodReference
	if r.Audio {
		method = timing.Audio
	}
	kept := context.WithoutCancel(ctx)
	applied, done, cause := 0, 0, ""
	for i := range r.Files {
		f := &r.Files[i]
		end := a.resyncFile(ctx, f, r.Owner, method, running)
		synced := end.Result == statedb.ResyncDone
		if ctx.Err() != nil && !synced {
			break
		}
		if !synced && a.writer.Away(ctx, f.Inst) {
			cause = causeRootAway
			continue
		}
		a.noted(r.Job, a.store.Resynced(kept, r.Job, f.Place, end))
		done++
		a.progress(r.Job, done)
		if synced {
			applied++
		} else if cause == "" {
			cause = end.Result
		}
	}
	if ctx.Err() != nil && done < len(r.Files) {
		if errors.Is(context.Cause(ctx), errStopped) {
			a.noted(r.Job, a.store.ForgetResync(kept, r.Job))
		}
		return ending{}
	}
	return resynced(len(r.Files), done, applied, cause)
}

// resynced is how a sync of files ends that got through done of them, all but
// those whose folder is away, and applied some.
func resynced(files, done, applied int, cause string) ending {
	switch {
	case done < files:
		return ending{outcome: status.Interrupted, cause: causeRootAway}
	case applied == files:
		return ending{outcome: status.Succeeded}
	case applied == 0:
		return ending{outcome: status.Failed, cause: cause}
	}
	return ending{outcome: status.Partial, cause: cause}
}

// causeRootAway is the code of mediawrite.ErrRootUnavailable.
const causeRootAway = "media_root_unavailable"

// noted logs that what job has done could not be noted. Resume then reads a file
// again, which it finds changed.
func (a *Aligner) noted(job status.JobID, err error) {
	if err != nil {
		a.log.Warn("sync.job.unrecorded", "detail", "what a sync has done is not noted", "job_id", job, "error", errtext.Line(err), "", errtext.Detail(err))
	}
}

// resyncFile aligns and applies one file and answers how that ended.
func (a *Aligner) resyncFile(ctx context.Context, f *statedb.ResyncFile, owner int64, method timing.Method, running func()) statedb.ResyncEnd {
	// A file skipped before its pass still counts as the job's work.
	defer running()
	skipped := func(cause string) statedb.ResyncEnd { return statedb.ResyncEnd{Result: cause} }
	ref, err := mediawrite.DecodeRef(f.Inst, f.Name)
	if err != nil {
		return skipped(causeOf(err))
	}
	expect, err := a.writer.Expected(ctx, ref, f.Version)
	if err != nil {
		return skipped(causeOf(err))
	}
	timed, err := a.writer.Current(ctx, ref, expect)
	if err != nil {
		return skipped(causeOf(err))
	}
	if method == timing.Audio && timed.Rigid {
		return skipped(causeDifferentCut)
	}
	p := passOf(ref, &timed, method, originBatch, running)
	r, err := a.runPass(ctx, classBatch, &p)
	switch {
	case err != nil:
		return skipped(causeOf(err))
	case r.fit.Method == timing.MethodNone:
		return skipped(emptyCause(&r, method))
	}
	o := r.outcome(decisionOf(&timed))
	end := statedb.ResyncEnd{Result: causeUnverified, OffsetMs: o.OffsetMs, Confidence: o.Confidence}
	if r.verdict != timing.Verified {
		return end
	}
	if _, err := a.writer.Retime(ctx, ref, expect, r.timing, &o, r.video, owner); err != nil {
		return skipped(writeCause(err))
	}
	end.Result = statedb.ResyncDone
	return end
}
