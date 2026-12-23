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

func index(t *testing.T, anime ...mapread.Anime) *mapread.Index {
	t.Helper()
	return indexOf(t, &mapread.Document{Version: 2, Anime: anime})
}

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
// and on TMDB TV show 20 from S01E03, so each episode has three numbers.
func tmdbShow() mapread.Anime {
	return mapread.Anime{
		AniDBID: 1, Type: "TV", TVDBID: 10, TMDBTVID: 20, Last: mapread.Last{Regular: 12},
		Episodes: []mapread.Run{{
			Kind: mapread.Regular, Start: 1, End: 12,
			TVDB:   targets(mapread.Target{Season: 2, Episode: 1}),
			TMDBTV: &[]mapread.TMDBTarget{{Season: 1, Episode: 3, EpisodeIDs: []int{9001, 9002, 9003, 9004, 9005, 9006, 9007, 9008, 9009, 9010, 9011, 9012}}},
		}},
	}
}

func tmdbQuery(ids media.ExternalIDs, at media.Numbering) *provider.Query {
	at.Scheme = media.TMDB
	return &provider.Query{Kind: media.Episode, External: ids, Numbering: at}
}

func tvdbQuery(series uint64, at media.Numbering) *provider.Query {
	at.Scheme = media.TVDB
	return &provider.Query{Kind: media.Episode, External: media.ExternalIDs{TVDB: series}, Numbering: at}
}

func TestTMDBLandingsAndCovers(t *testing.T) {
	special := mapread.Anime{
		AniDBID: 2, Type: "TV", TMDBTVID: 20, Last: mapread.Last{Regular: 1, Special: 1},
		Episodes: []mapread.Run{
			{Kind: mapread.Regular, Start: 1, End: 1, TMDBTV: &[]mapread.TMDBTarget{
				{Season: 3, Episode: 1, EpisodeIDs: []int{9101}}, {Season: 3, Episode: 2, EpisodeIDs: []int{9102}}, {Show: 21, Season: 1, Episode: 1, EpisodeIDs: []int{9201}},
			}},
			{Kind: mapread.Special, Start: 1, End: 1, TMDBTV: &[]mapread.TMDBTarget{{Season: 0, Episode: 4, EpisodeIDs: []int{9104}}}},
		},
	}
	x := index3(t, tmdbShow(), special)
	q := tmdbQuery(media.ExternalIDs{TMDB: 20, TVDB: 10}, media.Numbering{Season: 1, Episode: 7})
	ls := animemap.Landings(x, q)
	if len(ls) != 1 || ls[0].AniDB != 1 || ls[0].Kind != mapread.Regular || ls[0].Number != 5 {
		t.Fatalf("landings %+v; want AniDB episode 5", ls)
	}
	if got := animemap.Covers(x, ls[0].Ref, q); !slices.Equal(got, []media.Numbering{{Scheme: media.TMDB, Season: 1, Episode: 7}}) {
		t.Errorf("TMDB query covers %v; want TMDB S01E07", got)
	}
	if got := animemap.Covers(x, ls[0].Ref, tvdbQuery(10, media.Numbering{Season: 2, Episode: 5})); !slices.Equal(got, []media.Numbering{{Scheme: media.TVDB, Season: 2, Episode: 5}}) {
		t.Errorf("TVDB query covers %v; want TVDB S02E05", got)
	}
	if got := animemap.KeyedBy(q); got != media.TMDB {
		t.Errorf("KeyedBy %v; want TMDB", got)
	}
	split := mapread.Ref{AniDB: 2, Kind: mapread.Regular, Number: 1}
	if got := animemap.Covers(x, split, tmdbQuery(media.ExternalIDs{TMDB: 20}, media.Numbering{Season: 3, Episode: 1})); !slices.Equal(got, []media.Numbering{{Scheme: media.TMDB, Season: 3, Episode: 1}, {Scheme: media.TMDB, Season: 3, Episode: 2}}) {
		t.Errorf("a split episode covers %v on show 20; want S03E01 and S03E02", got)
	}
	if got := animemap.Covers(x, split, tmdbQuery(media.ExternalIDs{TMDB: 21}, media.Numbering{Season: 1, Episode: 1})); !slices.Equal(got, []media.Numbering{{Scheme: media.TMDB, Season: 1, Episode: 1}}) {
		t.Errorf("a split episode covers %v on show 21; want S01E01", got)
	}
	sq := tmdbQuery(media.ExternalIDs{TMDB: 20}, media.Numbering{Season: 0, Episode: 4})
	special1 := mapread.Ref{AniDB: 2, Kind: mapread.Special, Number: 1}
	if ls := animemap.Landings(x, sq); len(ls) != 1 || ls[0].Ref != special1 {
		t.Errorf("season 0 lands %+v; want AniDB 2 special 1", ls)
	}
	if got := animemap.Covers(x, special1, sq); !slices.Equal(got, []media.Numbering{{Scheme: media.TMDB, Season: 0, Episode: 4}}) {
		t.Errorf("AniDB 2 special 1 covers %v; want TMDB S00E04", got)
	}
	other := tmdbQuery(media.ExternalIDs{TMDB: 22}, media.Numbering{Season: 1, Episode: 7})
	if ls := animemap.Landings(x, other); ls != nil {
		t.Errorf("another show lands %+v", ls)
	}
	if got := animemap.Covers(x, mapread.Ref{AniDB: 1, Kind: mapread.Regular, Number: 5}, other); got != nil {
		t.Errorf("another show covers %v", got)
	}
	v2 := tmdbShow()
	v2.TMDBTVID, v2.Episodes[0].TMDBTV = 0, nil
	x2 := index(t, v2)
	if ls := animemap.Landings(x2, q); ls != nil {
		t.Errorf("a version 2 map lands %+v", ls)
	}
	if got := animemap.Covers(x2, mapread.Ref{AniDB: 1, Kind: mapread.Regular, Number: 5}, q); got != nil {
		t.Errorf("a version 2 map covers %v under TMDB numbering", got)
	}
}

