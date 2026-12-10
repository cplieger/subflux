package app

import (
	"context"
	"time"

	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// writeHealth is the store's write outcomes; *statedb.Store implements it.
type writeHealth interface{ WriteHealth() statedb.WriteHealth }

var _ writeHealth = (*statedb.Store)(nil)

// storeHealthTick is how often storeHealth reads the store's write outcomes.
const storeHealthTick = 30 * time.Second

// storeHealth reconciles the store alert with WriteHealth's Alert on each
// tick until ctx ends.
func storeHealth(ctx context.Context, h writeHealth, st *status.Store) error {
	t := time.NewTicker(storeHealthTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
		text, raised := h.WriteHealth().Alert()
		st.Reconcile(status.AlertStore, raised, text)
	}
}
