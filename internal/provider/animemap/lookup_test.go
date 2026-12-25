package animemap_test

import (
	"bytes"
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

// TestLandsMarker: a marker claim lands only through its TVDB place, never
// by the episode number its marker carries, so "S02E05" is not AniDB episode
// 5 placed on S01E05, while a bare "05" is.
func TestLandsMarker(t *testing.T) {
	x := index(t, mapread.Anime{
		AniDBID: 1, Type: "TV", TVDBID: 10, Last: mapread.Last{Regular: 12},
		Episodes: []mapread.Run{{Kind: mapread.Regular, Start: 1, End: 12, TVDB: targets(mapread.Target{Season: 1, Episode: 1})}},
	})
	q := &provider.Query{Kind: media.Episode, External: media.ExternalIDs{TVDB: 10}, Numbering: media.Numbering{Season: 1, Episode: 5}}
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

// TestMerge: a placed reading of a track replaces an offered one, and nothing
// replaces a placed one.
func TestMerge(t *testing.T) {
	offered, placed := provider.Candidate{Release: "offered", Unconfirmed: true}, provider.Candidate{Release: "placed", Placed: true}
	for _, c := range []struct {
		kept, other provider.Candidate
		want        string
	}{{offered, placed, "placed"}, {placed, offered, "placed"}, {offered, offered, "offered"}} {
		animemap.Merge(&c.kept, &c.other)
		if c.kept.Release != c.want {
			t.Errorf("%s, want %s", c.kept.Release, c.want)
		}
	}
}

// TestKeyed: a film by its TMDB id and an episode by its series' TVDB id, and by
// nothing else.
func TestKeyed(t *testing.T) {
	all := media.ExternalIDs{TVDB: 1, TMDB: 2, IMDb: 3}
	for _, c := range []struct {
		kind media.Kind
		ids  media.ExternalIDs
		want media.Scheme
	}{
		{media.Movie, all, media.TMDB},
		{media.Episode, all, media.TVDB},
		{media.Movie, media.ExternalIDs{TVDB: 1, IMDb: 3}, media.None},
		{media.Episode, media.ExternalIDs{TMDB: 2, IMDb: 3}, media.None},
		{0, all, media.None},
	} {
		q := &provider.Query{Kind: c.kind, External: c.ids}
		if got := animemap.KeyedBy(q); got != c.want || animemap.Keyed(q) != (c.want != media.None) {
			t.Errorf("%v with %+v: %v, want %v", c.kind, c.ids, got, c.want)
		}
	}
}

// TestDefaultSupersededAtSlot: where the map only takes it for granted that the
// numbers match, a landing it states outweighs that.
func TestDefaultSupersededAtSlot(t *testing.T) {
	stated := mapread.Anime{
		AniDBID: 2, Type: "OVA", TVDBID: 10, Last: mapread.Last{Regular: 1},
		Episodes: []mapread.Run{{Kind: mapread.Regular, Start: 1, End: 1, TVDB: targets(mapread.Target{Season: 2, Episode: 5})}},
	}
	def := tmdbShow()
	def.Episodes[0].TVDB = targets(mapread.Target{Season: 2, Episode: 1, Default: true})
	x := index3(t, def, stated)
	for episode, want := range map[int]mapread.Ref{
		5: {AniDB: 2, Kind: mapread.Regular, Number: 1},
		6: {AniDB: 1, Kind: mapread.Regular, Number: 6},
	} {
		q := &provider.Query{Kind: media.Episode, External: media.ExternalIDs{TVDB: 10}, Numbering: media.Numbering{Season: 2, Episode: episode}}
		ls := animemap.Landings(x, q)
		if len(ls) != 1 || ls[0].Ref != want {
			t.Fatalf("2x%02d lands on %+v, want %+v", episode, ls, want)
		}
		claims := animemap.ReadEntry([]string{"[Grp] Show S02E05.mkv", "[Grp] Show S02E06.mkv"}, true)
		if claims[episode-5].Lands(x, q, &ls[0]) != true || claims[6-episode].Lands(x, q, &ls[0]) {
			t.Errorf("2x%02d: the wrong file lands", episode)
		}
	}
}

// TestMark: only what the map states of one whole episode is certain.
func TestMark(t *testing.T) {
	def := tmdbShow()
	def.Episodes[0].TVDB = targets(mapread.Target{Season: 2, Episode: 1, Default: true})
	stated := tmdbShow()
	stated.Episodes[0].TVDB = targets(mapread.Target{Season: 2, Episode: 1})
	five := mapread.Ref{AniDB: 1, Kind: mapread.Regular, Number: 5}
	q := &provider.Query{Kind: media.Episode, External: media.ExternalIDs{TVDB: 10}, Numbering: media.Numbering{Season: 2, Episode: 5}}
	for _, c := range []struct {
		name                string
		anime               mapread.Anime
		file                string
		placed, unconfirmed bool
	}{
		{"stated", stated, "[Grp] Show - 05.mkv", true, false},
		{"taken for granted", def, "[Grp] Show - 05.mkv", false, false},
		{"a file of two", stated, "[Grp] Show S02E05E06.mkv", false, true},
	} {
		var got provider.Candidate
		animemap.Mark(&got, index3(t, c.anime), five, c.file, q)
		if got.Placed != c.placed || got.Unconfirmed != c.unconfirmed {
			t.Errorf("%s: placed %t, unconfirmed %t; want %t, %t", c.name, got.Placed, got.Unconfirmed, c.placed, c.unconfirmed)
		}
	}
}

func TestANumberNoTitleCanHave(t *testing.T) {
	q := &provider.Query{Kind: media.Episode, External: media.ExternalIDs{TVDB: 1<<40 + 10}, Numbering: media.Numbering{Season: 2, Episode: 5}}
	if ls := animemap.Landings(index3(t, tmdbShow()), q); len(ls) != 0 {
		t.Errorf("it lands on %+v", ls)
	}
}
