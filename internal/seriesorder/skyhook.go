package seriesorder

import (
	"cmp"
	"context"
	"math"
	"slices"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/skyhook"
)

// airedOrder is SkyHook's type for TVDB's aired order, the key order;
// absoluteOrder is a numbering. Neither is another order of a reading.
const (
	airedOrder    = "official"
	absoluteOrder = "absolute"
)

// shows is the SkyHook read the TVDB reader makes.
type shows interface {
	Show(ctx context.Context, tvdbID int, lang, order string) (skyhook.Show, bool, error)
}

var _ shows = (*skyhook.Client)(nil)

// SkyHook is TVDB's reader over c, SkyHook's lists of a series.
func SkyHook(c *skyhook.Client) Reader { return skyReader{sky: c} }

type skyReader struct{ sky shows }

func (skyReader) Scheme() media.Scheme { return media.TVDB }
func (skyReader) Name() string         { return "TVDB" }

// Read asks the aired order, then every other order SkyHook lists, each in
// English; an order answering 404 is left out, so the join answers it
// unknown.
func (r skyReader) Read(ctx context.Context, id uint64) (Reading, error) {
	tvdb := showID(id)
	official, found, err := r.sky.Show(ctx, tvdb, english, airedOrder)
	switch {
	case err != nil:
		return Reading{}, err
	case !found:
		return Reading{}, errtext.Errorf("series %d: %w", tvdb, ErrNoSeries)
	}
	out := Reading{Episodes: titledEpisodes(official.Episodes)}
	aired := airedEpisodes(official.Episodes)
	for _, o := range orderTypes(official.Orders) {
		show, found, err := r.sky.Show(ctx, tvdb, english, o.Type)
		switch {
		case err != nil:
			return Reading{}, err
		case found:
			out.Orders = append(out.Orders, joinOrder(o, aired, show.Episodes))
		}
	}
	return out, nil
}

func (r skyReader) Titles(ctx context.Context, id uint64, lang string) ([]Titled, bool, error) {
	show, found, err := r.sky.Show(ctx, showID(id), lang, airedOrder)
	if err != nil || !found {
		return nil, false, err
	}
	return titledEpisodes(show.Episodes), true, nil
}

// showID is id as skyhook.Show's tvdbID: 0, which Show refuses with nothing
// sent, for an id above 2^31-1.
func showID(id uint64) int {
	if id > math.MaxInt32 {
		return 0
	}
	return int(id)
}

func alternateOrder(t string) bool { return t != "" && t != airedOrder && t != absoluteOrder }

// orderTypes are the orders a read asks besides the aired one, each once,
// in SkyHook's order.
func orderTypes(listed []skyhook.Order) []skyhook.Order {
	var out []skyhook.Order
	seen := make(map[string]bool, len(listed))
	for _, o := range listed {
		if alternateOrder(o.Type) && !seen[o.Type] {
			seen[o.Type] = true
			out = append(out, o)
		}
	}
	return out
}

func airedEpisodes(eps []skyhook.Episode) []mediasource.CatalogueEpisode {
	out := make([]mediasource.CatalogueEpisode, len(eps))
	for i, e := range eps {
		out[i] = mediasource.CatalogueEpisode{AirDate: e.AirDate, ID: e.ID, Season: e.Season, Episode: e.Number, Absolute: e.Absolute}
	}
	return out
}

func titledEpisodes(eps []skyhook.Episode) []Titled {
	aired := airedEpisodes(eps)
	out := make([]Titled, len(eps))
	for i, e := range eps {
		out[i] = Titled{Title: e.Title, CatalogueEpisode: aired[i]}
	}
	return out
}

// joinOrder places an order's episodes against the aired list by TVDB
// episode id; an episode the aired list lacks, or a second place of an aired
// one, goes to Extra.
func joinOrder(o skyhook.Order, aired []mediasource.CatalogueEpisode, eps []skyhook.Episode) mediasource.CatalogueOrder {
	at := make(map[uint64]int, len(aired))
	for i, e := range aired {
		at[e.ID] = i
	}
	out := mediasource.CatalogueOrder{ID: o.Type, Label: o.Name, Places: make([]mediasource.Place, len(aired))}
	for _, e := range eps {
		if i, ok := at[e.ID]; ok && !out.Places[i].Listed {
			out.Places[i] = mediasource.Place{Season: e.Season, Episode: e.Number, Listed: true}
			continue
		}
		out.Extra = append(out.Extra, mediasource.ExtraPlace{AirDate: e.AirDate, Season: e.Season, Episode: e.Number})
	}
	slices.SortStableFunc(out.Extra, func(a, b mediasource.ExtraPlace) int {
		return cmp.Or(cmp.Compare(a.Season, b.Season), cmp.Compare(a.Episode, b.Episode))
	})
	return out
}
