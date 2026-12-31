package app

import (
	"context"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/wirespec"
)

// tellPages says to the open pages which lists have changed, until ctx ends. What a
// save sets up counts once it is in force, which applied says.
func tellPages(ctx context.Context, api *httpwire.API, store *statedb.Store, st *status.Store, applied <-chan struct{}) error {
	defer store.OnListed(func(library, history bool) {
		if library {
			api.Moved(wirespec.ListLibrary)
		}
		if history {
			api.Moved(wirespec.ListHistory)
		}
	})()
	for {
		changed := st.Changed() // taken first, so that no change is missed
		api.Moved(wirespec.ListStatus)
		select {
		case <-ctx.Done():
			return nil
		case <-changed:
		case <-applied:
			api.Moved(wirespec.ListSetup)
		}
	}
}
