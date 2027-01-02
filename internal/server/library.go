package server

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/rank"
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
		httpwire.Bind("history.days", s.historyDays),
		httpwire.Bind("releases.compare", s.compare),
		httpwire.Bind("library.files", s.titleFiles),
		httpwire.Bind("library.lacking", s.lacking),
		httpwire.Bind("instances.labels", s.labels),
		httpwire.Bind("instances.notify", s.notify),
		httpwire.Bind("instances.set_lock", s.setLock),
	}
}

func (s *server) roots(ctx context.Context, c httpwire.Call[none, wirespec.RootsQuery, none, none]) (doc wirespec.RootPage, err error) {
	q := &c.Query
	order, down := httpwire.OrderOf(q.Sort, q.Q)
	by := map[string]statedb.RootOrder{wirespec.SortMissing: statedb.ByMissing, wirespec.SortFirstShown: statedb.ByFirstShown}[order]
	f := statedb.RootFilter{Find: q.Q.Pieces(), Kind: or(q.Kind), Standing: or(q.Status), Target: or(q.Target), By: by, Down: down}
	doc.List, err = page(ctx, &c, func(ctx context.Context, from statedb.From, limit int) (statedb.Page[statedb.RootRow], error) {
		return s.Store.Roots(ctx, f, from, limit)
	}, rootDoc)
	if err != nil || !q.Counts {
		return doc, err
	}
	n, err := s.Store.CountRoots(ctx, f)
	doc.Count("kind", map[string]int64{"episode": n.Series, "movie": n.Movies})
	doc.Count("status", map[string]int64{"missing": n.Missing, "substitute": n.Substitute, "locked": n.Locked})
	doc.MissingSubtitles = new(wirespec.Count(n.Subtitles))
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
	switch {
	case errors.Is(err, statedb.ErrNoTitle):
		return errRootUnknown()
	case err != nil:
		return err
	}
	s.log().Info("library.languages.changed", "root", root, "own", list != nil, "account_id", s.Caller(ctx).Owner)
	return nil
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
func (s *server) poster(w http.ResponseWriter, r *http.Request, c httpwire.Call[wirespec.RootParams, wirespec.PosterQuery, none, none]) error {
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
	return s.Posters.Serve(w, r, &titles[i], c.Query.Wide)
}

func errRootUnknown() error { return refused("root_unknown", "no source has this title") }

func (s *server) items(ctx context.Context, c httpwire.Call[wirespec.RootParams, wirespec.ItemsQuery, none, none]) (httpwire.List[wirespec.ItemRowDoc], error) {
	return page(ctx, &c, s.itemsOf(&c), itemRowDoc)
}

// itemsOf reads the pages of the title and the season c names.
func (s *server) itemsOf(c *httpwire.Call[wirespec.RootParams, wirespec.ItemsQuery, none, none]) func(context.Context, statedb.From, int) (statedb.Page[statedb.ItemRow], error) {
	return func(ctx context.Context, from statedb.From, limit int) (statedb.Page[statedb.ItemRow], error) {
		p, err := s.Store.SeasonItems(ctx, c.Params.Root, seasonOf(c.Query.Season), from, limit)
		if err == nil && p.Total == 0 {
			var found bool
			if _, found, err = s.Store.Root(ctx, c.Params.Root); err == nil && !found {
				err = errRootUnknown()
			}
		}
		return p, err
	}
}

func seasonOf(n *wirespec.Count) *int {
	if n == nil {
		return nil
	}
	return new(int(*n))
}

// titleFiles reads the folder of each video on the page, so one that cannot be read
// says so and keeps no other from being answered.
func (s *server) titleFiles(ctx context.Context, c httpwire.Call[wirespec.RootParams, wirespec.ItemsQuery, none, none]) (list httpwire.List[wirespec.ItemFilesDoc], err error) {
	list, err = page(ctx, &c, s.itemsOf(&c), func(r *statedb.ItemRow) wirespec.ItemFilesDoc {
		return wirespec.ItemFilesDoc{Key: r.Key, Instance: r.Inst}
	})
	active, ok := s.Active()
	if err != nil || !ok {
		return list, err
	}
	for i := range list.Items {
		d := &list.Items[i]
		if d.Instance == 0 {
			continue
		}
		if d.Embedded, _, err = s.inside(ctx, d.Instance, &active); err != nil {
			return list, err
		}
		if d.Files, d.Unread, err = s.filesBeside(ctx, d.Instance); err != nil {
			return list, err
		}
	}
	return list, nil
}

func (s *server) lacking(ctx context.Context, c httpwire.Call[wirespec.RootParams, wirespec.SeasonQuery, none, none]) (doc wirespec.LackingDoc, err error) {
	insts, err := s.lackingOf(ctx, c.Params.Root, c.Query.Season)
	return wirespec.LackingDoc{Videos: wirespec.Count(len(insts))}, err
}

func (s *server) lackingOf(ctx context.Context, root media.RootKey, season *wirespec.Count) ([]statedb.InstanceID, error) {
	if _, err := s.rootOf(ctx, root); err != nil {
		return nil, err
	}
	return s.Store.Lacking(ctx, root, seasonOf(season))
}

func (s *server) unidentified(ctx context.Context, c httpwire.Call[none, wirespec.ListQuery, none, none]) (httpwire.List[wirespec.UnidentifiedDoc], error) {
	return page(ctx, &c, s.Store.Unidentified, unidentifiedDoc)
}

func (s *server) history(ctx context.Context, c httpwire.Call[none, wirespec.HistoryQuery, none, none]) (httpwire.List[wirespec.HistoryDoc], error) {
	f, some := triesOf(&c.Query.HistoryChoice)
	return page(ctx, &c, func(ctx context.Context, from statedb.From, limit int) (statedb.Page[statedb.Download], error) {
		if !some {
			return statedb.Page[statedb.Download]{}, nil
		}
		return s.Store.History(ctx, f, from, limit)
	}, historyDoc)
}

// triesOf is q as the store's filter, false when its item is none of its title's.
func triesOf(q *wirespec.HistoryChoice) (f statedb.HistoryFilter, some bool) {
	if q.Root != nil {
		f = statedb.RootHistory(*q.Root)
	}
	if q.Item != nil {
		f = statedb.ItemHistory(*q.Item)
	}
	f.Season = seasonOf(q.Season)
	f.Find, f.Site, f.Kind, f.Target, f.Results, f.Round = q.Q.Pieces(), string(or(q.Site)), or(q.Kind), or(q.Target), q.Result, int64(or(q.Round))
	return f, q.Root == nil || q.Item == nil || q.Item.Root() == *q.Root
}

func (*server) compare(_ context.Context, c httpwire.Call[none, wirespec.CompareQuery, none, none]) (wirespec.CompareDoc, error) {
	kind := cmp.Or(or(c.Query.Kind), media.Episode)
	f := rank.Compare(rank.Read(string(c.Query.Video), kind), 0, rank.Read(string(c.Query.Subtitle), kind), 0, rank.Title, true)
	return wirespec.CompareDoc{Fit: rank.FitOf(f), Facts: wirespec.FactsDoc(f)}, nil
}

func (s *server) notify(ctx context.Context, c httpwire.Call[wirespec.InstanceParams, none, none, none]) (none, error) {
	i, err := s.instance(ctx, c.Params.Instance)
	if err != nil {
		return none{}, err
	}
	return none{}, s.Store.Announce(ctx, i.ID)
}

func (s *server) setLock(ctx context.Context, c httpwire.Call[wirespec.LockParams, none, wirespec.LockRequest, none]) (none, error) {
	i, err := s.instance(ctx, c.Params.Instance)
	if err != nil {
		return none{}, err
	}
	if _, ok := s.Active(); !ok {
		return none{}, errNotConfigured()
	}
	if err := s.Store.SetLock(ctx, i.ID, c.Params.Target, c.Params.Variant, c.Body.Locked); err != nil {
		return none{}, err
	}
	s.log().Info("library.lock.changed", "instance_id", i.ID, "target", c.Params.Target, "locked", c.Body.Locked, "account_id", s.Caller(ctx).Owner)
	return none{}, nil
}
