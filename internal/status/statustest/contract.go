package statustest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/status"
)

// PersisterContract runs the behaviour status relies on against a fresh
// persister from open per case, at lim. It fails at once for a lim its cases
// cannot fill: PerOwner must be even and at least 10, Total above PerOwner,
// and Total/11+1 below PerOwner.
func PersisterContract(t *testing.T, open func(t *testing.T) status.Persister, lim status.JobLimits) {
	t.Helper()
	if lim.PerOwner%2 != 0 || lim.PerOwner < concurrentRoom || lim.Total <= lim.PerOwner || lim.Total/11+1 >= lim.PerOwner {
		t.Fatalf("limits %+v: the contract needs an even PerOwner of at least %d, a Total above it and Total/11+1 below it", lim, concurrentRoom)
	}
	cases := []struct {
		run  func(t *testing.T, c *contract)
		name string
	}{
		{oldestEndedMakesRoom, "OldestEndedMakesRoom"},
		{unfinishedStays, "UnfinishedStays"},
		{unfinishedRefuses, "UnfinishedRefuses"},
		{totalEvictsAnyUsersOldestEnded, "TotalEvictsAnyUsersOldestEnded"},
		{totalUnfinishedRefuses, "TotalUnfinishedRefuses"},
		{systemOwnerOutsideTotal, "SystemOwnerOutsideTotal"},
		{systemOwnerEvictsItsOwnOldest, "SystemOwnerEvictsItsOwnOldest"},
		{systemOwnerUnfinishedRefuses, "SystemOwnerUnfinishedRefuses"},
		{concurrentInsertsStoreExactlyTheBound, "ConcurrentInsertsStoreExactlyTheBound"},
		{insertExistingIDFails, "InsertExistingIDFails"},
		{putJobRevisions, "PutJobRevisions"},
		{unfinishedJobs, "UnfinishedJobs"},
		{deleteJobsEndedBefore, "DeleteJobsEndedBefore"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.run(t, &contract{p: open(t), lim: lim, base: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)})
		})
	}
}

type contract struct {
	base time.Time
	p    status.Persister
	n    atomic.Int64
	lim  status.JobLimits
}

// job is a fresh record of owner, ended at base plus its sequence number in
// minutes when ended is true.
func (c *contract) job(owner int64, ended bool) status.Job {
	n := c.n.Add(1)
	j := status.Job{
		ID:      status.JobID(fmt.Sprintf("%032x", n)),
		Kind:    status.Scan,
		Owner:   owner,
		State:   status.Running,
		Rev:     1,
		Started: c.base.Add(time.Duration(n) * time.Minute),
	}
	if ended {
		j.State, j.Outcome, j.Ended = status.Done, status.Succeeded, j.Started
	}
	return j
}

func (c *contract) insert(t *testing.T, j status.Job) status.Job {
	t.Helper()
	if err := c.p.InsertJob(t.Context(), j, c.lim); err != nil {
		t.Fatalf("InsertJob(%s owner %d): %v", j.ID, j.Owner, err)
	}
	return j
}

func (c *contract) fill(t *testing.T, owner int64, n int, ended bool) []status.Job {
	t.Helper()
	out := make([]status.Job, 0, n)
	for range n {
		out = append(out, c.insert(t, c.job(owner, ended)))
	}
	return out
}

func (c *contract) present(t *testing.T, id status.JobID) bool {
	t.Helper()
	_, ok, err := c.p.GetJob(t.Context(), id)
	if err != nil {
		t.Fatalf("GetJob(%s): %v", id, err)
	}
	return ok
}

func (c *contract) refused(t *testing.T, j status.Job, want error) {
	t.Helper()
	if err := c.p.InsertJob(t.Context(), j, c.lim); !errors.Is(err, want) {
		t.Fatalf("InsertJob(owner %d) = %v, want %v", j.Owner, err, want)
	}
	if c.present(t, j.ID) {
		t.Errorf("a refused insert stored %s", j.ID)
	}
}

func (c *contract) unfinishedOf(t *testing.T, owner int64) int {
	t.Helper()
	all, err := c.p.UnfinishedJobs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for i := range all {
		if all[i].Owner == owner {
			n++
		}
	}
	return n
}

const owner7 = int64(7)

func oldestEndedMakesRoom(t *testing.T, c *contract) {
	old := c.fill(t, owner7, c.lim.PerOwner, true)
	fresh := c.insert(t, c.job(owner7, false))
	if c.present(t, old[0].ID) {
		t.Error("the oldest ended record survived a start at the bound")
	}
	if !c.present(t, old[1].ID) || !c.present(t, fresh.ID) {
		t.Error("the start deleted more than the oldest-ended record")
	}
}

func unfinishedStays(t *testing.T, c *contract) {
	running := c.fill(t, owner7, c.lim.PerOwner-1, false)
	ended := c.insert(t, c.job(owner7, true))
	c.insert(t, c.job(owner7, false))
	if c.present(t, ended.ID) {
		t.Error("the one ended record survived a start at the bound")
	}
	if !c.present(t, running[0].ID) {
		t.Error("an unfinished record was deleted")
	}
}

func unfinishedRefuses(t *testing.T, c *contract) {
	c.fill(t, owner7, c.lim.PerOwner, false)
	c.refused(t, c.job(owner7, false), status.ErrJobCapacity)
	if n := c.unfinishedOf(t, owner7); n != c.lim.PerOwner {
		t.Errorf("%d unfinished records after refusals, want %d", n, c.lim.PerOwner)
	}
	c.insert(t, c.job(owner7+1, false))
}

