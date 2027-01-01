package mediasource

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
)

// OrderCatalogue places one scheme's episodes in that scheme's key order.
// Join answers one Joined per listed episode, in order, with the evidence
// the yielded root carries; an error wrapping ErrOrderUnknown when the
// catalogue holds no order named q.Order.Catalogue; an error wrapping
// ErrOrderUnavailable, a passed deadline's included, when it cannot answer
// now; or the store's error, which fails the call. It is a NewSet argument,
// not a Deps field, so no adapter or media server gets it.
type OrderCatalogue interface {
	Scheme() media.Scheme
	Join(ctx context.Context, q JoinQuery) ([]Joined, *RootEvidence, error)
}

// key gives a checked root's items their keys' numbering by its Scheme,
// and the root its evidence from its scheme's catalogue, if any; titles
// are the adapter's own, parallel to items. Each item the root cannot key
// gets its reason. A root in another order the catalogue cannot answer now
// is preserved, or Excluded when it lists items and every one is excluded,
// and one in the key order keeps its numbers and carries no evidence; any
// other failure fails the call.
func (a *answer) key(ctx context.Context, orders map[media.Scheme]OrderCatalogue, r *Root, titles []string, items []Item) error {
	r.Evidence, r.Outcome = nil, Outcome{}
	var cat OrderCatalogue
	if r.Native.Kind == media.Episode && r.Scheme != media.None && (r.Order.KeyOrder || r.Order.Catalogue != "") {
		cat = orders[r.Scheme]
	}
	q, listed := a.query(r, titles, items)
	for i := range items {
		keyByScheme(r, &items[i])
	}
	if cat == nil {
		return nil
	}
	joined, ev, err := cat.Join(ctx, q)
	switch {
	case errors.Is(err, ErrOrderUnknown), errors.Is(err, ErrOrderUnavailable) && r.Order.KeyOrder:
		return nil
	case errors.Is(err, ErrOrderUnavailable):
		preserve(r, items, a.unavailable(r, err))
		return nil
	case err != nil:
		return errtext.Errorf("source %s could not join a root's catalogue: %w", errtext.Own(string(a.src.id)), err)
	case len(joined) != len(listed):
		return errtext.Errorf("source %s's catalogue join for a root answered %d episodes for %d listed", errtext.Own(string(a.src.id)), len(joined), len(listed))
	}
	r.Evidence = ev
	if r.Order.KeyOrder {
		return nil
	}
	for k, j := range joined {
		placeByJoin(r, &items[listed[k]], j)
	}
	return nil
}

// placeByJoin gives an item of a root in another order its place in the key order, or, when
// that lacks it, its number in its own.
func placeByJoin(r *Root, it *Item, j Joined) {
	it.Absolute = 0
	if j.OK {
		it.Numbering, it.Absolute, it.Unidentified = media.Numbering{Scheme: r.Scheme, Season: j.Season, Episode: j.Episode}, j.Absolute, ReasonNone
		return
	}
	it.Unidentified = ReasonNotInCatalogue
	if n, ok := it.SeriesNumbering.InOrder(r.Order.Catalogue); ok {
		it.Numbering, it.Unidentified = n, ReasonNone
	}
}

// unavailable is the cause a root whose join answered err is preserved
// for: Unauthorized when the catalogue refused its token, else Unreachable.
func (a *answer) unavailable(r *Root, err error) *SourceError {
	cause := Unreachable
	if errors.Is(err, ErrCatalogueRefused) {
		cause = Unauthorized
	}
	return &SourceError{Source: a.src.id, Op: a.op, Cause: cause, Err: &OrderUnavailableError{Err: err, Title: r.Title, Scheme: r.Scheme}}
}

// preserve marks r preserved for cause, or Excluded when every item of a
// non-empty list is, its items carrying no key and no reason.
func preserve(r *Root, items []Item, cause *SourceError) {
	r.Outcome = Outcome{Preserved: true, Cause: cause}
	if len(items) > 0 && !slices.ContainsFunc(items, func(it Item) bool { return !it.Excluded }) {
		r.Outcome = Outcome{Excluded: true}
	}
	for i := range items {
		items[i].Numbering, items[i].Absolute, items[i].Unidentified = media.Numbering{}, 0, ReasonNone
	}
}

// query is r's join query and the indexes of the items it lists, every
// item but an unplaced one, read before keyByScheme clears what it reads.
func (a *answer) query(r *Root, titles []string, items []Item) (q JoinQuery, listed []int) {
	id, _ := r.External.Of(r.Scheme)
	q = JoinQuery{Source: a.src.id, Display: cmp.Or(a.src.display, a.src.cfg.Type), Root: r.Native, Language: r.Language, Order: r.Order, ID: id}
	for i := range items {
		it := &items[i]
		if it.Unplaced {
			continue
		}
		title := titles[i]
		if it.TitleUnknown {
			title = ""
		}
		listed = append(listed, i)
		q.Episodes = append(q.Episodes, Listed{AirDate: it.AirDate, Title: title, Season: it.SeriesNumbering.Season, Episode: it.SeriesNumbering.Episode, Absolute: it.Absolute, ID: it.SchemeEpisodeID})
	}
	return q, listed
}

// keyByScheme sets what an item's key needs without a catalogue: its
// reason when its root cannot key it, Numbering under the key order. An
// episode in another order is order_unknown until a catalogue places it.
func keyByScheme(r *Root, it *Item) {
	it.Numbering, it.Unidentified = media.Numbering{}, ReasonNone
	switch {
	case r.Scheme == media.None:
		it.Unidentified = r.Unidentified
	case r.Native.Kind != media.Episode:
	case it.Unplaced:
		it.Unidentified = ReasonNoNumber
	case r.Order.KeyOrder:
		it.Numbering = it.SeriesNumbering
		return
	default:
		it.Unidentified = ReasonOrderUnknown
	}
	it.Absolute = 0
}

func titlesOf(items []Item) []string {
	out := make([]string, len(items))
	for i := range items {
		out[i] = items[i].Title
	}
	return out
}
