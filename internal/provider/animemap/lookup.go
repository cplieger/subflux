package animemap

import (
	"slices"

	"github.com/cplieger/animap/mapread"
	"github.com/cplieger/subflux/internal/epmarker"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
)

// Landings are the AniDB episodes q is, in mapread's order (AniDB id, kind,
// number): for an episode every AniDB episode on it in the scheme it is
// numbered in, TVDB's official order or TMDB TV's default one; for a movie
// its TMDB id's landings on regular episode 1 of an anime with exactly one
// regular episode. Only the stated ones count when any is, since a stated
// landing is evidence a default's "the numbers match" does not hold there.
// Every other query, and an id at 0, has none.
func Landings(x *mapread.Index, q *provider.Query) []mapread.Landing {
	var ls []mapread.Landing
	switch scheme := KeyedBy(q); {
	case scheme == media.None:
		return nil
	case q.Kind == media.Movie:
		for _, l := range x.AtTMDBMovie(mapID(q.External.TMDB)) {
			if l.Kind == mapread.Regular && l.Number == 1 && Single(x, l.AniDB) {
				ls = append(ls, l)
			}
		}
	case scheme == media.TVDB:
		ls = x.AtTVDB(mapread.TVDBEpisode{Series: mapID(q.External.TVDB), Season: q.Numbering.Season, Episode: q.Numbering.Episode})
	default:
		ls = x.AtTMDBTV(mapread.TMDBEpisode{Show: mapID(q.External.TMDB), Season: q.Numbering.Season, Episode: q.Numbering.Episode})
	}
	if stated := slices.DeleteFunc(slices.Clone(ls), func(l mapread.Landing) bool { return l.Default }); len(stated) > 0 {
		return stated
	}
	return ls
}

// Keyed reports whether q carries an id the map is keyed by: a movie's TMDB
// id, or an episode's series id in the scheme it is numbered in, TVDB or
// TMDB. The map places nothing else, so an IMDb-only query has none.
func Keyed(q *provider.Query) bool { return KeyedBy(q) != media.None }

// KeyedBy is the scheme of the id Keyed finds in q, None when none: what a
// file the map places matched. The map knows its schemes' own orders alone.
func KeyedBy(q *provider.Query) media.Scheme {
	switch s := q.Numbering.Scheme; {
	case q.Kind == media.Movie && media.ValidExternalID(q.External.TMDB):
		return media.TMDB
	case q.Kind == media.Episode && !q.Foreign && (s == media.TVDB || s == media.TMDB):
		if _, ok := q.External.Of(s); ok {
			return s
		}
	}
	return media.None
}

// Single reports whether anime aid has exactly one regular episode, so a
// file of it claiming no number is that episode: a film or a one-episode OVA.
func Single(x *mapread.Index, aid int) bool {
	a, ok := x.Anime(aid)
	return ok && a.Last.Regular == 1
}

// mapID is an external id as mapread keys it. Every id it is called on
// passes media.ValidExternalID, below 2^53, so none overflows the 64-bit int
// of every target subflux builds for.
func mapID(id uint64) int { return int(id) } //nolint:gosec // G115: bounded by media.ValidExternalID

// Covers are the episodes of an episode query's series AniDB episode ref is,
// in the scheme the query is numbered in; nil when it is on none there, and
// for any other query.
func Covers(x *mapread.Index, ref mapread.Ref, q *provider.Query) []media.Numbering {
	return places(x, ref, q, KeyedBy(q))
}

// places are ref's episodes on episode query q's series of scheme, TVDB or
// TMDB, in that scheme's numbering. A placement on another series is left
// out, since a Numbering names no series, and so is a TVDB default a stated
// landing supersedes at its slot, the rule Landings applies.
func places(x *mapread.Index, ref mapread.Ref, q *provider.Query, scheme media.Scheme) []media.Numbering {
	id, ok := q.External.Of(scheme)
	ep, found := x.Episode(ref)
	if q.Kind != media.Episode || !ok || !found {
		return nil
	}
	var out []media.Numbering
	add := func(series int, n media.Numbering) {
		if series == mapID(id) {
			out = append(out, n)
		}
	}
	switch {
	case scheme == media.TVDB && ep.TVDB != nil:
		for _, p := range held(x, ep.TVDB.Placements) {
			add(p.Series, media.Numbering{Scheme: media.TVDB, Season: p.Season, Episode: p.Episode})
		}
	case scheme == media.TMDB && ep.TMDBTV != nil:
		for _, p := range ep.TMDBTV.Placements {
			add(p.Show, media.Numbering{Scheme: media.TMDB, Season: p.Season, Episode: p.Episode})
		}
	}
	return out
}

func held(x *mapread.Index, ps []mapread.Placement) []mapread.Placement {
	return slices.DeleteFunc(slices.Clone(ps), func(p mapread.Placement) bool {
		return p.Default && slices.ContainsFunc(x.AtTVDB(p.TVDBEpisode), func(l mapread.Landing) bool { return !l.Default })
	})
}

// Lands reports whether a file of anime l.AniDB's release claiming c is
// landing l. An anime release's markers ("S01E05") number as TVDB does, so a
// marker claim is l only when l is on one of them on the query's TVDB
// series, never by its episode alone; for a TMDB-numbered query that is the
// map placing l on both. Any other claim is l when it names l's kind and
// number.
func (c *Claim) Lands(x *mapread.Index, q *provider.Query, l *mapread.Landing) bool {
	if len(c.Markers) > 0 {
		return slices.ContainsFunc(places(x, l.Ref, q, media.TVDB), func(n media.Numbering) bool {
			return slices.Contains(c.Markers, epmarker.Marker{Season: n.Season, Episode: n.Episode})
		})
	}
	return c.Kind == l.Kind && slices.Contains(c.Episodes, l.Number)
}

// Unverified reports whether c is a marker claim that q, an episode query
// numbered in another scheme than TVDB's, cannot check against landing l:
// q names no TVDB series, or the map has no usable placement of l on it (a
// TVDB default a stated landing supersedes is none).
func (c *Claim) Unverified(x *mapread.Index, q *provider.Query, l *mapread.Landing) bool {
	return q.Kind == media.Episode && q.Numbering.Scheme != media.TVDB && len(c.Markers) > 0 && places(x, l.Ref, q, media.TVDB) == nil
}

// Merge folds c, another reading of kept's track, into kept: a placed
// reading replaces an offered one, and a second placed reading adds the
// episodes it covers that kept does not, since one file can be on two
// landings.
func Merge(kept, c *provider.Candidate) {
	switch {
	case c.Unconfirmed:
	case kept.Unconfirmed:
		*kept = *c
	default:
		for _, n := range c.Covers {
			if !slices.Contains(kept.Covers, n) {
				kept.Covers = append(kept.Covers, n)
			}
		}
	}
}
