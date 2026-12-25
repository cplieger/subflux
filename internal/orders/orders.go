// Package orders knows how the episodes of a series are numbered. TheTVDB keeps
// several orders of one series: that in which it was first shown, that of the
// discs and others. subflux goes by the first; uploaders go by any.
package orders

import (
	"context"
	"fmt"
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
	// pause is between two questions.
	pause = time.Second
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
	mu    sync.Mutex
}

// New is a Book on st.
func New(s Shows, st *store.Store) *Book { return &Book{shows: s, store: st} }

// Of is what is known of the numbers of a series, false when TheTVDB has no such
// series. episodes are the own numbers of those that have to be in it. When nobody
// answers, an old answer is better than none.
func (b *Book) Of(ctx context.Context, tvdb uint64, episodes []uint64) (store.Orders, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	was, known, err := b.store.OrdersOf(ctx, tvdb)
	if err != nil {
		return store.Orders{}, false, err
	}
	age := time.Since(was.At)
	if known && (age < young || age < kept && holds(&was, episodes)) {
		return was, len(was.Aired) > 0, nil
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

func holds(o *store.Orders, episodes []uint64) bool {
	in := map[uint64]bool{}
	for i := range o.Aired {
		in[o.Aired[i].TVDB] = true
	}
	return !slices.ContainsFunc(episodes, func(e uint64) bool { return e != 0 && !in[e] })
}

// ask reads every order of a series.
func (b *Book) ask(ctx context.Context, tvdb uint64) (store.Orders, error) {
	out := store.Orders{At: time.Now().UTC(), TVDB: tvdb}
	aired, found, err := b.show(ctx, tvdb, official)
	if err != nil || !found {
		return out, err
	}
	at := map[store.Episode]uint64{}
	for i := range aired.Episodes {
		e := &aired.Episodes[i]
		p := store.Episode{Season: e.Season, Number: e.Number}
		at[p] = e.ID
		out.Aired = append(out.Aired, store.Numbered{Episode: p, TVDB: e.ID, Absolute: e.Absolute})
	}
	doubted := map[store.Episode]bool{}
	for _, o := range aired.Orders {
		if o == official {
			continue
		}
		other, found, err := b.show(ctx, tvdb, o)
		if err != nil {
			return out, err
		}
		for i := range other.Episodes {
			e := &other.Episodes[i]
			p := store.Episode{Season: e.Season, Number: e.Number}
			if id, taken := at[p]; found && taken && id != e.ID && !doubted[p] {
				doubted[p] = true
				out.Doubted = append(out.Doubted, p)
			}
		}
	}
	return out, nil
}

func (b *Book) show(ctx context.Context, tvdb uint64, order string) (skyhook.Show, bool, error) {
	select {
	case <-ctx.Done():
		return skyhook.Show{}, false, ctx.Err()
	case <-time.After(pause - time.Since(b.last)):
	}
	defer func() { b.last = time.Now() }()
	s, found, err := b.shows.Show(ctx, int(tvdb), titles, order) //nolint:gosec // the client refuses what is too large
	if err != nil {
		return s, false, fmt.Errorf("read an order of a series: %w", err)
	}
	return s, found, nil
}
