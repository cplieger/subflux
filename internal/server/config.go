package server

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/wirespec"
)

func (s *server) config() []httpwire.Binding {
	return []httpwire.Binding{
		httpwire.Bind("languages.get", s.languages),
		httpwire.Bind("sources.list", s.sources),
		httpwire.Bind("media_servers.list", s.mediaServers),
		httpwire.Bind("sources.root_folders", s.rootFolders),
	}
}

func (s *server) languages(ctx context.Context, _ httpwire.Call[none, none, none, none]) (wirespec.LanguagesDoc, error) {
	there, err := s.Stored(ctx)
	if err != nil {
		return wirespec.LanguagesDoc{}, err
	}
	wanted := there.Languages
	targets, names := wanted.Targets(), language.Names()
	return wirespec.LanguagesDoc{
		CloseVarieties: wanted.CloseVarieties(),
		Targets: each(targets, func(t *language.Target) wirespec.TargetDoc {
			return wirespec.TargetDoc{Tag: t.Tag, Name: language.EnglishName(t.Tag), Variants: t.Variants}
		}),
		Names: each(names, func(n *language.Name) wirespec.NameDoc {
			return wirespec.NameDoc{Tag: n.Tag, Name: n.English, Close: each(n.Close, func(c *language.CloseName) wirespec.CloseNameDoc {
				return wirespec.CloseNameDoc{Tag: c.Tag, Name: c.English, Closeness: c.Closeness, Class: c.Class}
			})}
		}),
	}, nil
}

func (s *server) sources(ctx context.Context, c httpwire.Call[none, wirespec.ListQuery, none, none]) (l httpwire.List[wirespec.SourceDoc], err error) {
	rows, err := s.Store.Sources(ctx)
	if err != nil {
		return l, err
	}
	read := s.Sources()
	snap, _ := s.Status.Snapshot()
	return page(ctx, &c, few(rows, func(r *statedb.SourceRow) string { return string(r.ID) }), func(r *statedb.SourceRow) wirespec.SourceDoc {
		d := sourceDoc(&r.Config, answered(read, r.ID), condition(snap.Conditions, status.CodeSource, string(r.ID)))
		held := s.Scan.Held(r.ID)
		d.Held, d.HeldCount = append([]string{}, held[:min(len(held), maxHeld)]...), wirespec.Count(len(held))
		d.NextScanAt = s.Scan.Next(r.ID)
		return d
	})
}

// maxHeld bounds the titles a source names of those that are held.
const maxHeld = 100

// answered is what the source id has told of itself, nothing for one that is not
// read.
func answered(set *mediasource.Set, id media.SourceID) *mediasource.Snapshot {
	known := &mediasource.Snapshot{}
	if slices.Contains(set.Sources(), id) {
		if snap, err := set.Snapshot(id); err == nil {
			known = &snap
		}
	}
	return known
}

func sourceDoc(c *mediasource.Config, known *mediasource.Snapshot, broken *wirespec.Condition) wirespec.SourceDoc {
	caps := &known.Probe.Capabilities
	d := wirespec.SourceDoc{ID: c.ID, Type: wirespec.SourceType(c.Type), Enabled: c.Enabled, Condition: broken, Probed: known.Probed, Events: caps.Events, Tags: caps.Tags, Kinds: []wirespec.SourceKindDoc{}}
	for _, k := range caps.Served() {
		can := caps.Kinds[k]
		d.Kinds = append(d.Kinds, wirespec.SourceKindDoc{Kind: k, Changes: can.Changes, Rescan: can.Rescan, Posters: can.Posters})
	}
	return d
}

func (s *server) mediaServers(ctx context.Context, c httpwire.Call[none, wirespec.ListQuery, none, none]) (l httpwire.List[wirespec.MediaServerDoc], err error) {
	rows, err := s.Store.MediaServers(ctx)
	if err != nil {
		return l, err
	}
	snap, _ := s.Status.Snapshot()
	return page(ctx, &c, few(rows, func(r *statedb.ServerRow) string { return r.ID }), func(c *statedb.ServerRow) wirespec.MediaServerDoc {
		return wirespec.MediaServerDoc{ID: wirespec.ServerID(c.ID), Type: wirespec.ServerType(c.Type), Enabled: c.Enabled, Condition: condition(snap.Conditions, status.CodeMediaServer, c.ID)}
	})
}

// condition is the one of code about id, nil when there is none.
func condition(all []health.Condition, code status.ConditionCode, id string) *wirespec.Condition {
	if i := slices.IndexFunc(all, func(c health.Condition) bool { return c.Code == string(code) && c.ID == id }); i >= 0 {
		c := &all[i]
		return &wirespec.Condition{Code: code, ID: c.ID, Level: c.Level, Since: c.Since, Seen: c.Seen, Facts: c.Facts}
	}
	return nil
}

// source answers the sources that are read once id is one of them.
func (s *server) source(id media.SourceID) (*mediasource.Set, error) {
	read := s.Sources()
	if !slices.Contains(read.Sources(), id) {
		return nil, errSourceUnknown()
	}
	return read, nil
}

func errSourceUnknown() error { return refused("source_unknown", "no source has this id") }

func (s *server) rootFolders(ctx context.Context, c httpwire.Call[wirespec.SourceParams, none, none, none]) (doc wirespec.RootFoldersDoc, err error) {
	id := c.Params.Source
	read, err := s.source(id)
	if err != nil {
		return doc, err
	}
	if doc.Folders, err = s.foldersOf(ctx, read, id); err != nil {
		return doc, sourceRefusal(err)
	}
	return doc, nil
}

// foldersOf are the folders the source id keeps its titles in, as they are here.
func (s *server) foldersOf(ctx context.Context, read *mediasource.Set, id media.SourceID) ([]wirespec.RootFolderDoc, error) {
	folders, err := read.Folders(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make([]wirespec.RootFolderDoc, len(folders))
	for i, remote := range folders {
		out[i].Remote = remote
		if out[i].Local, err = read.LocalPath(id, remote); err != nil {
			return nil, err
		}
	}
	var wg sync.WaitGroup // a share that hangs costs one wait, however many folders are on it
	for i := range out {
		wg.Go(func() { out[i].State = s.Writer.FolderState(ctx, out[i].Local) })
	}
	wg.Wait()
	return out, nil
}

// sourceRefusal words a source's failure in its own words, any other as it is.
func sourceRefusal(err error) error {
	failed, ok := errors.AsType[*mediasource.SourceError](err)
	if !ok {
		return err
	}
	code := errcode.Code("source_failed")
	switch failed.Cause {
	case mediasource.Unsupported:
		code = "source_unsupported"
	case mediasource.UnknownSource:
		return errSourceUnknown()
	}
	return &httpwire.Error{Code: code, Message: failed.Said().String(), Reason: failed.Cause.String()}
}
