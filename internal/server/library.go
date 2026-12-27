package server

import (
	"context"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/wirespec"
)

type none = httpwire.None

func (s *server) library() []httpwire.Binding {
	return []httpwire.Binding{
		httpwire.Bind("library.roots", s.roots),
		httpwire.Bind("library.root.get", s.root),
		httpwire.Bind("library.items", s.items),
		httpwire.Bind("library.unidentified", s.unidentified),
		httpwire.Bind("history.list", s.history),
		httpwire.Bind("instances.set_lock", s.setLock),
	}
}

func (s *server) roots(ctx context.Context, c httpwire.Call[none, wirespec.ListQuery, none, none]) (httpwire.List[wirespec.RootDoc], error) {
	return page(ctx, &c, s.Store.Roots, rootDoc)
}

func (s *server) root(ctx context.Context, c httpwire.Call[wirespec.RootParams, none, none, none]) (wirespec.RootDoc, error) {
	row, found, err := s.Store.Root(ctx, c.Params.Root)
	switch {
	case err != nil:
		return wirespec.RootDoc{}, err
	case !found:
		return wirespec.RootDoc{}, errRootUnknown()
	}
	return rootDoc(&row), nil
}

func errRootUnknown() error { return refused("root_unknown", "no source has this title") }

func (s *server) items(ctx context.Context, c httpwire.Call[wirespec.RootParams, wirespec.ListQuery, none, none]) (httpwire.List[wirespec.ItemRowDoc], error) {
	return page(ctx, &c, func(ctx context.Context, from statedb.From, limit int) (statedb.Page[statedb.ItemRow], error) {
		p, err := s.Store.Items(ctx, c.Params.Root, from, limit)
		if err == nil && p.Total == 0 {
			var found bool
			if _, found, err = s.Store.Root(ctx, c.Params.Root); err == nil && !found {
				err = errRootUnknown()
			}
		}
		return p, err
	}, itemRowDoc)
}

func (s *server) unidentified(ctx context.Context, c httpwire.Call[none, wirespec.ListQuery, none, none]) (httpwire.List[wirespec.UnidentifiedDoc], error) {
	return page(ctx, &c, s.Store.Unidentified, unidentifiedDoc)
}

func (s *server) history(ctx context.Context, c httpwire.Call[none, wirespec.HistoryQuery, none, none]) (httpwire.List[wirespec.HistoryDoc], error) {
	var scope statedb.HistoryScope
	root, item := c.Query.Root, c.Query.Item
	if root != nil {
		scope = statedb.RootHistory(*root)
	}
	if item != nil {
		scope = statedb.ItemHistory(*item)
	}
	return page(ctx, &c, func(ctx context.Context, from statedb.From, limit int) (statedb.Page[statedb.Download], error) {
		if root != nil && item != nil && item.Root() != *root {
			return statedb.Page[statedb.Download]{}, nil // the item is none of the title's
		}
		return s.Store.History(ctx, scope, from, limit)
	}, historyDoc)
}

func (s *server) setLock(ctx context.Context, c httpwire.Call[wirespec.LockParams, none, wirespec.LockRequest, none]) (none, error) {
	i, found, err := s.Store.Instance(ctx, c.Params.Instance)
	switch {
	case err != nil:
		return none{}, err
	case !found:
		return none{}, refused("instance_unknown", "no source has this video")
	}
	return none{}, s.Store.SetLock(ctx, i.ID, c.Params.Target, c.Params.Variant, c.Body.Locked)
}
