package seriesorder

import (
	"cmp"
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

// errNoSeries is a fetch SkyHook answered 404 for the series itself.
var errNoSeries = errtext.New("TVDB's episode list lists no such series")

// fetch reads one new reading of q's series: the aired order, then every
// other order SkyHook lists, each in English; an order answering 404 is
// left out. Its other title languages are the caller's to complete. after
// is the newest kept reading's Fetched, which the new one must follow.
func (s *Service) fetch(ctx context.Context, q *mediasource.JoinQuery, after time.Time) (mediasource.SeriesEvidence, error) {
	tvdb := showID(q.ID)
	official, found, err := s.sky.Show(ctx, tvdb, english, airedOrder)
	switch {
	case err != nil:
		return mediasource.SeriesEvidence{}, err
	case !found:
		return mediasource.SeriesEvidence{}, errtext.Errorf("series %d: %w", tvdb, errNoSeries)
	}
	c := mediasource.Catalogue{Scheme: media.TVDB, ID: q.ID, Episodes: airedEpisodes(official.Episodes)}
	for _, o := range orderTypes(official.Orders) {
		show, found, err := s.sky.Show(ctx, tvdb, english, o.Type)
		switch {
		case err != nil:
			return mediasource.SeriesEvidence{}, err
		case found:
			c.Orders = append(c.Orders, joinOrder(o, c.Episodes, show.Episodes))
		}
	}
	// RootEvidence.Validate refuses a Held fetched no later than Bound, so a
	// wall clock stepping back would leave the root's evidence unstorable.
	c.Fetched = time.Now()
	if !c.Fetched.After(after) {
		c.Fetched = after.Add(time.Nanosecond)
	}
	r := mediasource.SeriesEvidence{Catalogue: c, Titles: []mediasource.TitleSet{titleSet(english, official.Episodes)}}
	if err := (mediasource.RootEvidence{Bound: r}).Validate(); err != nil {
		return mediasource.SeriesEvidence{}, errtext.Errorf("SkyHook's answer for series %d is refused: %w", tvdb, err)
	}
	return r, nil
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

// orderTypes are the orders a fetch asks besides the aired one, each once,
// in SkyHook's order. An order SkyHook does not list is not asked, so the
// reading lacks it and the join answers it unknown.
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

// titleSet is an aired answer's titles in lang; an episode SkyHook titles
// null is absent.
func titleSet(lang string, eps []skyhook.Episode) mediasource.TitleSet {
	ts := mediasource.TitleSet{Language: lang, Found: true}
	for _, e := range eps {
		if e.Title != "" {
			ts.Titles = append(ts.Titles, mediasource.EpisodeTitle{Title: e.Title, ID: e.ID})
		}
	}
	slices.SortFunc(ts.Titles, func(a, b mediasource.EpisodeTitle) int { return cmp.Compare(a.ID, b.ID) })
	return ts
}

// sameAired reports whether an aired answer lists exactly the reading's aired
// episodes: ids, seasons, episodes and air dates.
func sameAired(c *mediasource.Catalogue, eps []skyhook.Episode) bool {
	if len(eps) != len(c.Episodes) {
		return false
	}
	type key struct {
		date            string
		id              uint64
		season, episode int
	}
	want := make(map[key]bool, len(c.Episodes))
	for _, e := range c.Episodes {
		want[key{e.AirDate, e.ID, e.Season, e.Episode}] = true
	}
	for _, e := range eps {
		k := key{e.AirDate, e.ID, e.Season, e.Number}
		if !want[k] {
			return false
		}
		delete(want, k)
	}
	return true
}
