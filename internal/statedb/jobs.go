package statedb

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/storewire"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/status"
)

var _ status.Persister = (*Store)(nil)

// jobFacts is a status.Job as JSON, less its id. The numbers are status's.
type jobFacts struct {
	Form                 int
	Started, Ended       time.Time    `json:",omitzero"`
	Scope, Source, Phase string       `json:",omitempty"`
	Cause                status.Cause `json:",omitzero"`
	Owner                int64
	Done, Total          int
	Found                int `json:",omitempty"`
	Rev                  uint64
	Kind, State, Outcome uint8
	Cancellable          bool `json:",omitempty"`
}

func jobFactsOf(j *status.Job) jobFacts {
	f := jobFacts{
		Form: form, Started: j.Started, Ended: j.Ended, Scope: j.Scope, Source: string(j.Source), Phase: j.Phase, Cause: j.Cause,
		Owner: j.Owner, Done: j.Done, Total: j.Total, Found: j.Found, Rev: j.Rev, Kind: uint8(j.Kind), State: uint8(j.State), Outcome: uint8(j.Outcome), Cancellable: j.Cancellable,
	}
	return f
}

func scanJob(rs *sql.Rows) (status.Job, error) {
	var id, text string
	if err := rs.Scan(&id, &text); err != nil {
		return status.Job{}, err
	}
	var f jobFacts
	if err := json.Unmarshal([]byte(text), &f); err != nil {
		return status.Job{}, corrupt("a job", err)
	}
	j := status.Job{
		ID: status.JobID(id), Started: f.Started, Ended: f.Ended, Scope: f.Scope, Source: media.SourceID(f.Source), Phase: f.Phase, Cause: f.Cause,
		Owner: f.Owner, Done: f.Done, Total: f.Total, Found: f.Found, Rev: f.Rev, Kind: status.Kind(f.Kind), State: status.State(f.State), Outcome: status.Outcome(f.Outcome), Cancellable: f.Cancellable,
	}
	return j, nil
}

// InsertJob implements status.Persister.
func (s *Store) InsertJob(ctx context.Context, j status.Job, lim status.JobLimits) error {
	if lim.PerOwner < 1 || lim.Total < 1 {
		return errtext.Errorf("job limits of %d per owner and %d in total admit no job", lim.PerOwner, lim.Total)
	}
	text, err := json.Marshal(jobFactsOf(&j))
	if err != nil {
		return errtext.Errorf("a job does not encode: %w", err)
	}
	return s.save(ctx, "store a new job", func(ctx context.Context, tx *sqlitestore.Tx) error {
		if full := makeRoom(ctx, tx, j.Owner, lim); full != nil {
			return full
		}
		if e := exec(ctx, tx, "insert into jobs (id, owner, done, ended, rev, job) values (?, ?, ?, ?, ?, ?)",
			string(j.ID), j.Owner, j.State == status.Done, endedAt(&j), j.Rev, string(text)); e != nil {
			return e
		}
		if r, ok := j.Rest.(*Resync); ok {
			if e := keepResync(ctx, tx, j.ID, r); e != nil {
				return e
			}
		}
		return s.answer(ctx, tx, &j)
	})
}

// AnswerJob implements status.Persister.
func (s *Store) AnswerJob(ctx context.Context, j status.Job) error {
	return s.save(ctx, "keep the answer of a call", func(ctx context.Context, tx *sqlitestore.Tx) error { return s.answer(ctx, tx, &j) })
}

// answer keeps j as the answer of the call ctx belongs to, where it is one.
func (s *Store) answer(ctx context.Context, tx *sqlitestore.Tx, j *status.Job) error {
	if s.config.Answer == nil {
		return nil
	}
	return storewire.Keep(ctx, tx, s.config.Answer(j), nil)
}

func endedAt(j *status.Job) any {
	if j.State != status.Done {
		return nil
	}
	return j.Ended.UnixMilli()
}

