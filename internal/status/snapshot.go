package status

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/cplieger/go/health/v2"
)

// windowJobs bounds Snapshot.Jobs, so a fan-out of thousands of jobs never
// rides every status frame; Unfinished pages the unfinished ones past it.
const windowJobs = 50

// Snapshot is one consistent reading of the store.
type Snapshot struct {
	// Jobs are the newest 50 live jobs, newest started first, ties by ID;
	// Conditions are ordered by code then id, Providers by id.
	Jobs       []Job
	Conditions []health.Condition
	Providers  []ProviderState
	// Unfinished counts every Queued or Running job, however few of them
	// Jobs holds.
	Unfinished int
	// Boot names this process, so an observer tells a restart from a
	// sequence number that went back.
	Boot [16]byte
}

// Snapshot answers the store's state and the sequence number it was read at.
func (s *Store) Snapshot() (snap Snapshot, seq uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	providers := slices.SortedFunc(maps.Values(s.providers), func(a, b ProviderState) int { return cmp.Compare(a.ID, b.ID) })
	if on, known := s.configured[SubjectProvider]; known {
		providers = slices.DeleteFunc(providers, func(p ProviderState) bool { return !slices.Contains(on, p.ID) })
	}
	jobs := s.liveJobs(func(*Job) bool { return true })
	unfinished := 0
	for i := range jobs {
		if jobs[i].State != Done {
			unfinished++
		}
	}
	return Snapshot{Jobs: jobs[:min(len(jobs), windowJobs)], Conditions: s.conditionsLocked(), Providers: providers, Unfinished: unfinished, Boot: s.boot}, s.seq
}

// Unfinished answers every Queued or Running job, newest started first, ties by
// ID.
func (s *Store) Unfinished() []Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.liveJobs(func(j *Job) bool { return j.State != Done })
}

// jobOrder places j against the position (started, id): negative before it,
// newest started first, ties by ID.
func jobOrder(j *Job, started time.Time, id JobID) int {
	if c := started.Compare(j.Started); c != 0 {
		return c
	}
	return cmp.Compare(j.ID, id)
}
