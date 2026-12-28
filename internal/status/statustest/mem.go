// Package statustest holds the contract every status.Persister meets and an
// in-memory reference implementation of it.
package statustest

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/cplieger/subflux/internal/status"
)

// MemPersister is the in-memory reference status.Persister.
type MemPersister struct {
	jobs map[status.JobID]*status.Job
	mu   sync.Mutex
}

var _ status.Persister = (*MemPersister)(nil)

// NewMemPersister returns an empty MemPersister.
func NewMemPersister() *MemPersister {
	return &MemPersister{jobs: map[status.JobID]*status.Job{}}
}

// InsertJob implements status.Persister.
func (m *MemPersister) InsertJob(ctx context.Context, j status.Job, lim status.JobLimits) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.jobs[j.ID]; ok {
		return fmt.Errorf("statustest: job %s exists", j.ID)
	}
	victims, err := m.room(j.Owner, lim)
	if err != nil {
		return err
	}
	for _, v := range victims {
		delete(m.jobs, v)
	}
	m.jobs[j.ID] = &j
	return nil
}

// AnswerJob implements status.Persister; no call reaches this one.
func (*MemPersister) AnswerJob(ctx context.Context, _ status.Job) error { return ctx.Err() }

// room names the records a new record of owner deletes to fit lim: the
// oldest ended inside each full bound, the owner's for PerOwner and any
// user's for Total, which SystemOwner is outside. It is ErrJobCapacity when
// a full bound holds no ended record.
func (m *MemPersister) room(owner int64, lim status.JobLimits) ([]status.JobID, error) {
	var victims []status.JobID
	owned := func(o int64) bool { return o == owner }
	if m.count(owned, nil) >= lim.PerOwner {
		v, ok := m.oldestEnded(owned, nil)
		if !ok {
			return nil, status.ErrJobCapacity
		}
		victims = append(victims, v)
	}
	if owner == status.SystemOwner {
		return victims, nil
	}
	user := func(o int64) bool { return o != status.SystemOwner }
	if m.count(user, victims) >= lim.Total {
		v, ok := m.oldestEnded(user, victims)
		if !ok {
			return nil, status.ErrJobCapacity
		}
		victims = append(victims, v)
	}
	return victims, nil
}

// PutJob implements status.Persister.
func (m *MemPersister) PutJob(ctx context.Context, j status.Job) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	stored, ok := m.jobs[j.ID]
	if !ok {
		return fmt.Errorf("statustest: no job %s", j.ID)
	}
	if j.Rev <= stored.Rev {
		return fmt.Errorf("statustest: job %s rev %d is not above the stored %d", j.ID, j.Rev, stored.Rev)
	}
	m.jobs[j.ID] = &j
	return nil
}

// GetJob implements status.Persister.
func (m *MemPersister) GetJob(ctx context.Context, id status.JobID) (status.Job, bool, error) {
	if err := ctx.Err(); err != nil {
		return status.Job{}, false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[id]
	if !ok {
		return status.Job{}, false, nil
	}
	return *j, true, nil
}

// UnfinishedJobs implements status.Persister.
func (m *MemPersister) UnfinishedJobs(ctx context.Context) ([]status.Job, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []status.Job{}
	for _, j := range m.jobs {
		if j.State != status.Done {
			out = append(out, *j)
		}
	}
	return out, nil
}

// DeleteJobsEndedBefore implements status.Persister.
func (m *MemPersister) DeleteJobsEndedBefore(ctx context.Context, t time.Time) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for id, j := range m.jobs {
		if j.State == status.Done && j.Ended.Before(t) {
			delete(m.jobs, id)
			n++
		}
	}
	return n, nil
}

func (m *MemPersister) count(match func(int64) bool, skip []status.JobID) int {
	n := 0
	for id, j := range m.jobs {
		if match(j.Owner) && !slices.Contains(skip, id) {
			n++
		}
	}
	return n
}

func (m *MemPersister) oldestEnded(match func(int64) bool, skip []status.JobID) (status.JobID, bool) {
	var best *status.Job
	for id, j := range m.jobs {
		if j.State != status.Done || !match(j.Owner) || slices.Contains(skip, id) {
			continue
		}
		if best == nil || j.Ended.Before(best.Ended) || (j.Ended.Equal(best.Ended) && cmp.Less(j.ID, best.ID)) {
			best = j
		}
	}
	if best == nil {
		return "", false
	}
	return best.ID, true
}
