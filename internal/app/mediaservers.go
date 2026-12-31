package app

import (
	"context"
	"slices"
	"sync/atomic"
	"time"

	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediaserver/jellyfin"
	"github.com/cplieger/subflux/internal/mediaserver/plex"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// serverKinds are the media server adapters the binary registers.
var serverKinds = []mediaserver.AdapterKind{plex.Kind, jellyfin.Kind}

// serverShutdown bounds the end of a replaced Set's calls.
const serverShutdown = 5 * time.Second

// mediaServers is the live Set of the media servers.
type mediaServers struct {
	alerts *status.Store
	live   *liveSources
	set    atomic.Pointer[mediaserver.Set]
	rows   []statedb.ServerRow
	deps   mediasource.Deps
}

// configs are the servers of rows that are on. One whose key has to be given
// again is among them: its Set says that it cannot be set up.
func configs(rows []statedb.ServerRow) []mediaserver.Config {
	out := make([]mediaserver.Config, 0, len(rows))
	for i := range rows {
		if rows[i].Enabled {
			out = append(out, rows[i].Config)
		}
	}
	return out
}

// apply puts rows in force, on an error those before stay.
func (m *mediaServers) apply(ctx context.Context, rows []statedb.ServerRow) error {
	prev := m.set.Load()
	if prev != nil && slices.EqualFunc(rows, m.rows, func(a, b statedb.ServerRow) bool { return a.ID == b.ID && a.Tag == b.Tag }) {
		return nil
	}
	var saved []string
	for i := range rows {
		if c := &rows[i]; !slices.ContainsFunc(m.rows, func(o statedb.ServerRow) bool { return o.ID == c.ID && o.Tag == c.Tag }) && prev != nil {
			sendAgain(ctx, m.deps.Keys, mediaserver.KeyKind, c.ID, c.APIKey)
			saved = append(saved, c.ID)
		}
	}
	set, err := mediaserver.NewSet(serverKinds, configs(rows), m.deps, m.alerts, m.live.reachable, mediaserver.OSDir, prev)
	if err != nil {
		return err
	}
	set.Activate()
	m.set.Store(set)
	m.rows = rows
	for _, id := range saved {
		go func() { _ = set.Ping(context.WithoutCancel(ctx), id) }() // the set reports it, and its end ends it
	}
	return endCalls(ctx, prev)
}

// endCalls ends set's calls.
func endCalls(ctx context.Context, set *mediaserver.Set) error {
	if set == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), serverShutdown)
	defer cancel()
	return set.Shutdown(ctx)
}
