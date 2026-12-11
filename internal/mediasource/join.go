package mediasource

import (
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
)

// JoinQuery is one series as a source lists it, for its catalogue's join.
type JoinQuery struct {
	// Episodes are in the series' order.
	Episodes []Listed
	// Source and Root name the root whose stored evidence the join reads.
	Source   media.SourceID
	Root     NativeRef
	Language language.Tag
	// Display is the source's app as a reason's advice names it: its
	// kind's Display, else its type.
	Display string
	Order   Order
	// ID is the root's id in the catalogue's scheme.
	ID uint64
}

// Listed is an episode as its source lists it, in its series' order; Title
// is "" when the source knows none (Item.TitleUnknown).
type Listed struct {
	AirDate, Title            string
	Season, Episode, Absolute int
	// ID is the episode's own id in the catalogue's scheme
	// (Item.SchemeEpisodeID), 0 when the source gives none; the join places
	// the episode by it before its numbers.
	ID uint64
}

// Joined is a listed episode's place in the key order; OK false leaves it
// unidentified.
type Joined struct {
	Season, Episode, Absolute int
	OK                        bool
}

var (
	// ErrOrderUnknown wraps a join whose catalogue holds no order named
	// Order.Catalogue: a lasting fact, so the Set reads the root with its
	// episodes order_unknown.
	ErrOrderUnknown = errtext.New("order unknown to the catalogue")
	// ErrOrderUnavailable wraps a join the catalogue cannot answer now: an
	// outage, a refused token, or a list that agrees with no reading.
	ErrOrderUnavailable = errtext.New("order unavailable")
	// ErrCatalogueRefused is wrapped, beside ErrOrderUnavailable, by a join
	// the catalogue refused subflux's token for: the Set preserves the root
	// with cause Unauthorized.
	ErrCatalogueRefused = errtext.New("the catalogue refused its token")
)
