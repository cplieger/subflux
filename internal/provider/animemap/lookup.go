package animemap

import (
	"slices"

	"github.com/cplieger/animap/mapread"
	"github.com/cplieger/subflux/internal/epmarker"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
)

// Landings are the AniDB episodes q is, in mapread's order (AniDB id, kind,
// number): for an episode every AniDB episode on it in TheTVDB's first order; for
// a movie its TMDB id's landings on regular episode 1 of an anime with exactly one
// regular episode. Only the stated ones count when any is, since a stated
// landing is evidence a default's "the numbers match" does not hold there.
// Every other query, and an id at 0, has none.
func Landings(x *mapread.Index, q *provider.Query) []mapread.Landing {
	var ls []mapread.Landing
	switch KeyedBy(q) {
	case media.TMDB:
		for _, l := range x.AtTMDBMovie(mapID(q.External.TMDB)) {
			if l.Kind == mapread.Regular && l.Number == 1 && Single(x, l.AniDB) {
				ls = append(ls, l)
			}
		}
	case media.TVDB:
		ls = x.AtTVDB(mapread.TVDBEpisode{Series: mapID(q.External.TVDB), Season: q.Numbering.Season, Episode: q.Numbering.Episode})
	default:
		return nil
	}
	if stated := slices.DeleteFunc(slices.Clone(ls), func(l mapread.Landing) bool { return l.Default }); len(stated) > 0 {
		return stated
	}
	return ls
}

// Keyed reports whether q carries an id the map is keyed by: a movie's TMDB
// id, or the TVDB id of an episode's series. The map places nothing else.
func Keyed(q *provider.Query) bool { return KeyedBy(q) != media.None }

// KeyedBy is the scheme of the id Keyed finds in q, None when none: what a
// file the map places matched.
func KeyedBy(q *provider.Query) media.Scheme {
	switch {
	case q.Kind == media.Movie && media.ValidExternalID(q.External.TMDB):
		return media.TMDB
	case q.Kind == media.Episode && media.ValidExternalID(q.External.TVDB):
		return media.TVDB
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

// places are ref's episodes on the series of episode query q. A placement on
// another series is left out, and so is a default a stated landing supersedes at
// its slot, the rule Landings applies.
func places(x *mapread.Index, ref mapread.Ref, q *provider.Query) []media.Numbering {
	ep, found := x.Episode(ref)
	if q.Kind != media.Episode || !found || ep.TVDB == nil {
		return nil
	}
	var out []media.Numbering
	for _, p := range held(x, ep.TVDB.Placements) {
		if p.Series == mapID(q.External.TVDB) {
			out = append(out, media.Numbering{Season: p.Season, Episode: p.Episode})
		}
	}
	return out
}

// Mark says of c how sure it is that file, found at AniDB episode ref, is for the
// very episode of q. Some episodes of AniDB are two of TheTVDB in one, and some
// files hold two: those are only shown to a person. Where the map only takes it for
// granted that the numbers match, the name has its say.
func Mark(c *provider.Candidate, x *mapread.Index, ref mapread.Ref, file string, q *provider.Query) {
	if q.Kind != media.Episode {
		return
	}
	at := places(x, ref, q)
	alone := len(at) == 1 && at[0] == q.Numbering && !severalIn(file)
	c.Placed = alone && slices.ContainsFunc(x.AtTVDB(mapread.TVDBEpisode{Series: mapID(q.External.TVDB), Season: q.Numbering.Season, Episode: q.Numbering.Episode}),
		func(l mapread.Landing) bool { return l.Ref == ref && !l.Default })
	c.Unconfirmed = !alone
}

// severalIn reports whether a file's name states more than one episode.
func severalIn(file string) bool {
	c := ReadEntry([]string{file}, true)[0]
	return len(c.Markers) > 1 || len(c.Episodes) > 1
}

func held(x *mapread.Index, ps []mapread.Placement) []mapread.Placement {
	return slices.DeleteFunc(slices.Clone(ps), func(p mapread.Placement) bool {
		return p.Default && slices.ContainsFunc(x.AtTVDB(p.TVDBEpisode), func(l mapread.Landing) bool { return !l.Default })
	})
}

// Lands reports whether a file of anime l.AniDB's release claiming c is
// landing l. An anime release's markers ("S01E05") number as TVDB does, so a
// marker claim is l only when l is on one of them on the query's series, never by
// its episode alone. Any other claim is l when it names l's kind and number.
func (c *Claim) Lands(x *mapread.Index, q *provider.Query, l *mapread.Landing) bool {
	if len(c.Markers) > 0 {
		return slices.ContainsFunc(places(x, l.Ref, q), func(n media.Numbering) bool {
			return slices.Contains(c.Markers, epmarker.Marker{Season: n.Season, Episode: n.Episode})
		})
	}
	return c.Kind == l.Kind && slices.Contains(c.Episodes, l.Number)
}

// Merge folds c, another reading of kept's track, into kept: a placed
// reading replaces an offered one.
func Merge(kept, c *provider.Candidate) {
	if kept.Unconfirmed && !c.Unconfirmed {
		*kept = *c
	}
}
