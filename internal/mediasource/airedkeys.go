package mediasource

import (
	"context"
	"errors"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
)

// OrderJoin is the aired join the Set keys every TVDB series through: one
// Joined per listed episode, in order, with the evidence the yielded root
// carries; or an error wrapping ErrAiredOrderUnavailable, a passed
// deadline's included, or the store's error, which fails the call. It is a
// NewSet argument, not a Deps field, so no adapter or media server gets it.
type OrderJoin interface {
	Join(ctx context.Context, q JoinQuery) ([]Joined, *RootEvidence, error)
}

// key gives a checked root's items their keys' numbering by its Scheme,
// and the root its evidence from the aired join, which keys a TVDB series;
// titles are the adapter's own, parallel to items. Each item the root
// cannot key gets its reason. A root the join cannot key answers its unread
// report; any other failure fails the call.
func (a *answer) key(ctx context.Context, orders OrderJoin, r *Root, titles []string, items []Item) (*SourceError, error) {
	r.Evidence = nil
	for i := range items {
		keyByScheme(r, &items[i])
	}
	if r.Native.Kind != media.Episode || r.Scheme != media.TVDB {
		return nil, nil
	}
	q := JoinQuery{Source: a.src.id, Root: r.Native, Language: r.Language, Order: r.Order, TVDB: r.External.TVDB}
	var listed []int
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
		q.Episodes = append(q.Episodes, Listed{AirDate: it.AirDate, Title: title, Season: it.SeriesNumbering.Season, Episode: it.SeriesNumbering.Episode, Absolute: it.Absolute})
	}
	joined, ev, err := orders.Join(ctx, q)
	switch {
	case errors.Is(err, ErrAiredOrderUnavailable):
		return &SourceError{Source: a.src.id, Op: a.op, Cause: Unreachable, Err: &AiredOrderError{Root: r.Native.ID, Err: err}}, nil
	case err != nil:
		return nil, errtext.Errorf("mediasource: source %s: aired join of root %s: %w", errtext.Own(string(a.src.id)), r.Native.ID.Shown(), err)
	case len(joined) != len(listed):
		return nil, errtext.Errorf("mediasource: source %s: aired join of root %s answered %d episodes for %d", errtext.Own(string(a.src.id)), r.Native.ID.Shown(), len(joined), len(listed))
	}
	for k, j := range joined {
		it := &items[listed[k]]
		it.Absolute = 0
		if j.OK {
			it.Numbering = media.Numbering{Scheme: media.TVDB, Season: j.Season, Episode: j.Episode}
			it.Absolute = j.Absolute
		} else {
			it.Unidentified = ReasonNotInCatalogue
		}
	}
	r.Evidence = ev
	return nil, nil
}

// keyByScheme sets what an item's key needs without a join: its reason when
// its root cannot key it, Numbering under a key order; a TVDB episode is
// left to the join.
func keyByScheme(r *Root, it *Item) {
	it.Numbering, it.Unidentified = media.Numbering{}, ReasonNone
	switch {
	case r.Scheme == media.None:
		it.Unidentified = r.Unidentified
	case r.Native.Kind != media.Episode:
	case it.Unplaced:
		it.Unidentified = ReasonNoNumber
	case r.Scheme == media.TVDB:
		return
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
