package app

import (
	"context"
	"time"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// writeHealth is the store's write outcomes; *statedb.Store implements it.
type writeHealth interface{ WriteHealth() statedb.WriteHealth }

var _ writeHealth = (*statedb.Store)(nil)

// storeHealthTick is how often storeHealth reads the store's write outcomes.
const storeHealthTick = 30 * time.Second

// storeHealth reports the store condition from WriteHealth on each tick
// until ctx ends.
func storeHealth(ctx context.Context, h writeHealth, st *status.Store) error {
	t := time.NewTicker(storeHealthTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
		w := h.WriteHealth()
		var facts health.Facts
		facts.SetNumber(status.FactFailedCount, float64(w.Failures))
		if !w.LastOK.IsZero() {
			facts.SetInstant(status.FactLastOKAt, w.LastOK)
		}
		st.Report(status.CodeStore, "", w.Failing(), facts)
	}
}
