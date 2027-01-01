package status_test

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/core/slogx/capture"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
)

func hasCondition(s *status.Store, code status.ConditionCode) bool {
	snap, _ := s.Snapshot()
	return slices.ContainsFunc(snap.Conditions, func(c health.Condition) bool { return c.Code == string(code) })
}

func stored(t *testing.T, p status.Persister, id status.JobID) status.Job {
	t.Helper()
	j, ok, err := p.GetJob(t.Context(), id)
	if err != nil || !ok {
		t.Fatalf("GetJob(%s) = %v, %v", id, ok, err)
	}
	return j
}

// failTerminal makes the first n terminal writes fail; landed makes each
// failed write store the record first, as a write whose commit landed but
// reported failure would.
func failTerminal(h *hookPersister, n int32, landed bool) *atomic.Int32 {
	var calls atomic.Int32
	h.setPut(func(ctx context.Context, j status.Job) error {
		if j.State != status.Done || calls.Add(1) > n {
			return nil
		}
		if landed {
			if err := h.MemPersister.PutJob(ctx, j); err != nil {
				return err
			}
		}
		return errors.New("disk full")
	})
	return &calls
}

func TestDefaultLimits(t *testing.T) {
	if want := (status.JobLimits{PerOwner: 1_000, Total: 10_000}); status.DefaultLimits != want {
		t.Errorf("DefaultLimits = %+v, want %+v", status.DefaultLimits, want)
	}
}

func TestTerminalPersistRetried(t *testing.T) {
	for _, landed := range []bool{false, true} {
		name := "failed"
		if landed {
			name = "landed_then_failed"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rec := capture.Default(t)
				h := newHook()
				s := open(t, h)
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan error)
				go func() { done <- s.Run(ctx) }()
				calls := failTerminal(h, 2, landed)
				j := begin(t, s, 7, nil)
				finish(s, j.ID, status.Succeeded)
				if !hasCondition(s, status.CodeJobRecords) {
					t.Fatal("a failed terminal write raised no job_records alert")
				}
				time.Sleep(time.Second)
				synctest.Wait()
				if calls.Load() != 2 || !hasCondition(s, status.CodeJobRecords) {
					t.Errorf("after 1 s: %d attempts, alert %v; want the second attempt failed and the alert kept", calls.Load(), hasCondition(s, status.CodeJobRecords))
				}
				time.Sleep(time.Second)
				synctest.Wait()
				if calls.Load() != 2 {
					t.Errorf("a retry ran 1 s after a failed retry (%d attempts); want the backoff doubled", calls.Load())
				}
				time.Sleep(time.Second)
				synctest.Wait()
				if got := stored(t, h, j.ID); got.State != status.Done || got.Outcome != status.Succeeded {
					t.Errorf("stored %v %v, want Done Succeeded", got.State, got.Outcome)
				}
				if hasCondition(s, status.CodeJobRecords) {
					t.Error("job_records still raised after the record was stored")
				}
				if n := rec.CountLevel(slog.LevelWarn, "job.record.unwritten"); n != 2 {
					t.Errorf("%d WARN lines, want one per failure", n)
				}
				cancel()
				if err := <-done; err != nil {
					t.Errorf("Run = %v", err)
				}
			})
		})
	}
}

func TestShutdownMakesLastAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHook()
		s := open(t, h)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error)
		go func() { done <- s.Run(ctx) }()
		failTerminal(h, 1, false)
		j := begin(t, s, 7, nil)
		finish(s, j.ID, status.Failed)
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run = %v", err)
		}
		if got := stored(t, h, j.ID); got.State != status.Done {
			t.Errorf("after shutdown the record reads %v, want Done", got.State)
		}
	})
}

func TestTerminalPersistIsDetached(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHook()
		s := open(t, h)
		var deadline time.Duration
		h.setPut(func(ctx context.Context, j status.Job) error {
			d, ok := ctx.Deadline()
			if !ok {
				return errors.New("no deadline")
			}
			deadline = time.Until(d)
			return nil
		})
		j := begin(t, s, 7, nil)
		finish(s, j.ID, status.Succeeded)
		if deadline != 5*time.Second {
			t.Errorf("terminal write budget %v, want 5s", deadline)
		}
	})
}

