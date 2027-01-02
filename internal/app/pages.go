package app

import (
	"context"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/wirespec"
)

// tellPages says to the open pages which lists have changed, until ctx ends. What a
// save sets up counts once it is in force, which applied says; searched says that
// something else is searched.
func tellPages(ctx context.Context, api *httpwire.API, store *statedb.Store, st *status.Store, applied, searched <-chan struct{}) error {
	defer store.OnListed(func(library, history bool) {
		if library {
			api.Moved(wirespec.ListLibrary)
		}
		if history {
			api.Moved(wirespec.ListHistory)
		}
	})()
	changed := st.Changed() // taken before each look, so that no change is missed
	api.Moved(wirespec.ListStatus)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-changed:
			changed = st.Changed()
			api.Moved(wirespec.ListStatus)
		case <-applied:
			api.Moved(wirespec.ListSetup)
		case <-searched:
			api.Moved(wirespec.ListSearches)
		}
	}
}
