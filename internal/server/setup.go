package server

import (
	"context"
	"slices"
	"sync"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/clientaddr"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/wirespec"
)

func (s *server) setup() []httpwire.Binding {
	return []httpwire.Binding{
		httpwire.Bind("readiness.get", s.readiness),
		httpwire.Bind("reach.exposure", s.exposure),
	}
}

func (s *server) readiness(ctx context.Context, _ httpwire.Call[none, none, none, none]) (wirespec.ReadinessDoc, error) {
	there, err := s.Stored(ctx)
	if err != nil {
		return wirespec.ReadinessDoc{}, err
	}
	doc := wirespec.ReadinessDoc{Languages: wirespec.Missing, Sources: wirespec.Missing, Folders: wirespec.Missing, Sites: wirespec.Missing, Address: wirespec.Missing}
	if len(there.Languages.Targets()) > 0 {
		doc.Languages = wirespec.Ready
	}
	if there.Address != "" {
		doc.Address = wirespec.Ready
	}
	read := s.Sources()
	snap, _ := s.Status.Snapshot()
	for i := range there.Sources {
		id := there.Sources[i].ID
		doc.Sources = max(doc.Sources, ready(there.Sources[i].Enabled, condition(snap.Conditions, status.CodeSource, string(id)) != nil, answered(read, id).Probed))
	}
	doc.Folders = s.folders(ctx, read, there.Sources)
	for i := range there.Sites {
		if id := string(there.Sites[i].ID); there.Sites[i].Enabled {
			doc.Sites = max(doc.Sites, ready(true, condition(snap.Conditions, status.CodeProvider, id) != nil, true))
		}
	}
	return doc, nil
}

// folders says whether any folder of the sources that are read takes a subtitle.
func (s *server) folders(ctx context.Context, read *mediasource.Set, rows []statedb.SourceRow) wirespec.Readiness {
	found := make([]wirespec.Readiness, len(rows)+1)
	found[len(rows)] = wirespec.Missing
	var wg sync.WaitGroup
	for i := range rows {
		if id := rows[i].ID; slices.Contains(read.Sources(), id) {
			wg.Go(func() { found[i] = s.takes(ctx, read, id) })
		}
	}
	wg.Wait()
	return slices.Max(found)
}

// takes says whether any folder of the source id takes a subtitle.
func (s *server) takes(ctx context.Context, read *mediasource.Set, id media.SourceID) wirespec.Readiness {
	folders, err := s.foldersOf(ctx, read, id)
	if err != nil {
		return wirespec.Waiting
	}
	out := wirespec.Missing
	for i := range folders {
		if folders[i].State == mediawrite.FolderFound {
			return wirespec.Ready
		}
		out = wirespec.Refused
	}
	return out
}

// ready is the state of one of several parts.
func ready(on, broken, asked bool) wirespec.Readiness {
	switch {
	case !on:
		return wirespec.Off
	case broken:
		return wirespec.Refused
	case !asked:
		return wirespec.Waiting
	}
	return wirespec.Ready
}

func (s *server) exposure(context.Context, httpwire.Call[none, none, none, none]) (wirespec.ExposureDoc, error) {
	seen, danger := s.Exposure()
	if !danger {
		return wirespec.ExposureDoc{Reasons: []clientaddr.Reason{}}, nil
	}
	return wirespec.ExposureDoc{Since: seen.Since, LastSeen: seen.LastSeen, Reasons: seen.Reasons}, nil
}