func TestRunSweepsOldRecords(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rec := capture.Default(t)
		mem := statustest.NewMemPersister()
		now := time.Now()
		ins := func(id status.JobID, ended time.Time) {
			j := status.Job{ID: id, Kind: status.Scan, Owner: 7, State: status.Done, Outcome: status.Succeeded, Ended: ended, Rev: 1}
			if err := mem.InsertJob(t.Context(), j, status.DefaultLimits); err != nil {
				t.Fatal(err)
			}
		}
		const month = 30 * 24 * time.Hour
		const old, newer = status.JobID("00000000000000000000000000000001"), status.JobID("00000000000000000000000000000002")
		ins(old, now.Add(-month-time.Hour))
		ins(newer, now.Add(-month+time.Hour))
		s := open(t, mem)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error)
		go func() { done <- s.Run(ctx) }()
		synctest.Wait()
		if _, ok, _ := mem.GetJob(t.Context(), old); ok {
			t.Error("Run's first sweep kept a record that ended over 30 days ago")
		}
		if _, ok, _ := mem.GetJob(t.Context(), newer); !ok {
			t.Error("the sweep deleted a record that ended less than 30 days ago")
		}
		time.Sleep(2*time.Hour + time.Second)
		synctest.Wait()
		if _, ok, _ := mem.GetJob(t.Context(), newer); ok {
			t.Error("the hourly sweep kept a record once it was 30 days old")
		}
		if n := rec.CountLevel(slog.LevelInfo, "job.sweep.finished"); n != 3 {
			t.Errorf("%d sweep completions logged, want 3 (start and two hours)", n)
		}
		cancel()
		<-done
	})
}

// failingSweep fails DeleteJobsEndedBefore.
type failingSweep struct{ *statustest.MemPersister }

func (failingSweep) DeleteJobsEndedBefore(context.Context, time.Time) (int, error) {
	return 0, errors.New("bolt: closed")
}

func TestSweepFailureWarns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rec := capture.Default(t)
		s := open(t, failingSweep{statustest.NewMemPersister()})
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error)
		go func() { done <- s.Run(ctx) }()
		synctest.Wait()
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run = %v", err)
		}
		if rec.CountLevel(slog.LevelWarn, "job.sweep.failed") != 1 {
			t.Errorf("logged %q, want one WARN", rec.Messages())
		}
	})
}

// failingOpen fails the reads and writes New makes.
type failingOpen struct {
	*statustest.MemPersister
	read, write bool
}

func (f failingOpen) UnfinishedJobs(ctx context.Context) ([]status.Job, error) {
	if f.read {
		return nil, errors.New("bolt: closed")
	}
	return f.MemPersister.UnfinishedJobs(ctx)
}

func (f failingOpen) PutJob(ctx context.Context, j status.Job) error {
	if f.write {
		return errors.New("bolt: read-only")
	}
	return f.MemPersister.PutJob(ctx, j)
}

func TestNewFailures(t *testing.T) {
	if _, err := status.New(t.Context(), nil); err == nil {
		t.Error("New(nil) succeeded")
	}
	if _, err := status.New(t.Context(), failingOpen{MemPersister: statustest.NewMemPersister(), read: true}); err == nil {
		t.Error("New over a failing read succeeded")
	}
	mem := statustest.NewMemPersister()
	if err := mem.InsertJob(t.Context(), status.Job{ID: "00000000000000000000000000000003", Kind: status.Scan, Owner: 7, State: status.Running, Rev: 1}, status.DefaultLimits); err != nil {
		t.Fatal(err)
	}
	if _, err := status.New(t.Context(), failingOpen{MemPersister: mem, write: true}); err == nil {
		t.Error("New that could not mark a record interrupted succeeded")
	}
}

// TestChangedOnceStored: whoever follows the status hears of an ended job again when its record
// can be read, since that is where the list of ended jobs has it from.
func TestChangedOnceStored(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		mem := &heldPersister{MemPersister: statustest.NewMemPersister(), write: make(chan struct{})}
		s := open(t, mem)
		j, err := s.Begin(t.Context(), status.Job{Kind: status.Scan}, nil)
		if err != nil {
			t.Fatal(err)
		}
		go s.Update(j.ID, func(j *status.Job) { j.State, j.Outcome = status.Done, status.Succeeded })
		synctest.Wait()
		changed := s.Changed()
		close(mem.write)
		synctest.Wait()
		select {
		case <-changed:
		default:
			t.Error("nobody was told once the record was stored")
		}
		if got := stored(t, mem, j.ID); got.State != status.Done {
			t.Errorf("the record %+v, want it done", got)
		}
	})
}

// heldPersister stores a job's end once write is closed.
type heldPersister struct {
	*statustest.MemPersister
	write chan struct{}
}

func (h *heldPersister) PutJob(ctx context.Context, j status.Job) error {
	<-h.write
	return h.MemPersister.PutJob(ctx, j)
}
