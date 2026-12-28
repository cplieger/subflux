package server

import (
	"context"
	"errors"
	"slices"

	"github.com/cplieger/go/errcode"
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
		httpwire.Bind("sources.all", s.sources),
		httpwire.Bind("sources.health", s.sourceHealth),
		httpwire.Bind("media_servers.all", s.mediaServers),
		httpwire.Bind("sources.root_folders", s.rootFolders),
	}
}

func (s *server) languages(context.Context, httpwire.Call[none, none, none, none]) (wirespec.LanguagesDoc, error) {
	wanted := s.Stored().Languages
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

func (s *server) sources(context.Context, httpwire.Call[none, none, none, none]) ([]wirespec.SourceDoc, error) {
	active, _ := s.Active()
	snap, _ := s.Status.Snapshot()
	return each(s.Stored().Sources, func(r *statedb.SourceRow) wirespec.SourceDoc {
		return sourceDoc(&r.Config, answered(active.Sources, r.ID), condition(snap.Conditions, status.CodeSource, string(r.ID)))
	}), nil
}

// answered is what the source id has told of itself, nothing for one that is not
// read.
func answered(set *mediasource.Set, id media.SourceID) *mediasource.Snapshot {
	known := &mediasource.Snapshot{}
	if set != nil && slices.Contains(set.Sources(), id) {
		if snap, err := set.Snapshot(id); err == nil {
			known = &snap
		}
	}
	return known
}

func sourceDoc(c *mediasource.Config, known *mediasource.Snapshot, broken *health.Condition) wirespec.SourceDoc {
	caps := &known.Probe.Capabilities
	d := wirespec.SourceDoc{ID: c.ID, Type: c.Type, Condition: broken, Probed: known.Probed, Events: caps.Events, Tags: caps.Tags, Kinds: []wirespec.SourceKindDoc{}}
	for _, k := range caps.Served() {
		can := caps.Kinds[k]
		d.Kinds = append(d.Kinds, wirespec.SourceKindDoc{Kind: k, Changes: can.Changes, Rescan: can.Rescan, Posters: can.Posters})
	}
	return d
}

func (s *server) mediaServers(context.Context, httpwire.Call[none, none, none, none]) ([]wirespec.MediaServerDoc, error) {
	snap, _ := s.Status.Snapshot()
	return each(s.Stored().Servers, func(c *statedb.ServerRow) wirespec.MediaServerDoc {
		return wirespec.MediaServerDoc{ID: c.ID, Type: c.Type, Condition: condition(snap.Conditions, status.CodeMediaServer, c.ID)}
	}), nil
}

// condition is the one of code about id, nil when there is none.
func condition(all []health.Condition, code status.ConditionCode, id string) *health.Condition {
	if i := slices.IndexFunc(all, func(c health.Condition) bool { return c.Code == string(code) && c.ID == id }); i >= 0 {
		return &all[i]
	}
	return nil
}

// source answers the sources in force once id is one of them.
func (s *server) source(id media.SourceID) (Active, error) {
	active, ok := s.Active()
	switch {
	case !ok:
		return active, errNotConfigured()
	case !slices.Contains(active.Sources.Sources(), id):
		return active, errSourceUnknown()
	}
	return active, nil
}

func errSourceUnknown() error { return refused("source_unknown", "no source has this id") }

func (s *server) sourceHealth(ctx context.Context, c httpwire.Call[wirespec.SourceParams, none, none, none]) (wirespec.SourceHealthDoc, error) {
	active, err := s.source(c.Params.Source)
	if err != nil {
		return wirespec.SourceHealthDoc{}, err
	}
	_, err = active.Sources.Probe(ctx, c.Params.Source)
	if failed, ok := errors.AsType[*mediasource.SourceError](err); ok {
		return wirespec.SourceHealthDoc{Message: failed.Said().String()}, nil
	}
	return wirespec.SourceHealthDoc{OK: err == nil}, err
}

func (s *server) rootFolders(ctx context.Context, c httpwire.Call[wirespec.SourceParams, none, none, none]) (doc wirespec.RootFoldersDoc, err error) {
	id := c.Params.Source
	active, err := s.source(id)
	if err != nil {
		return doc, err
	}
	folders, err := active.Sources.Folders(ctx, id)
	if err != nil {
		return doc, sourceRefusal(err)
	}
	doc.Folders = make([]wirespec.RootFolderDoc, 0, len(folders))
	for _, remote := range folders {
		local, err := active.Sources.LocalPath(id, remote)
		if err != nil {
			return doc, sourceRefusal(err)
		}
		doc.Folders = append(doc.Folders, wirespec.RootFolderDoc{Remote: remote, Local: local, State: s.Writer.FolderState(ctx, local)})
	}
	return doc, nil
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
