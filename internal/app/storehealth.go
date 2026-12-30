package app

import (
	"context"
	"log/slog"
	"time"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// storeHealthTick is how often storeHealth reads the store's write outcomes.
const storeHealthTick = 30 * time.Second

// storeHealth reports the store condition on each tick until ctx ends: from read for
// the library and from accounts for the people's database.
func storeHealth(ctx context.Context, read func() statedb.WriteHealth, accounts func(context.Context) (sqlitestore.State, error), st *status.Store) error {
	t := time.NewTicker(storeHealthTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
		w := read()
		a, err := accounts(ctx) // one that cannot be read has refused no save
		if err != nil && ctx.Err() == nil {
			slog.Warn("store.state.unread", "detail", "could not read how the accounts' database is", "error", errtext.Line(err), "", errtext.Detail(err))
		}
		var facts health.Facts
		facts.SetNumber(status.FactFailedCount, float64(w.Failures+a.Failed))
		if !w.LastOK.IsZero() {
			facts.SetInstant(status.FactLastOKAt, w.LastOK)
		}
		st.Report(status.CodeStore, "", w.Failing() || !a.FailingSince.IsZero(), facts)
	}
}

// untilStopped returns an error, which ends the program, once nobody can know
// what a database holds; the next start reads what is there.
func untilStopped(ctx context.Context, library, accounts <-chan struct{}) error {
	select {
	case <-ctx.Done():
		return nil
	case <-library:
	case <-accounts:
	}
	return errtext.New("a database does not know what it has stored")
}
