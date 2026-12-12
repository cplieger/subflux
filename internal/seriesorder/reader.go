package seriesorder

import (
	"cmp"
	"context"
	"slices"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// Reader is one catalogue's reads of a series, over which the Service
// keeps each root's readings. A failure wrapping
// mediasource.ErrCatalogueRefused is a refused credential, which preserves
// a root in another order than the key order; any other but ErrNoSeries is
// an outage.
type Reader interface {
	// Scheme is the scheme the catalogue numbers.
	Scheme() media.Scheme
	// Name is the catalogue as its texts name it, such as "TVDB".
	Name() string
	// Credentialed reports whether the reads carry a credential the
	// catalogue can refuse.
	Credentialed() bool
	// Read is a new reading of series id, its titles in English; an error
	// wrapping ErrNoSeries when the catalogue lists no such series. order
	// is the asked order's id, "" for the key order: its failure fails the
	// read, while another order's failure leaves that order out and sets
	// Partial.
	Read(ctx context.Context, id uint64, order string) (Reading, error)
	// Titles is series id's key order with its titles in lang, an ISO
	// 639-2/T code; false when the catalogue holds no list in lang.
	Titles(ctx context.Context, id uint64, lang string) ([]Titled, bool, error)
}

// Reading is a Reader's answer: the key order with its English titles,
// and every other order the catalogue lists, Places parallel to Episodes.
// Partial reports an order other than the asked one left out because its
// read failed.
type Reading struct {
	Episodes []Titled
	Orders   []mediasource.CatalogueOrder
	Partial  bool
}

// Titled is a key-order episode with its title in a reading's language,
// "" when the catalogue gives none.
type Titled struct {
	Title string
	mediasource.CatalogueEpisode
}

// ErrNoSeries is wrapped by a Read the catalogue answered for no such
// series.
var ErrNoSeries = errtext.New("the episode list lists no such series")

// OrderEpisode is an episode where an order other than the key order places
// it, ID its id in the reader's scheme.
type OrderEpisode struct {
	AirDate         string
	ID              uint64
	Season, Episode int
}

// PlaceOrder is order id, labelled label, placing eps against key, a
// reading's key-order episodes, by episode id; an episode key lacks, or a
// second place of a key episode, goes to Extra.
func PlaceOrder(id, label string, key []mediasource.CatalogueEpisode, eps []OrderEpisode) mediasource.CatalogueOrder {
	at := make(map[uint64]int, len(key))
	for i, e := range key {
		at[e.ID] = i
	}
	out := mediasource.CatalogueOrder{ID: id, Label: label, Places: make([]mediasource.Place, len(key))}
	for _, e := range eps {
		if i, ok := at[e.ID]; ok && !out.Places[i].Listed {
			out.Places[i] = mediasource.Place{Season: e.Season, Episode: e.Episode, Listed: true}
			continue
		}
		out.Extra = append(out.Extra, mediasource.ExtraPlace{AirDate: e.AirDate, Season: e.Season, Episode: e.Episode})
	}
	slices.SortStableFunc(out.Extra, func(a, b mediasource.ExtraPlace) int {
		return cmp.Or(cmp.Compare(a.Season, b.Season), cmp.Compare(a.Episode, b.Episode))
	})
	return out
}