// fillUsers stores Total records across user owners from 1, Total/11+1 at
// most each, so none is at its own bound and owner 11 has room; the first is
// ended when firstEnded is true.
func fillUsers(t *testing.T, c *contract, firstEnded bool) []status.Job {
	t.Helper()
	var all []status.Job
	per := c.lim.Total/11 + 1
	for o := int64(1); len(all) < c.lim.Total; o++ {
		n := min(per, c.lim.Total-len(all))
		ended := firstEnded && len(all) == 0
		if ended {
			all = append(all, c.insert(t, c.job(o, true)))
			n--
		}
		all = append(all, c.fill(t, o, n, false)...)
	}
	return all
}

func totalEvictsAnyUsersOldestEnded(t *testing.T, c *contract) {
	all := fillUsers(t, c, true)
	c.insert(t, c.job(11, false))
	if c.present(t, all[0].ID) {
		t.Errorf("owner 11's start at the full Total of %d kept owner 1's ended record", c.lim.Total)
	}
}

func totalUnfinishedRefuses(t *testing.T, c *contract) {
	fillUsers(t, c, false)
	c.refused(t, c.job(11, false), status.ErrJobCapacity)
	c.refused(t, c.job(status.BypassOwner, false), status.ErrJobCapacity)
}

func systemOwnerOutsideTotal(t *testing.T, c *contract) {
	fillUsers(t, c, false)
	c.insert(t, c.job(status.SystemOwner, false))
}

func systemOwnerEvictsItsOwnOldest(t *testing.T, c *contract) {
	user := c.insert(t, c.job(owner7, true))
	sys := c.fill(t, status.SystemOwner, c.lim.PerOwner, true)
	c.insert(t, c.job(status.SystemOwner, false))
	if c.present(t, sys[0].ID) || !c.present(t, sys[1].ID) {
		t.Errorf("system insert %d did not delete exactly its own oldest ended record", c.lim.PerOwner+1)
	}
	if !c.present(t, user.ID) {
		t.Error("a system insert deleted a user's older ended record")
	}
}

func systemOwnerUnfinishedRefuses(t *testing.T, c *contract) {
	c.fill(t, status.SystemOwner, c.lim.PerOwner, false)
	c.refused(t, c.job(status.SystemOwner, false), status.ErrJobCapacity)
}

const concurrentRoom = 10

func concurrentInsertsStoreExactlyTheBound(t *testing.T, c *contract) {
	const room, racers = concurrentRoom, 32
	c.fill(t, owner7, c.lim.PerOwner-room, false)
	var wg sync.WaitGroup
	var stored, refused atomic.Int32
	for range racers {
		j := c.job(owner7, false)
		wg.Go(func() {
			err := c.p.InsertJob(context.WithoutCancel(t.Context()), j, c.lim)
			switch {
			case err == nil:
				stored.Add(1)
			case errors.Is(err, status.ErrJobCapacity):
				refused.Add(1)
			default:
				t.Errorf("InsertJob: %v", err)
			}
		})
	}
	wg.Wait()
	if stored.Load() != room || refused.Load() != racers-room {
		t.Errorf("%d stored, %d refused; want %d and %d", stored.Load(), refused.Load(), room, racers-room)
	}
	if n := c.unfinishedOf(t, owner7); n != c.lim.PerOwner {
		t.Errorf("%d records stored, want exactly %d", n, c.lim.PerOwner)
	}
}

func insertExistingIDFails(t *testing.T, c *contract) {
	j := c.insert(t, c.job(owner7, false))
	if err := c.p.InsertJob(t.Context(), j, c.lim); err == nil {
		t.Error("inserting an existing id succeeded")
	}
}

func putJobRevisions(t *testing.T, c *contract) {
	j := c.insert(t, c.job(owner7, false))
	j.State, j.Outcome, j.Ended, j.Rev = status.Done, status.Failed, j.Started, 3
	if err := c.p.PutJob(t.Context(), j); err != nil {
		t.Fatalf("PutJob rev 3: %v", err)
	}
	stale := j
	stale.State, stale.Outcome = status.Running, status.None
	for _, rev := range []uint64{3, 2} {
		stale.Rev = rev
		if err := c.p.PutJob(t.Context(), stale); err == nil {
			t.Errorf("PutJob rev %d over stored rev 3 succeeded", rev)
		}
	}
	got, ok, err := c.p.GetJob(t.Context(), j.ID)
	if err != nil || !ok || got.Rev != 3 || got.State != status.Done {
		t.Errorf("stored %+v %v %v; want rev 3 Done", got, ok, err)
	}
	if err := c.p.PutJob(t.Context(), c.job(owner7, false)); err == nil {
		t.Error("PutJob of an absent id succeeded")
	}
}

func unfinishedJobs(t *testing.T, c *contract) {
	running := c.insert(t, c.job(owner7, false))
	c.insert(t, c.job(owner7, true))
	got, err := c.p.UnfinishedJobs(t.Context())
	if err != nil || len(got) != 1 || got[0].ID != running.ID {
		t.Errorf("UnfinishedJobs = %v, %v; want only %s", got, err, running.ID)
	}
}

func deleteJobsEndedBefore(t *testing.T, c *contract) {
	old := c.insert(t, c.job(owner7, true))
	recent := c.insert(t, c.job(owner7, true))
	running := c.insert(t, c.job(owner7, false))
	n, err := c.p.DeleteJobsEndedBefore(t.Context(), recent.Ended)
	if err != nil || n != 1 {
		t.Fatalf("DeleteJobsEndedBefore = %d, %v; want 1", n, err)
	}
	if c.present(t, old.ID) || !c.present(t, recent.ID) || !c.present(t, running.ID) {
		t.Error("the sweep deleted other than the record ended before the cut")
	}
}
