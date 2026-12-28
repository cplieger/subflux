package statedb

import (
	"context"
	"database/sql"

	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/status"
)

// Resync is what a sync of many files has still to do.
type Resync struct {
	Job   status.JobID
	Files []ResyncFile
	Owner int64
	Audio bool // against the sound, else against another subtitle
}

// ResyncFile is one file at its Place in the job, in the version its caller saw.
type ResyncFile struct {
	Name    string
	Version string
	Inst    InstanceID
	Place   int
}

// KeepResync notes what r has to do, in place of what replaced had, which it
// goes on with; "" for none.
func (s *Store) KeepResync(ctx context.Context, r *Resync, replaced status.JobID) error {
	return s.save(ctx, "note the files of a sync", func(ctx context.Context, tx *sqlitestore.Tx) error {
		if err := exec(ctx, tx, "delete from resync_files where job = ?", string(replaced)); err != nil {
			return err
		}
		for i := range r.Files {
			f := &r.Files[i]
			if err := exec(ctx, tx, "insert into resync_files (job, place, owner, audio, video, name, version) values (?, ?, ?, ?, ?, ?, ?)",
				string(r.Job), f.Place, r.Owner, r.Audio, f.Inst, f.Name, f.Version); err != nil {
				return err
			}
		}
		return nil
	})
}

// Resynced notes that job has nothing more to do at place.
func (s *Store) Resynced(ctx context.Context, job status.JobID, place int) error {
	return s.save(ctx, "note a synced file", func(ctx context.Context, tx *sqlitestore.Tx) error {
		return exec(ctx, tx, "delete from resync_files where job = ? and place = ?", string(job), place)
	})
}

// ForgetResync notes that job has nothing more to do.
func (s *Store) ForgetResync(ctx context.Context, job status.JobID) error {
	return s.save(ctx, "forget the files of a sync", func(ctx context.Context, tx *sqlitestore.Tx) error {
		return exec(ctx, tx, "delete from resync_files where job = ?", string(job))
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
		}, "select job, owner, audio, place, video, name, version from resync_files order by job, place")
	})
	return out, err
}
