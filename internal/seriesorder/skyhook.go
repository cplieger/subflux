package seriesorder

import (
	"context"
	"math"
	"slices"
	"time"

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
func (skyReader) Credentialed() bool   { return false }

// Read asks the aired order, then order, then every other one SkyHook lists,
// each in English, so a slow one nobody asked for costs order no time; an order answering 404 is left out, so the join answers it
// unknown.
func (r skyReader) Read(ctx context.Context, id uint64, order string) (Reading, error) {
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
	orders := orderTypes(official.Orders)
	slices.SortStableFunc(orders, func(a, b skyhook.Order) int { return Wanted(a.Type, b.Type, order) })
	others, cancel := context.WithTimeout(ctx, OtherOrders)
	defer cancel()
	for _, o := range orders {
		within := others
		if o.Type == order {
			within = ctx
		}
		show, found, err := r.sky.Show(within, tvdb, english, o.Type)
		switch {
		case err != nil && o.Type == order:
			return Reading{}, err
		case err != nil:
			out.Partial = true
		case found:
			out.Orders = append(out.Orders, PlaceOrder(o.Type, o.Name, aired, orderEpisodes(show.Episodes)))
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

// OtherOrders bounds reading the orders a series does not follow, which are
// asked in one go, so that their catalogue being slow leaves a Join its time.
const OtherOrders = 10 * time.Second

// Wanted sorts order before every other of a and b.
func Wanted(a, b, order string) int {
	switch {
	case a == b:
		return 0
	case a == order:
		return -1
	case b == order:
		return 1
	}
	return 0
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

// orderEpisodes are an order's episodes at its places.
func orderEpisodes(eps []skyhook.Episode) []OrderEpisode {
	out := make([]OrderEpisode, len(eps))
	for i, e := range eps {
		out[i] = OrderEpisode{AirDate: e.AirDate, ID: e.ID, Season: e.Season, Episode: e.Number}
	}
	return out
}