// makeRoom deletes the oldest ended job inside each bound a new one of owner
// would pass: the owner's own, then that of all people, which the schedule's jobs
// are outside of.
func makeRoom(ctx context.Context, tx *sqlitestore.Tx, owner int64, lim status.JobLimits) error {
	bounds := []struct {
		where string
		most  int
	}{{"owner = ?1", lim.PerOwner}}
	if owner != status.SystemOwner {
		bounds = append(bounds, struct {
			where string
			most  int
		}{"owner <> ?2", lim.Total})
	}
	for _, b := range bounds {
		n, _, err := sqlitestore.One(ctx, tx, scanInt, "select count(*) from jobs where ?1 = ?1 and ?2 = ?2 and "+b.where, owner, status.SystemOwner)
		if err != nil {
			return err
		}
		if n < int64(b.most) {
			continue
		}
		_, found, err := sqlitestore.One(ctx, tx, scanText, "delete from jobs where id = (select id from jobs where ?1 = ?1 and ?2 = ?2 and done = 1 and "+b.where+" order by ended, id limit 1) returning id", owner, status.SystemOwner)
		if err != nil {
			return err
		}
		if !found {
			return status.ErrJobCapacity
		}
	}
	return nil
}

// PutJob implements status.Persister.
func (s *Store) PutJob(ctx context.Context, j status.Job) error {
	text, err := json.Marshal(jobFactsOf(&j))
	if err != nil {
		return errtext.Errorf("a job does not encode: %w", err)
	}
	return s.save(ctx, "store a job", func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, found, err := sqlitestore.One(ctx, tx, scanText, "update jobs set done = ?, ended = ?, rev = ?, job = ? where id = ? and rev < ? returning id", j.State == status.Done, endedAt(&j), j.Rev, string(text), string(j.ID), j.Rev)
		if err == nil && !found {
			err = errtext.Errorf("job %s is not stored below revision %d", errtext.Own(string(j.ID)), j.Rev)
		}
		return err
	})
}

// GetJob implements status.Persister.
func (s *Store) GetJob(ctx context.Context, id status.JobID) (status.Job, bool, error) {
	return s.oneJob(ctx, "select id, job from jobs where id = ?", string(id))
}

func (s *Store) oneJob(ctx context.Context, query string, args ...any) (j status.Job, found bool, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (rerr error) {
		j, found, rerr = sqlitestore.One(ctx, tx, scanJob, query, args...)
		return rerr
	})
	return j, found, err
}

// JobFilter picks ended jobs; an empty field picks them all.
type JobFilter struct {
	Outcome *status.Outcome
	Source  media.SourceID
	Kinds   []status.Kind
}

// EndedJobs answers up to limit of the ended jobs f picks, the last to end first.
func (s *Store) EndedJobs(ctx context.Context, f JobFilter, from From, limit int) (Page[status.Job], error) {
	l := list{from: "jobs where done = 1", order: []string{"ended", "id"}, desc: true}
	if len(f.Kinds) > 0 {
		l.from += " and job ->> '$.Kind' in (?" + strings.Repeat(", ?", len(f.Kinds)-1) + ")"
		for _, k := range f.Kinds {
			l.args = append(l.args, int(k))
		}
	}
	if f.Source != "" {
		l.from += " and job ->> '$.Source' = ?"
		l.args = append(l.args, string(f.Source))
	}
	if f.Outcome != nil {
		l.from += " and job ->> '$.Outcome' = ?"
		l.args = append(l.args, int(*f.Outcome))
	}
	return pageOf(ctx, s, &l, from, limit, func(ctx context.Context, tx *sqlitestore.Tx, places []string) ([]status.Job, error) {
		return eachPlace(places, func(at [2]any) (status.Job, error) {
			j, _, err := sqlitestore.One(ctx, tx, scanJob, "select id, job from jobs where id = ?", at[1])
			return j, err
		})
	})
}

// UnfinishedJobs implements status.Persister.
func (s *Store) UnfinishedJobs(ctx context.Context) (out []status.Job, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (rerr error) {
		out, rerr = sqlitestore.All(ctx, tx, scanJob, "select id, job from jobs where done = 0 order by id")
		return rerr
	})
	return out, err
}

// DeleteJobsEndedBefore implements status.Persister.
func (s *Store) DeleteJobsEndedBefore(ctx context.Context, t time.Time) (n int, err error) {
	err = s.save(ctx, "delete ended jobs", func(ctx context.Context, tx *sqlitestore.Tx) error {
		res, e := tx.ExecContext(ctx, "delete from jobs where done = 1 and ended < ?", t.UnixMilli())
		if e != nil {
			return e
		}
		gone, e := res.RowsAffected()
		if n = int(gone); e != nil {
			return e
		}
		return exec(ctx, tx, "delete from resync_files where result <> '' and not exists (select 1 from jobs where id = resync_files.job)")
	})
	return n, err
}
