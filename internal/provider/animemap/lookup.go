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
// numbered in, TVDB's or TMDB TV's, only the stated ones when any is, since
// a stated landing is evidence a default's "the numbers match" does not hold
// there; for a movie the stated landings of its TMDB id on the one regular
// episode of a one-episode anime. Every other query, and an id at 0, has
// none.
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
// file the map places matched.
func KeyedBy(q *provider.Query) media.Scheme {
	switch s := q.Numbering.Scheme; {
	case q.Kind == media.Movie && media.ValidExternalID(q.External.TMDB):
		return media.TMDB
	case q.Kind == media.Episode && (s == media.TVDB || s == media.TMDB):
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
// passes media.ValidExternalID, so none overflows an int.
func mapID(id uint64) int { return int(id) } //nolint:gosec // G115: bounded by media.ValidExternalID

// Covers are the episodes of an episode query's series AniDB episode ref is,
// in the scheme the query is numbered in; nil when it is on none there, and
// for any other query.
func Covers(x *mapread.Index, ref mapread.Ref, q *provider.Query) []media.Numbering {
	return places(x, ref, q, KeyedBy(q))
}

// places are the episodes AniDB episode ref is on episode query q's series
// of scheme, TVDB or TMDB, in that scheme's numbering; nil when q is no
// episode query, names no such series, or ref is on none of its episodes. A
// placement on another series is left out, since a Numbering names no
// series.
func places(x *mapread.Index, ref mapread.Ref, q *provider.Query, scheme media.Scheme) []media.Numbering {
	id, ok := q.External.Of(scheme)
	ep, found := x.Episode(ref)
	if q.Kind != media.Episode || !ok || !found {
		return nil
	}
	var out []media.Numbering
	add := func(series, season, episode int) {
		if series == mapID(id) {
			out = append(out, media.Numbering{Scheme: scheme, Season: season, Episode: episode})
		}
	}
	switch {
	case scheme == media.TVDB && ep.TVDB != nil:
		for _, p := range ep.TVDB.Placements {
			add(p.Series, p.Season, p.Episode)
		}
	case scheme == media.TMDB && ep.TMDBTV != nil:
		for _, p := range ep.TMDBTV.Placements {
			add(p.Show, p.Season, p.Episode)
		}
	}
	return out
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

// Unverified reports whether c is a marker claim that episode query q,
// numbered in another scheme than TVDB's, cannot read against landing l: q
// names no TVDB series, or the map places l on none of its episodes, so no
// TVDB place of l stands beside the release's TVDB numbering. Such a file
// may be l, and is offered for manual choice only.
func (c *Claim) Unverified(x *mapread.Index, q *provider.Query, l *mapread.Landing) bool {
	return q.Kind == media.Episode && q.Numbering.Scheme != media.TVDB && len(c.Markers) > 0 && places(x, l.Ref, q, media.TVDB) == nil
}
