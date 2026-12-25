package store

import (
	"context"
	"time"

	"github.com/cplieger/bolttable/v2"
)

// Orders is what is known of the numbers of a series: those of the order in which
// it was first shown, and which of them mean another episode in another order, such
// as that of the discs.
type Orders struct {
	// Partial: an order that is said to exist could not be read, so any number may
	// mean another episode in it.
	Partial bool       `json:"partial,omitempty"`
	At      time.Time  `json:"at"`
	Aired   []Numbered `json:"aired"`
	Doubted []Episode  `json:"doubted,omitempty"`
	TVDB    uint64     `json:"tvdb"`
}

// Numbered is an episode by its own number, with its place in the order in which it
// was first shown.
type Numbered struct {
	Episode
	TVDB     uint64 `json:"tvdb"`
	Absolute int    `json:"absolute,omitempty"`
}

var orders = bolttable.Must(bolttable.DefineTable(seen, "orders", bolttable.Uint64Key{}, bolttable.JSON[Orders](),
	bolttable.TableOptions{ID: "subflux.orders"}))

// OrdersOf reads what is known of the numbers of a series by its number at TVDB.
func (s *Store) OrdersOf(ctx context.Context, tvdb uint64) (Orders, bool, error) {
	return one(ctx, s.db, orders, tvdb)
}

// SetOrders stores it.
func (s *Store) SetOrders(ctx context.Context, o *Orders) error {
	return s.db.Update(ctx, func(tx *bolttable.Tx) error { return orders.Put(tx, o.TVDB, o) })
}
