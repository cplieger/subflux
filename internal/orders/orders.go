// Package orders knows how the episodes of a series are numbered. TheTVDB keeps
// several orders of one series: that in which it was first shown, that of the
// discs and others. subflux goes by the first; uploaders go by any.
package orders

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/cplieger/subflux/internal/skyhook"
	"github.com/cplieger/subflux/internal/store"
)

const (
	// official is the order in which a series was first shown.
	official = "official"
	// titles is the language of the answers, whose titles are not used.
	titles = "eng"
	// kept is how long an answer holds, and young how long it does when an episode
	// is missing in it.
	kept  = 60 * 24 * time.Hour
	young = 24 * time.Hour
	// pause is between two questions, and rest how long nothing is asked after one
	// that failed.
	pause = time.Second
	rest  = 10 * time.Minute
	// patience is for all orders of one series.
	patience = 90 * time.Second
)

// Shows reads one order of a series, as SkyHook does, the service Sonarr has its
// lists from.
type Shows interface {
	Show(ctx context.Context, tvdb int, lang, order string) (skyhook.Show, bool, error)
}

// Book answers from the memory, and asks for what is not in it.
type Book struct {
	shows Shows
	store *store.Store
	last  time.Time // when the last question was sent
	until time.Time // nothing is asked before
	asks  sync.Mutex
}

var errRests = errors.New("nobody answered a moment ago")

// New is a Book on st.
func New(s Shows, st *store.Store) *Book { return &Book{shows: s, store: st} }

// Of is what is known of the numbers of a series, false when TheTVDB has no such
// series. episodes are the own numbers of those that have to be in it. When nobody
// answers, an old answer is better than none.
func (b *Book) Of(ctx context.Context, tvdb uint64, episodes []uint64) (store.Orders, bool, error) {
	if was, _, good, err := b.kept(ctx, tvdb, episodes); err != nil || good {
		return was, len(was.Aired) > 0, err
	}
	b.asks.Lock()
	defer b.asks.Unlock()
	// Somebody else can have asked meanwhile.
	was, known, good, err := b.kept(ctx, tvdb, episodes)
	if err != nil || good {
		return was, len(was.Aired) > 0, err
	}
	now, err := b.ask(ctx, tvdb)
	switch {
	case err != nil && known:
		return was, len(was.Aired) > 0, nil
	case err != nil:
		return store.Orders{}, false, err
	}
	err = b.store.SetOrders(ctx, &now)
	return now, len(now.Aired) > 0, err
}

// kept is what the memory has, and whether that is good enough.
func (b *Book) kept(ctx context.Context, tvdb uint64, episodes []uint64) (o store.Orders, known, good bool, err error) {
	o, known, err = b.store.OrdersOf(ctx, tvdb)
	age := time.Since(o.At)
	return o, known, known && (age < young || age < kept && holds(&o, episodes)), err
}

func holds(o *store.Orders, episodes []uint64) bool {
	in := map[uint64]bool{}
	for i := range o.Aired {
		in[o.Aired[i].TVDB] = true
	}
	return !slices.ContainsFunc(episodes, func(e uint64) bool { return e != 0 && !in[e] })
}

// ask reads every order of a series, unless the last question failed a moment ago.
func (b *Book) ask(ctx context.Context, tvdb uint64) (store.Orders, error) {
	if time.Now().Before(b.until) {
		return store.Orders{}, errRests
	}
	own, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	out, err := b.read(own, tvdb)
	if err != nil && ctx.Err() == nil {
		b.until = time.Now().Add(rest)
	}
	return out, err
}

func (b *Book) read(ctx context.Context, tvdb uint64) (store.Orders, error) {
	out := store.Orders{At: time.Now().UTC(), TVDB: tvdb}
	aired, found, err := b.show(ctx, tvdb, official)
	if err != nil || !found {
		return out, err
	}
	at := map[store.Episode]uint64{}
	for i := range aired.Episodes {
		e := &aired.Episodes[i]
		p := store.Episode{Season: e.Season, Number: e.Number}
		if _, twice := at[p]; twice {
			out.Partial = true
		}
		at[p] = e.ID
		out.Aired = append(out.Aired, store.Numbered{Episode: p, TVDB: e.ID, Absolute: e.Absolute})
	}
	for _, order := range aired.Orders {
		if order == official {
			continue
		}
		other, found, err := b.show(ctx, tvdb, order)
		if err != nil {
			return out, err
		}
		out.Partial = out.Partial || !found
		doubt(&out, at, other.Episodes)
	}
	return out, nil
}

// doubt adds the numbers to o that mean one episode in the first order, which is at,
// and another one in other.
func doubt(o *store.Orders, at map[store.Episode]uint64, other []skyhook.Episode) {
	for i := range other {
		e := &other[i]
		p := store.Episode{Season: e.Season, Number: e.Number}
		if id, taken := at[p]; taken && id != e.ID && !slices.Contains(o.Doubted, p) {
			o.Doubted = append(o.Doubted, p)
		}
	}
}

func (b *Book) show(ctx context.Context, tvdb uint64, order string) (skyhook.Show, bool, error) {
	if tvdb > math.MaxInt32 { // TheTVDB has no such number
		return skyhook.Show{}, false, nil
	}
	select {
	case <-ctx.Done():
		return skyhook.Show{}, false, ctx.Err()
	case <-time.After(pause - time.Since(b.last)):
	}
	defer func() { b.last = time.Now() }()
	s, found, err := b.shows.Show(ctx, int(tvdb), titles, order)
	if err != nil {
		return s, false, fmt.Errorf("read an order of a series: %w", err)
	}
	return s, found, nil
}