func TestLandsMarkerTMDB(t *testing.T) {
	both := index3(t, tmdbShow())
	noTVDB := tmdbShow()
	noTVDB.TVDBID, noTVDB.Episodes[0].TVDB = 0, nil
	claims := animemap.ReadEntry([]string{"[Grp] Show S02E05.mkv", "[Grp] Show S01E07.mkv", "[Grp] Show - 05.mkv"}, true)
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
			q := tmdbQuery(c.ids, media.Numbering{Season: 1, Episode: 7})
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
	at := animemap.Landings(both, tmdbQuery(media.ExternalIDs{TMDB: 20, TVDB: 10}, media.Numbering{Season: 1, Episode: 7}))
	five := &at[0]
	if tv := tvdbQuery(11, media.Numbering{Season: 2, Episode: 5}); claims[0].Unverified(both, tv, five) {
		t.Error("a marker claim is unverified under TVDB numbering, on a series the landing is not on")
	}
	movie := &provider.Query{Kind: media.Movie, External: media.ExternalIDs{TMDB: 20}}
	if claims[0].Lands(both, movie, five) || claims[0].Unverified(both, movie, five) || animemap.Covers(both, five.Ref, movie) != nil {
		t.Error("a marker claim or Covers reads on a movie query")
	}
}

func TestDefaultSupersededAtSlot(t *testing.T) {
	stated := mapread.Anime{
		AniDBID: 2, Type: "OVA", TVDBID: 10, Last: mapread.Last{Regular: 1},
		Episodes: []mapread.Run{{Kind: mapread.Regular, Start: 1, End: 1, TVDB: targets(mapread.Target{Season: 2, Episode: 5})}},
	}
	five := mapread.Ref{AniDB: 1, Kind: mapread.Regular, Number: 5}
	q := tmdbQuery(media.ExternalIDs{TMDB: 20, TVDB: 10}, media.Numbering{Season: 1, Episode: 7})
	c := animemap.ReadEntry([]string{"[Grp] Show S02E05.mkv", "[Grp] Show S02E06.mkv", "[Grp] Show S03E05.mkv"}, true)
	landing := func(t *testing.T, x *mapread.Index) *mapread.Landing {
		t.Helper()
		ls := animemap.Landings(x, q)
		if len(ls) != 1 || ls[0].Ref != five {
			t.Fatalf("landings %+v; want AniDB 1 episode 5", ls)
		}
		return &ls[0]
	}
	t.Run("the only default", func(t *testing.T) {
		def := tmdbShow()
		def.Episodes[0].TVDB = targets(mapread.Target{Season: 2, Episode: 1, Default: true})
		x := index3(t, def, stated)
		if got := animemap.Covers(x, five, tvdbQuery(10, media.Numbering{Season: 2, Episode: 5})); got != nil {
			t.Errorf("the superseded default covers %v", got)
		}
		if got := animemap.Covers(x, mapread.Ref{AniDB: 1, Kind: mapread.Regular, Number: 6}, tvdbQuery(10, media.Numbering{Season: 2, Episode: 6})); !slices.Equal(got, []media.Numbering{{Scheme: media.TVDB, Season: 2, Episode: 6}}) {
			t.Errorf("an uncontested default covers %v; want TVDB S02E06", got)
		}
		l := landing(t, x)
		if c[0].Lands(x, q, l) || !c[0].Unverified(x, q, l) {
			t.Error("S02E05, stated as another anime, lands on the default's episode or is not offered")
		}
		if c[1].Lands(x, q, l) {
			t.Error("S02E06, the next default episode, lands on episode 5")
		}
	})
	t.Run("beside an uncontested default", func(t *testing.T) {
		def := tmdbShow()
		def.Episodes[0].TVDB = targets(mapread.Target{Season: 2, Episode: 1, Default: true}, mapread.Target{Season: 3, Episode: 1, Default: true})
		x := index3(t, def, stated)
		if got := animemap.Covers(x, five, tvdbQuery(10, media.Numbering{Season: 3, Episode: 5})); !slices.Equal(got, []media.Numbering{{Scheme: media.TVDB, Season: 3, Episode: 5}}) {
			t.Errorf("episode 5 covers %v; want TVDB S03E05 alone", got)
		}
		l := landing(t, x)
		if c[0].Lands(x, q, l) || c[0].Unverified(x, q, l) {
			t.Error("S02E05, stated as another anime, lands on episode 5 or is offered beside its S03E05 default")
		}
		if !c[2].Lands(x, q, l) {
			t.Error("S03E05, episode 5's uncontested default, does not land")
		}
	})
}

