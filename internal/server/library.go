package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/wirespec"
)

type none = httpwire.None

func (s *server) library() []httpwire.Binding {
	return []httpwire.Binding{
		httpwire.Bind("library.roots", s.roots),
		httpwire.Bind("library.root.get", s.root),
		httpwire.Bind("library.set_languages", s.setLanguages),
		httpwire.Bind("library.reset_languages", s.unsetLanguages),
		httpwire.Bind("library.take_again", s.takeAgain),
		httpwire.BindProducer("library.poster", s.poster),
		httpwire.Bind("library.items", s.items),
		httpwire.Bind("library.item.get", s.item),
		httpwire.Bind("library.unidentified", s.unidentified),
		httpwire.Bind("history.list", s.history),
		httpwire.Bind("instances.labels", s.labels),
		httpwire.Bind("instances.set_lock", s.setLock),
	}
}

func (s *server) roots(ctx context.Context, c httpwire.Call[none, wirespec.RootsQuery, none, none]) (doc wirespec.RootPage, err error) {
	q := &c.Query
	order, down := httpwire.OrderOf(q.Sort, q.Q)
	f := statedb.RootFilter{Find: q.Q.Pieces(), Kind: or(q.Kind), Standing: or(q.Status), Target: or(q.Target), ByMissing: order == wirespec.SortMissing, Down: down}
	doc.List, err = page(ctx, &c, func(ctx context.Context, from statedb.From, limit int) (statedb.Page[statedb.RootRow], error) {
		return s.Store.Roots(ctx, f, from, limit)
	}, rootDoc)
	if err != nil || !q.Counts {
		return doc, err
	}
	n, err := s.Store.CountRoots(ctx, f)
	doc.Count("kind", map[string]int64{"episode": n.Series, "movie": n.Movies})
	doc.Count("status", map[string]int64{"missing": n.Missing, "substitute": n.Substitute, "locked": n.Locked})
	return doc, err
}

// or is what p points to, else the zero value.
func or[T any](p *T) (v T) {
	if p != nil {
		v = *p
	}
	return v
}

func (s *server) root(ctx context.Context, c httpwire.Call[wirespec.RootParams, none, none, none]) (wirespec.RootDoc, error) {
	return s.rootOf(ctx, c.Params.Root)
}

func (s *server) setLanguages(ctx context.Context, c httpwire.Call[wirespec.RootParams, none, wirespec.TitleLanguagesRequest, none]) (wirespec.RootDoc, error) {
	if wrong := language.CheckOwn("languages", c.Body.Languages); len(wrong) > 0 {
		return wirespec.RootDoc{}, &httpwire.Error{Code: httpwire.CodeInvalidBody, Message: refusedFields, Fields: wrong}
	}
	if err := s.titleLanguages(ctx, c.Params.Root, c.Body.Languages); err != nil {
		return wirespec.RootDoc{}, err
	}
	return s.rootOf(ctx, c.Params.Root)
}

func (s *server) unsetLanguages(ctx context.Context, c httpwire.Call[wirespec.RootParams, none, none, none]) (none, error) {
	return none{}, s.titleLanguages(ctx, c.Params.Root, nil)
}

func (s *server) titleLanguages(ctx context.Context, root media.RootKey, list []language.Wanted) error {
	err := s.Store.SetTitleLanguages(ctx, root, list)
	if errors.Is(err, statedb.ErrNoTitle) {
		return errRootUnknown()
	}
	return err
}

func (s *server) rootOf(ctx context.Context, root media.RootKey) (wirespec.RootDoc, error) {
	row, found, err := s.Store.Root(ctx, root)
	switch {
	case err != nil:
		return wirespec.RootDoc{}, err
	case !found:
		return wirespec.RootDoc{}, errRootUnknown()
	}
	return rootDoc(&row), nil
}

// poster answers the picture of the first source that is read now and surely has
// this root under the number that is stored.
func (s *server) poster(w http.ResponseWriter, r *http.Request, c httpwire.Call[wirespec.RootParams, none, none, none]) error {
	titles, err := s.Store.SourceTitles(r.Context(), c.Params.Root)
	switch {
	case err != nil:
		return err
	case len(titles) == 0:
		return refuse(w, r, errRootUnknown())
	}
	read := s.Sources().Sources()
	i := slices.IndexFunc(titles, func(t statedb.SourceTitle) bool { return !t.Doubtful && slices.Contains(read, t.Source) })
	if i < 0 {
		return refuse(w, r, &httpwire.Error{Code: "image_unavailable", Message: "no source that is read now is known to have this title", RetryAfter: time.Minute})
	}
	return s.Posters.Serve(w, r, &titles[i])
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
	i, err := s.instance(ctx, c.Params.Instance)
	if err != nil {
		return none{}, err
	}
	if _, ok := s.Active(); !ok {
		return none{}, errNotConfigured()
	}
	return none{}, s.Store.SetLock(ctx, i.ID, c.Params.Target, c.Params.Variant, c.Body.Locked)
}
