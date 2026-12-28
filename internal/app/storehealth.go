package app

import (
	"context"
	"time"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/subflux/internal/accountdb"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// bothHealth is the write outcomes of the library's file and the accounts'.
func bothHealth(store *statedb.Store, accts *accountdb.Store) statedb.WriteHealth {
	w, a := store.WriteHealth(), accts.WriteHealth()
	w.Failures += a.Failures
	if !w.Failing() && a.Failing() {
		w.LastFailed, w.LastOK = a.LastFailed, a.LastOK
	}
	return w
}

// storeHealthTick is how often storeHealth reads the store's write outcomes.
const storeHealthTick = 30 * time.Second

// storeHealth reports the store condition from read on each tick until ctx
// ends.
func storeHealth(ctx context.Context, read func() statedb.WriteHealth, st *status.Store) error {
	t := time.NewTicker(storeHealthTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
		w := read()
		var facts health.Facts
		facts.SetNumber(status.FactFailedCount, float64(w.Failures))
		if !w.LastOK.IsZero() {
			facts.SetInstant(status.FactLastOKAt, w.LastOK)
		}
		st.Report(status.CodeStore, "", w.Failing(), facts)
	}
}

// untilStopped returns an error, which ends the program, once nobody can know
// what the store holds; the next start reads what is there.
func untilStopped(ctx context.Context, store *statedb.Store) error {
	select {
	case <-ctx.Done():
		return nil
	case <-store.Stopped():
		return errtext.New("the state store does not know what it has stored")
	}
}