func TestMerge(t *testing.T) {
	s7 := media.Numbering{Scheme: media.TMDB, Season: 1, Episode: 7}
	s8 := media.Numbering{Scheme: media.TMDB, Season: 1, Episode: 8}
	cases := []struct {
		name             string
		kept, next, want provider.Candidate
	}{
		{"a placed reading replaces an offer", provider.Candidate{Release: "a", Unconfirmed: true}, provider.Candidate{Release: "b", Covers: []media.Numbering{s7}}, provider.Candidate{Release: "b", Covers: []media.Numbering{s7}}},
		{"an offer leaves a placed reading", provider.Candidate{Release: "a", Covers: []media.Numbering{s7}}, provider.Candidate{Release: "b", Unconfirmed: true}, provider.Candidate{Release: "a", Covers: []media.Numbering{s7}}},
		{"a second placed reading adds what it covers", provider.Candidate{Release: "a", Covers: []media.Numbering{s7}}, provider.Candidate{Release: "b", Covers: []media.Numbering{s8, s7}}, provider.Candidate{Release: "a", Covers: []media.Numbering{s7, s8}}},
		{"a second offer leaves the first", provider.Candidate{Release: "a", Unconfirmed: true}, provider.Candidate{Release: "b", Unconfirmed: true}, provider.Candidate{Release: "a", Unconfirmed: true}},
	}
	for i := range cases {
		c := &cases[i]
		t.Run(c.name, func(t *testing.T) {
			kept := c.kept
			animemap.Merge(&kept, &c.next)
			if kept.Release != c.want.Release || kept.Unconfirmed != c.want.Unconfirmed || !slices.Equal(kept.Covers, c.want.Covers) {
				t.Errorf("merged %+v; want %+v", kept, c.want)
			}
		})
	}
}
