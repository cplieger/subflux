package animemap_test

import (
	"bytes"
	"slices"
	"testing"

	"github.com/cplieger/animap/mapread"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/animemap"
)

// index decodes a version 2 document holding anime as written by
// mapread.Encode.
func index(t *testing.T, anime ...mapread.Anime) *mapread.Index {
	t.Helper()
	return indexOf(t, &mapread.Document{Version: 2, Anime: anime})
}

// index3 is index on a version 3 document, which holds TMDB TV placements.
func index3(t *testing.T, anime ...mapread.Anime) *mapread.Index {
	t.Helper()
	return indexOf(t, &mapread.Document{Version: 3, Anime: anime, TVDB: []mapread.SeriesOrders{}})
}

func indexOf(t *testing.T, d *mapread.Document) *mapread.Index {
	t.Helper()
	b, err := mapread.Encode(&mapread.Document{
		Version:     d.Version,
		GeneratedAt: "2026-11-01T00:00:00Z",
		Sources:     mapread.Sources{Mapping: mapread.MappingSource{Revision: "r"}, AniDB: mapread.AniDBSource{TitlesDump: "2026-10-31"}},
		Attribution: mapread.Attribution{License: "ODbL-1.0", LicenseURL: "u", ContentsLicense: "DbCL-1.0", ContentsLicenseURL: "u", Notice: "n"},
		Anime:       d.Anime,
		Entries:     []mapread.Entry{},
		TVDB:        d.TVDB,
	})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := mapread.Decode(bytes.NewReader(b), mapread.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	return mapread.NewIndex(doc)
}

func targets(ts ...mapread.Target) *[]mapread.Target { return &ts }

func TestCoversQuerySeriesOnly(t *testing.T) {
	x := index(t, mapread.Anime{
		AniDBID: 1, Type: "TV", TVDBID: 10, Last: mapread.Last{Regular: 1},
		Episodes: []mapread.Run{{Kind: mapread.Regular, Start: 1, End: 1, TVDB: targets(
			mapread.Target{Season: 1, Episode: 5}, mapread.Target{Season: 1, Episode: 6}, mapread.Target{Series: 11, Season: 0, Episode: 1},
		)}},
	})
	ref := mapread.Ref{AniDB: 1, Kind: mapread.Regular, Number: 1}
	on := func(series uint64) *provider.Query {
		return &provider.Query{Kind: media.Episode, External: media.ExternalIDs{TVDB: series}, Numbering: media.Numbering{Scheme: media.TVDB, Season: 1, Episode: 5}}
	}
	want := []media.Numbering{{Scheme: media.TVDB, Season: 1, Episode: 5}, {Scheme: media.TVDB, Season: 1, Episode: 6}}
	if got := animemap.Covers(x, ref, on(10)); !slices.Equal(got, want) {
		t.Errorf("series 10 covers %v; want %v", got, want)
	}
	if got := animemap.Covers(x, ref, on(11)); !slices.Equal(got, []media.Numbering{{Scheme: media.TVDB, Season: 0, Episode: 1}}) {
		t.Errorf("series 11 covers %v; want S00E01", got)
	}
	if got := animemap.Covers(x, mapread.Ref{AniDB: 1, Kind: mapread.Regular, Number: 2}, on(10)); got != nil {
		t.Errorf("an episode past the anime's last covers %v", got)
	}
	if got := animemap.Covers(x, ref, &provider.Query{Kind: media.Movie, External: media.ExternalIDs{TMDB: 5, TVDB: 10}}); got != nil {
		t.Errorf("a movie query covers %v", got)
	}
}

func TestKeyed(t *testing.T) {
	tests := []struct {
		name string
		q    provider.Query
		want bool
	}{
		{"tvdb episode", provider.Query{Kind: media.Episode, External: media.ExternalIDs{TVDB: 10}, Numbering: media.Numbering{Scheme: media.TVDB, Season: 1, Episode: 1}}, true},
		{"tvdb episode with no series id", provider.Query{Kind: media.Episode, Numbering: media.Numbering{Scheme: media.TVDB, Season: 1, Episode: 1}}, false},
		{"tmdb-numbered episode", provider.Query{Kind: media.Episode, External: media.ExternalIDs{TVDB: 10, TMDB: 5}, Numbering: media.Numbering{Scheme: media.TMDB, Season: 1, Episode: 1}}, true},
		{"tmdb-numbered episode with no TMDB series id", provider.Query{Kind: media.Episode, External: media.ExternalIDs{TVDB: 10}, Numbering: media.Numbering{Scheme: media.TMDB, Season: 1, Episode: 1}}, false},
		{"imdb-numbered episode", provider.Query{Kind: media.Episode, External: media.ExternalIDs{TVDB: 10, IMDb: 5}, Numbering: media.Numbering{Scheme: media.IMDb, Season: 1, Episode: 1}}, false},
		{"tmdb movie", provider.Query{Kind: media.Movie, External: media.ExternalIDs{TMDB: 5}}, true},
		{"imdb-only movie", provider.Query{Kind: media.Movie, External: media.ExternalIDs{IMDb: 5}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := animemap.Keyed(&tt.q); got != tt.want {
				t.Errorf("Keyed %v; want %v", got, tt.want)
			}
		})
	}
}

// TestLandsMarker: a marker claim lands only through its TVDB place, never
// by the episode number its marker carries, so "S02E05" is not AniDB episode
// 5 placed on S01E05, while a bare "05" is.
func TestLandsMarker(t *testing.T) {
	x := index(t, mapread.Anime{
		AniDBID: 1, Type: "TV", TVDBID: 10, Last: mapread.Last{Regular: 12},
		Episodes: []mapread.Run{{Kind: mapread.Regular, Start: 1, End: 12, TVDB: targets(mapread.Target{Season: 1, Episode: 1})}},
	})
	q := &provider.Query{Kind: media.Episode, External: media.ExternalIDs{TVDB: 10}, Numbering: media.Numbering{Scheme: media.TVDB, Season: 1, Episode: 5}}
	ls := animemap.Landings(x, q)
	if len(ls) != 1 || ls[0].Number != 5 {
		t.Fatalf("landings %+v; want AniDB episode 5", ls)
	}
	claims := animemap.ReadEntry([]string{"[Grp] Show S02E05.mkv", "[Grp] Show S01E05.mkv"}, true)
	claims = append(claims, animemap.ReadEntry([]string{"[Grp] Show - 05.mkv"}, true)...)
	for i, want := range []bool{false, true, true} {
		if got := claims[i].Lands(x, q, &ls[0]); got != want {
			t.Errorf("claim %+v lands %v; want %v", claims[i], got, want)
		}
	}
}

// tmdbShow is anime 1 of 12 regular episodes, on TVDB series 10 from S02E01
// and on TMDB TV show 20 from S01E01, the same episodes numbered apart.
func tmdbShow() mapread.Anime {
	ids := make([]int, 12)
	for i := range ids {
		ids[i] = 9001 + i
	}
	return mapread.Anime{
		AniDBID: 1, Type: "TV", TVDBID: 10, TMDBTVID: 20, Last: mapread.Last{Regular: 12},
		Episodes: []mapread.Run{{
			Kind: mapread.Regular, Start: 1, End: 12,
			TVDB:   targets(mapread.Target{Season: 2, Episode: 1}),
			TMDBTV: &[]mapread.TMDBTarget{{Season: 1, Episode: 1, EpisodeIDs: ids}},
		}},
	}
}

func tmdbQuery(ids media.ExternalIDs, season, episode int) *provider.Query {
	return &provider.Query{Kind: media.Episode, External: ids, Numbering: media.Numbering{Scheme: media.TMDB, Season: season, Episode: episode}}
}

// TestTMDBLandingsAndCovers: a TMDB-numbered episode lands through the map's
// TMDB TV placements, and Covers answers in the query's scheme, on its own
// show only; a version 2 map places no TMDB TV episode.
func TestTMDBLandingsAndCovers(t *testing.T) {
	x := index3(t, tmdbShow())
	q := tmdbQuery(media.ExternalIDs{TMDB: 20, TVDB: 10}, 1, 5)
	ls := animemap.Landings(x, q)
	if len(ls) != 1 || ls[0].AniDB != 1 || ls[0].Kind != mapread.Regular || ls[0].Number != 5 {
		t.Fatalf("landings %+v; want AniDB episode 5", ls)
	}
	if got := animemap.Covers(x, ls[0].Ref, q); !slices.Equal(got, []media.Numbering{{Scheme: media.TMDB, Season: 1, Episode: 5}}) {
		t.Errorf("TMDB query covers %v; want TMDB S01E05", got)
	}
	tvdb := &provider.Query{Kind: media.Episode, External: media.ExternalIDs{TMDB: 20, TVDB: 10}, Numbering: media.Numbering{Scheme: media.TVDB, Season: 2, Episode: 5}}
	if got := animemap.Covers(x, ls[0].Ref, tvdb); !slices.Equal(got, []media.Numbering{{Scheme: media.TVDB, Season: 2, Episode: 5}}) {
		t.Errorf("TVDB query covers %v; want TVDB S02E05", got)
	}
	if got := animemap.KeyedBy(q); got != media.TMDB {
		t.Errorf("KeyedBy %v; want TMDB", got)
	}
	other := tmdbQuery(media.ExternalIDs{TMDB: 21}, 1, 5)
	if ls := animemap.Landings(x, other); ls != nil {
		t.Errorf("another show lands %+v", ls)
	}
	if got := animemap.Covers(x, mapread.Ref{AniDB: 1, Kind: mapread.Regular, Number: 5}, other); got != nil {
		t.Errorf("another show covers %v", got)
	}
	v2 := tmdbShow()
	v2.TMDBTVID, v2.Episodes[0].TMDBTV = 0, nil
	if ls := animemap.Landings(index(t, v2), q); ls != nil {
		t.Errorf("a version 2 map lands %+v", ls)
	}
}

// TestLandsMarkerTMDB: under TMDB numbering a marker claim, in TVDB's
// numbering, is the landing only where the map places the landing on that
// TVDB episode of the query's series; with no TVDB series to read it on, or
// no TVDB place there, it is unverified, while a bare number lands by kind and
// number either way.
func TestLandsMarkerTMDB(t *testing.T) {
	both := index3(t, tmdbShow())
	noTVDB := tmdbShow()
	noTVDB.TVDBID, noTVDB.Episodes[0].TVDB = 0, nil
	claims := animemap.ReadEntry([]string{"[Grp] Show S02E05.mkv", "[Grp] Show S01E05.mkv", "[Grp] Show - 05.mkv"}, true)
	for _, c := range []struct {
		name           string
		x              *mapread.Index
		ids            media.ExternalIDs
		lands, offered []bool
	}{
		{"both ids", both, media.ExternalIDs{TMDB: 20, TVDB: 10}, []bool{true, false, true}, []bool{false, false, false}},
		{"no TVDB series id", both, media.ExternalIDs{TMDB: 20}, []bool{false, false, true}, []bool{true, true, false}},
		{"another TVDB series", both, media.ExternalIDs{TMDB: 20, TVDB: 11}, []bool{false, false, true}, []bool{true, true, false}},
		{"no TVDB place", index3(t, noTVDB), media.ExternalIDs{TMDB: 20, TVDB: 10}, []bool{false, false, true}, []bool{true, true, false}},
	} {
		t.Run(c.name, func(t *testing.T) {
			q := tmdbQuery(c.ids, 1, 5)
			ls := animemap.Landings(c.x, q)
			if len(ls) != 1 || ls[0].Number != 5 {
				t.Fatalf("landings %+v; want AniDB episode 5", ls)
			}
			for i := range claims {
				if got := claims[i].Lands(c.x, q, &ls[0]); got != c.lands[i] {
					t.Errorf("claim %+v lands %v; want %v", claims[i], got, c.lands[i])
				}
				if got := claims[i].Unverified(c.x, q, &ls[0]); got != c.offered[i] {
					t.Errorf("claim %+v unverified %v; want %v", claims[i], got, c.offered[i])
				}
			}
		})
	}
	tvdb := &provider.Query{Kind: media.Episode, External: media.ExternalIDs{TVDB: 10}, Numbering: media.Numbering{Scheme: media.TVDB, Season: 2, Episode: 5}}
	ls := animemap.Landings(both, tvdb)
	if len(ls) != 1 {
		t.Fatalf("landings %+v; want AniDB episode 5", ls)
	}
	for i := range claims {
		if claims[i].Unverified(both, tvdb, &ls[0]) {
			t.Errorf("claim %+v unverified under TVDB numbering", claims[i])
		}
	}
	movie := &provider.Query{Kind: media.Movie, External: media.ExternalIDs{TMDB: 20, TVDB: 10}}
	if claims[0].Lands(both, movie, &ls[0]) || claims[0].Unverified(both, movie, &ls[0]) {
		t.Error("a marker claim reads on a movie query")
	}
}
