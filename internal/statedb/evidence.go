package statedb

import (
	"context"

	"github.com/cplieger/bolttable"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// RootEvidence returns the usable evidence src's last observation of root
// carried; found is false when it carried none (any stored row is then
// archived), the root has no record, or the evidence was read under
// another scope or for another scheme or series than the root now names.
func (s *Store) RootEvidence(ctx context.Context, src media.SourceID, root mediasource.NativeRef) (mediasource.RootEvidence, bool, error) {
	var ev mediasource.RootEvidence
	var found bool
	err := s.db.view(ctx, func(r *bolttable.ReadTx) error {
		rr := rootRef{Source: src, Root: root}
		row, ok, err := s.t.rootEvidence.Get(r, rr)
		if err != nil || !ok || row.Archived {
			return err
		}
		rec, ok, err := s.t.roots.Get(r, rr)
		if err != nil || !ok || !rec.names(&row.Bound.Catalogue) {
			return err
		}
		scope, err := s.scopeOf(r, src)
		if err == nil && row.Scope == scope {
			ev, found = row.evidence(), true
		}
		return err
	})
	if err != nil {
		return mediasource.RootEvidence{}, false, errtext.Errorf("could not read the root's evidence: %w", err)
	}
	return ev, found, nil
}

// names reports whether c reads the series the root record identifies:
// its Scheme and its id in that scheme.
func (r *rootRow) names(c *catalogueRow) bool {
	id, _ := r.External.ids().Of(media.Scheme(r.Scheme))
	return r.Scheme != uint8(media.None) && c.Scheme == r.Scheme && c.ID == id
}

// checkEvidence refuses evidence reading another series than the root
// names in its Scheme; the row codec refuses what Validate refuses.
func checkEvidence(root *mediasource.Root) error {
	ev := root.Evidence
	if ev == nil {
		return nil
	}
	c := &ev.Bound.Catalogue
	if id, _ := root.External.Of(root.Scheme); c.Scheme != root.Scheme || c.ID != id {
		return errtext.Errorf("a root names %d in scheme %d, its evidence %d in scheme %d", id, root.Scheme, c.ID, c.Scheme)
	}
	return nil
}

// putEvidence stores the root's evidence under the current scope, or
// archives the stored row when the observation carries none: evidence is
// replaced only by a join that answers and deleted only with its root.
func (o *observation) putEvidence(rr rootRef, ev *mediasource.RootEvidence) error {
	if ev != nil {
		row := evidenceRowOf(ev)
		row.Scope = o.scope
		return o.s.t.rootEvidence.Put(o.tx, rr, &row)
	}
	row, ok, err := o.s.t.rootEvidence.Get(o.r, rr)
	if err != nil || !ok || row.Archived {
		return err
	}
	row.Archived = true
	return o.s.t.rootEvidence.Put(o.tx, rr, &row)
}

// mapped is f over in, keeping nil apart from empty so a stored reading
// reads back as it was given.
func mapped[A, B any](in []A, f func(*A) B) []B {
	if in == nil {
		return nil
	}
	out := make([]B, len(in))
	for i := range in {
		out[i] = f(&in[i])
	}
	return out
}

func evidenceRowOf(ev *mediasource.RootEvidence) evidenceRow {
	r := evidenceRow{Bound: readingRowOf(&ev.Bound)}
	if ev.Held != nil {
		held := readingRowOf(ev.Held)
		r.Held = &held
	}
	return r
}

func (r *evidenceRow) evidence() mediasource.RootEvidence {
	ev := mediasource.RootEvidence{Bound: r.Bound.reading()}
	if r.Held != nil {
		held := r.Held.reading()
		ev.Held = &held
	}
	return ev
}

func readingRowOf(s *mediasource.SeriesEvidence) readingRow {
	c := &s.Catalogue
	return readingRow{
		Titles: mapped(s.Titles, func(t *mediasource.TitleSet) titleSetRow {
			return titleSetRow{Language: t.Language, Found: t.Found, Titles: mapped(t.Titles, func(e *mediasource.EpisodeTitle) episodeTitleRow {
				return episodeTitleRow{Title: e.Title, ID: e.ID}
			})}
		}),
		Catalogue: catalogueRow{
			Fetched: c.Fetched.UTC().Round(0), Scheme: uint8(c.Scheme), ID: c.ID, Partial: c.Partial,
			Episodes: mapped(c.Episodes, func(e *mediasource.CatalogueEpisode) airedEpisodeRow {
				return airedEpisodeRow{AirDate: e.AirDate, ID: e.ID, Season: e.Season, Episode: e.Episode, Absolute: e.Absolute}
			}),
			Orders: mapped(c.Orders, func(o *mediasource.CatalogueOrder) orderPlacesRow {
				return orderPlacesRow{
					ID: o.ID, Label: o.Label,
					Places: mapped(o.Places, func(p *mediasource.Place) placeRow {
						return placeRow{Season: p.Season, Episode: p.Episode, Listed: p.Listed}
					}),
					Extra: mapped(o.Extra, func(x *mediasource.ExtraPlace) extraPlaceRow {
						return extraPlaceRow{AirDate: x.AirDate, Season: x.Season, Episode: x.Episode}
					}),
				}
			}),
		},
	}
}

func (r *readingRow) reading() mediasource.SeriesEvidence {
	c := &r.Catalogue
	return mediasource.SeriesEvidence{
		Titles: mapped(r.Titles, func(t *titleSetRow) mediasource.TitleSet {
			return mediasource.TitleSet{Language: t.Language, Found: t.Found, Titles: mapped(t.Titles, func(e *episodeTitleRow) mediasource.EpisodeTitle {
				return mediasource.EpisodeTitle{Title: e.Title, ID: e.ID}
			})}
		}),
		Catalogue: mediasource.Catalogue{
			Fetched: c.Fetched, Scheme: media.Scheme(c.Scheme), ID: c.ID, Partial: c.Partial,
			Episodes: mapped(c.Episodes, func(e *airedEpisodeRow) mediasource.CatalogueEpisode {
				return mediasource.CatalogueEpisode{AirDate: e.AirDate, ID: e.ID, Season: e.Season, Episode: e.Episode, Absolute: e.Absolute}
			}),
			Orders: mapped(c.Orders, func(o *orderPlacesRow) mediasource.CatalogueOrder {
				return mediasource.CatalogueOrder{
					ID: o.ID, Label: o.Label,
					Places: mapped(o.Places, func(p *placeRow) mediasource.Place {
						return mediasource.Place{Season: p.Season, Episode: p.Episode, Listed: p.Listed}
					}),
					Extra: mapped(o.Extra, func(x *extraPlaceRow) mediasource.ExtraPlace {
						return mediasource.ExtraPlace{AirDate: x.AirDate, Season: x.Season, Episode: x.Episode}
					}),
				}
			}),
		},
	}
}
