package statedb

import (
	"context"
	"database/sql"

	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/status"
)

// Resync is what a sync of many files has still to do. It is stored with its
// job, as status.Job.Rest, in place of what Replaces had, which it goes on with.
type Resync struct {
	Job, Replaces status.JobID
	Files         []ResyncFile
	Owner         int64
	Audio         bool // against the sound, else against another subtitle
}

// ResyncFile is one file at its Place in the job, in the version its caller saw.
type ResyncFile struct {
	Name    string
	Version string
	Inst    InstanceID
	Place   int
}

// ResyncEnd is how a sync of many files ended for one of them. Result is
// ResyncDone, resyncStopped, resyncContinued for one another job goes on with, or the
// code of what kept it from being saved.
type ResyncEnd struct {
	Result     string
	OffsetMs   int64
	Confidence float64
}

// The results that are no code of a refusal.
const (
	ResyncDone      = "synced"
	resyncStopped   = "stopped"
	resyncContinued = "continued"
)

// ResyncedFile is a file of a sync of many, Result being "" while it is to be done.
type ResyncedFile struct {
	Name string
	Inst InstanceID
	ResyncEnd
}

func keepResync(ctx context.Context, tx *sqlitestore.Tx, job status.JobID, r *Resync) error {
	if err := exec(ctx, tx, "update resync_files set result = ? where job = ? and result = ''", resyncContinued, string(r.Replaces)); err != nil {
		return err
	}
	for i := range r.Files {
		f := &r.Files[i]
		if err := exec(ctx, tx, "insert into resync_files (job, place, owner, audio, video, name, version) values (?, ?, ?, ?, ?, ?, ?)",
			string(job), f.Place, r.Owner, r.Audio, f.Inst, f.Name, f.Version); err != nil {
			return err
		}
	}
	return nil
}

// Resynced notes how job ended at place, where it has nothing more to do.
func (s *Store) Resynced(ctx context.Context, job status.JobID, place int, end ResyncEnd) error {
	return s.save(ctx, "note a synced file", func(ctx context.Context, tx *sqlitestore.Tx) error {
		return exec(ctx, tx, "update resync_files set result = ?, moved = ?, certain = ? where job = ? and place = ?", end.Result, end.OffsetMs, end.Confidence, string(job), place)
	})
}

// ForgetResync notes that job has nothing more to do and was stopped before it was
// through.
func (s *Store) ForgetResync(ctx context.Context, job status.JobID) error {
	return s.save(ctx, "forget the files of a sync", func(ctx context.Context, tx *sqlitestore.Tx) error {
		return exec(ctx, tx, "update resync_files set result = ? where job = ? and result = ''", resyncStopped, string(job))
	})
}

// Resyncs answers what every sync of many files has still to do.
func (s *Store) Resyncs(ctx context.Context) (out []Resync, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error {
		out = nil
		return sqlitestore.Each(ctx, tx, func(rs *sql.Rows) error {
			var r Resync
			var f ResyncFile
			if e := rs.Scan(&r.Job, &r.Owner, &r.Audio, &f.Place, &f.Inst, &f.Name, &f.Version); e != nil {
				return e
			}
			if n := len(out); n == 0 || out[n-1].Job != r.Job {
				out = append(out, r)
			}
			last := &out[len(out)-1]
			last.Files = append(last.Files, f)
			return nil
		}, "select job, owner, audio, place, video, name, version from resync_files where result = '' order by job, place")
	})
	return out, err
}

// ResyncedFiles answers every file of the sync job in its order, for as long as the
// job's record is kept.
func (s *Store) ResyncedFiles(ctx context.Context, job status.JobID) (out []ResyncedFile, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (rerr error) {
		out, rerr = sqlitestore.All(ctx, tx, func(rs *sql.Rows) (f ResyncedFile, err error) {
			return f, rs.Scan(&f.Inst, &f.Name, &f.Result, &f.OffsetMs, &f.Confidence)
		}, "select video, name, result, moved, certain from resync_files where job = ? order by place", string(job))
		return rerr
	})
	return out, err
}
