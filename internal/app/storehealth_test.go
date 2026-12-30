package app

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
)

// fakeHealth stands in for statedb's write outcomes, whose write fault is
// internal to statedb (its TestWriteHealth covers the counting).
type fakeHealth struct {
	w      statedb.WriteHealth
	people sqlitestore.State
	err    error
	mu     sync.Mutex
}

// State is how the accounts' database is.
func (f *fakeHealth) State(context.Context) (sqlitestore.State, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.people, f.err
}

func (f *fakeHealth) setPeople(s sqlitestore.State, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.people, f.err = s, err
}

func (f *fakeHealth) WriteHealth() statedb.WriteHealth {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.w
}

func (f *fakeHealth) set(w statedb.WriteHealth) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.w = w
}

func TestStoreAlertClears(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st, err := status.New(t.Context(), statustest.NewMemPersister())
		if err != nil {
			t.Fatal(err)
		}
		m := conditionMetrics(t, st)
		h := &fakeHealth{}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() { _ = storeHealth(ctx, h.WriteHealth, h.State, st) }()
		raised, cleared := `subflux_condition{code="store",id=""} 1`, `subflux_condition{code="store",id=""} 0`
		tick := func(w statedb.WriteHealth) {
			h.set(w)
			time.Sleep(storeHealthTick)
			synctest.Wait()
		}
		start := time.Now()

		tick(statedb.WriteHealth{LastOK: start})
		if hasCondition(st, status.CodeStore) {
			t.Error("store raised while every write committed")
		}
		h.set(statedb.WriteHealth{Failures: 3, LastFailed: start.Add(time.Second), LastOK: start})
		time.Sleep(storeHealthTick / 2)
		synctest.Wait()
		if hasCondition(st, status.CodeStore) {
			t.Error("store raised before the tick read the failure")
		}
		time.Sleep(storeHealthTick / 2)
		synctest.Wait()
		if !hasCondition(st, status.CodeStore) || !slices.Contains(conditionLines(m), raised) {
			t.Errorf("a failure newer than the last commit: store %v, subflux_condition %q; want %s", hasCondition(st, status.CodeStore), conditionLines(m), raised)
		}
		snap, _ := st.Snapshot()
		i := slices.IndexFunc(snap.Conditions, func(c health.Condition) bool { return c.Code == string(status.CodeStore) })
		if i < 0 {
			t.Fatal("no store condition in the snapshot")
		}
		n, _ := snap.Conditions[i].Facts.Number(status.FactFailedCount)
		ok, _ := snap.Conditions[i].Facts.Instant(status.FactLastOKAt)
		if n != 3 || !ok.Equal(start.UTC().Truncate(time.Second)) {
			t.Errorf("store facts %s; want failed_count 3 and last_ok_at %v", snap.Conditions[i].Facts, start)
		}
		tick(statedb.WriteHealth{Failures: 1, LastFailed: start.Add(time.Second), LastOK: start.Add(2 * time.Second)})
		if hasCondition(st, status.CodeStore) || !slices.Contains(conditionLines(m), cleared) {
			t.Errorf("a commit after the failure: store %v, subflux_condition %q; want cleared and the series at 0", hasCondition(st, status.CodeStore), conditionLines(m))
		}
		for _, c := range []struct {
			name  string
			state sqlitestore.State
			err   error
			want  bool
		}{
			{"the accounts refuse a save", sqlitestore.State{Failed: 2, FailingSince: start}, nil, true},
			{"they take one again", sqlitestore.State{Failed: 2}, nil, false},
			{"nobody can say how they are", sqlitestore.State{}, errors.New("the folder is gone"), false},
		} {
			h.setPeople(c.state, c.err)
			time.Sleep(storeHealthTick)
			synctest.Wait()
			if got := hasCondition(st, status.CodeStore); got != c.want {
				t.Errorf("%s: store %v, want %v", c.name, got, c.want)
			}
		}
		cancel()
	})
}
