package seriesorder

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediasource"
)

// fetch reads one new reading of q's series through the reader, noting a
// Partial one in the root's state. Its other title languages are the
// caller's to complete. after is the newest kept reading's Fetched, which
// the new one must follow.
func (s *Service) fetch(ctx context.Context, q *mediasource.JoinQuery, after time.Time) (mediasource.SeriesEvidence, error) {
	var order string
	if !q.Order.KeyOrder {
		order = q.Order.Catalogue
	}
	rd, err := s.rd.Read(ctx, q.ID, order)
	if err != nil {
		return mediasource.SeriesEvidence{}, err
	}
	c := mediasource.Catalogue{Scheme: s.rd.Scheme(), ID: q.ID, Episodes: keyEpisodes(rd.Episodes), Orders: rd.Orders}
	// RootEvidence.Validate refuses a Held fetched no later than Bound, so a
	// wall clock stepping back would leave the root's evidence unstorable.
	c.Fetched = time.Now()
	if !c.Fetched.After(after) {
		c.Fetched = after.Add(time.Nanosecond)
	}
	r := mediasource.SeriesEvidence{Catalogue: c, Titles: []mediasource.TitleSet{titleSet(english, rd.Episodes)}}
	if err := (mediasource.RootEvidence{Bound: r}).Validate(); err != nil {
		return mediasource.SeriesEvidence{}, errtext.Errorf("%s's answer for series %d is refused: %w", s.name, q.ID, err)
	}
	if rd.Partial {
		s.with(idOf(q), func(st *rootState) { st.partial = c.Fetched.UnixNano() })
	}
	return r, nil
}

func keyEpisodes(eps []Titled) []mediasource.CatalogueEpisode {
	out := make([]mediasource.CatalogueEpisode, len(eps))
	for i := range eps {
		out[i] = eps[i].CatalogueEpisode
	}
	return out
}

// titleSet is a key-order answer's titles in lang; an episode the catalogue
// titles with none is absent.
func titleSet(lang string, eps []Titled) mediasource.TitleSet {
	ts := mediasource.TitleSet{Language: lang, Found: true}
	for _, e := range eps {
		if e.Title != "" {
			ts.Titles = append(ts.Titles, mediasource.EpisodeTitle{Title: e.Title, ID: e.ID})
		}
	}
	slices.SortFunc(ts.Titles, func(a, b mediasource.EpisodeTitle) int { return cmp.Compare(a.ID, b.ID) })
	return ts
}

// sameAired reports whether a key-order answer lists exactly the reading's
// key-order episodes: ids, seasons, episodes and air dates.
func sameAired(c *mediasource.Catalogue, eps []Titled) bool {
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
		k := key{e.AirDate, e.ID, e.Season, e.Episode}
		if !want[k] {
			return false
		}
		delete(want, k)
	}
	return true
}
