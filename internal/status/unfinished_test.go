package status_test

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
)

// newestFirst is the order every job list keeps: newest started first,
// ties by ID.
func newestFirst(jobs []status.Job) []status.JobID {
	sorted := slices.Clone(jobs)
	slices.SortFunc(sorted, func(a, b status.Job) int {
		if c := b.Started.Compare(a.Started); c != 0 {
			return c
		}
		return strings.Compare(string(a.ID), string(b.ID))
	})
	ids := make([]status.JobID, len(sorted))
	for i, j := range sorted {
		ids[i] = j.ID
	}
	return ids
}

// pastWindow is a store holding 100 unfinished jobs, begun in pairs that
// share a start time, then 5 ended jobs started after them; want is the
// unfinished jobs' IDs, newest started first. Call it inside a bubble.
func pastWindow(t *testing.T) (s *status.Store, want []status.JobID) {
	t.Helper()
	s = open(t, statustest.NewMemPersister())
	var unfinished []status.Job
	for i := range 100 {
		if i%2 == 0 {
			time.Sleep(time.Second)
		}
		unfinished = append(unfinished, begin(t, s, 7, nil, nil))
	}
	time.Sleep(time.Second)
	for range 5 {
		finish(s, begin(t, s, 7, nil, nil).ID, status.Succeeded)
	}
	return s, newestFirst(unfinished)
}

func TestUnfinishedPastWindow(t *testing.T) {
	t.Run("the snapshot holds 50 and counts 100", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s, _ := pastWindow(t)
			snap, _ := s.Snapshot()
			if len(snap.Jobs) != 50 || snap.Unfinished != 100 {
				t.Errorf("Snapshot holds %d jobs and counts %d unfinished, want 50 and 100", len(snap.Jobs), snap.Unfinished)
			}
		})
	})
	t.Run("every unfinished job is listed, in order, and no ended one", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s, want := pastWindow(t)
			var got []status.JobID
			for _, j := range s.Unfinished() {
				got = append(got, j.ID)
			}
			if !slices.Equal(got, want) {
				t.Errorf("%d jobs, want the 100 unfinished newest started first", len(got))
			}
		})
	})
}
