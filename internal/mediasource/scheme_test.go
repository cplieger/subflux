package mediasource_test

import (
	"testing"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
)

func numberedIn(s media.Scheme, season, ep int) media.Numbering {
	return media.Numbering{Scheme: s, Season: season, Episode: ep}
}

// TestSetKeysByRootScheme: every scheme keys the same way, by the root's
// declaration; only a TVDB series reaches the SkyHook join.
func TestSetKeysByRootScheme(t *testing.T) {
	both := media.ExternalIDs{TVDB: 81189, TMDB: 1396}
	keyOrder := mediasource.Order{ID: "official", KeyOrder: true}
	for name, tc := range map[string]struct {
		root   mediasource.Root
		item   mediasource.Item
		want   media.Numbering
		reason mediasource.Reason
		joins  int
	}{
		"a TVDB series in its key order": {
			root: mediasource.Root{Scheme: media.TVDB, External: media.ExternalIDs{TVDB: 81189}, Order: keyOrder},
			item: episode("1", 1, 2), want: numberedIn(media.TVDB, 1, 2), joins: 1,
		},
		"a TMDB series in its key order": {
			root: mediasource.Root{Scheme: media.TMDB, External: both, Order: keyOrder},
			item: mediasource.Item{Native: "1", SeriesNumbering: numberedIn(media.TMDB, 1, 2)}, want: numberedIn(media.TMDB, 1, 2),
		},
		"an IMDb series in its key order": {
			root: mediasource.Root{Scheme: media.IMDb, External: media.ExternalIDs{IMDb: 903747}, Order: keyOrder},
			item: mediasource.Item{Native: "1", SeriesNumbering: numberedIn(media.IMDb, 1, 2)}, want: numberedIn(media.IMDb, 1, 2),
		},
		"a TMDB series in another order": {
			root: mediasource.Root{Scheme: media.TMDB, External: both, Order: mediasource.Order{ID: "dvd"}},
			item: mediasource.Item{Native: "1", SeriesNumbering: numberedIn(media.TMDB, 1, 2), Absolute: 3}, reason: mediasource.ReasonOrderUnknown,
		},
		"no id, in another order": {
			root: mediasource.Root{Unidentified: mediasource.ReasonNoID, Order: mediasource.Order{ID: "dvd"}},
			item: episode("1", 1, 2), reason: mediasource.ReasonNoID,
		},
		"both ids and no authority": {
			root: mediasource.Root{Unidentified: mediasource.ReasonSchemeUnknown, External: both, Order: keyOrder},
			item: episode("1", 1, 2), reason: mediasource.ReasonSchemeUnknown,
		},
		"an episode with no number": {
			root: mediasource.Root{Scheme: media.TVDB, External: media.ExternalIDs{TVDB: 81189}, Order: keyOrder},
			item: mediasource.Item{Native: "1", Unplaced: true}, reason: mediasource.ReasonNoNumber, joins: 1,
		},
	} {
		t.Run(name, func(t *testing.T) {
			var l sourcetest.Library
			tc.root.Native, tc.root.Title = series("s"), "Show"
			l.Put(sourcetest.LibRoot{Root: tc.root, Items: []mediasource.Item{tc.item}})
			j := &fakeJoin{}
			items, _, w, err := itemsOf(t, fakeSet(t, sourcetest.NewFake(&l, allCaps), j), "src")
			if err != nil || len(w.unread) != 0 {
				t.Fatalf("Items = %v, unread %v; want the root yielded", err, w.unread)
			}
			got := items["s"][0]
			if got.Numbering != tc.want || got.Unidentified != tc.reason {
				t.Errorf("yielded Numbering %+v reason %d, want %+v and %d", got.Numbering, got.Unidentified, tc.want, tc.reason)
			}
			if tc.reason != mediasource.ReasonNone && got.Absolute != 0 {
				t.Errorf("an unkeyed item kept Absolute %d", got.Absolute)
			}
			queries := j.seen()
			if len(queries) != tc.joins {
				t.Fatalf("%d joins, want %d", len(queries), tc.joins)
			}
			if tc.item.Unplaced && len(queries[0].Episodes) != 0 {
				t.Errorf("the join was asked to place an episode with no number: %+v", queries[0].Episodes)
			}
		})
	}
}

// TestSetJoinReasons: a TVDB episode the join cannot place is
// not_in_catalogue, and a placeholder title reaches the join as missing.
func TestSetJoinReasons(t *testing.T) {
	var l sourcetest.Library
	placed := listedEpisode("1", 1, 1, "2002-12-20", "TBA")
	placed.TitleUnknown = true
	lost := listedEpisode("2", 1, 2, "2002-12-27", "Lost")
	l.Put(show("ff", 78874, dvd, placed, lost))
	j := &fakeJoin{answer: func(mediasource.JoinQuery) ([]mediasource.Joined, *mediasource.RootEvidence, error) {
		return []mediasource.Joined{{Season: 1, Episode: 11, OK: true}, {}}, nil, nil
	}}
	items, _, _, err := itemsOf(t, fakeSet(t, sourcetest.NewFake(&l, allCaps), j), "src")
	if err != nil {
		t.Fatal(err)
	}
	if got := items["ff"]; got[0].Unidentified != mediasource.ReasonNone || got[0].Title != "TBA" || got[1].Unidentified != mediasource.ReasonNotInCatalogue {
		t.Errorf("yielded %+v, want the first placed with its title kept and the second not_in_catalogue", got)
	}
	if q := j.seen()[0]; q.Episodes[0].Title != "" || q.Episodes[1].Title != "Lost" {
		t.Errorf("the join was asked titles %q and %q, want none and Lost", q.Episodes[0].Title, q.Episodes[1].Title)
	}
}

// TestSetRefusesContradictoryIdentity: a source that contradicts itself
// about a root's identity or an item's place is refused as Protocol, and
// the walk goes on.
func TestSetRefusesContradictoryIdentity(t *testing.T) {
	tvdb := mediasource.Root{Scheme: media.TVDB, External: media.ExternalIDs{TVDB: 7}, Order: mediasource.Order{KeyOrder: true}}
	for name, tc := range map[string]struct {
		root  mediasource.Root
		items []mediasource.Item
	}{
		"no scheme and no reason":        {root: mediasource.Root{External: media.ExternalIDs{TVDB: 7}}},
		"no id for its scheme":           {root: mediasource.Root{Scheme: media.TVDB, External: media.ExternalIDs{TMDB: 7}}},
		"a scheme and a reason":          {root: mediasource.Root{Scheme: media.TVDB, External: media.ExternalIDs{TVDB: 7}, Unidentified: mediasource.ReasonNoID}},
		"a scheme subflux lacks":         {root: mediasource.Root{Scheme: media.IMDb + 1, External: media.ExternalIDs{TVDB: 7}}},
		"an episode in another":          {root: tvdb, items: []mediasource.Item{{Native: "1", SeriesNumbering: numberedIn(media.TMDB, 1, 1)}}},
		"unplaced with a number":         {root: tvdb, items: []mediasource.Item{{Native: "1", Unplaced: true, SeriesNumbering: numberedIn(media.TVDB, 1, 1)}}},
		"the same file twice":            {root: tvdb, items: []mediasource.Item{{Native: "1", Variant: "9"}, {Native: "1", Variant: "9"}}},
		"a variant breaking the id rule": {root: tvdb, items: []mediasource.Item{{Native: "1", Variant: "a/b"}}},
		"a scheme episode id too large":  {root: tvdb, items: []mediasource.Item{{Native: "1", SchemeEpisodeID: 1 << 53}}},
		"a second id too large":          {root: mediasource.Root{Scheme: media.TVDB, External: media.ExternalIDs{TVDB: 7, TMDB: 1 << 53}, Order: mediasource.Order{KeyOrder: true}}},
		"no_id with an id too large":     {root: mediasource.Root{Unidentified: mediasource.ReasonNoID, External: media.ExternalIDs{IMDb: 1 << 53}}},
		"scheme_unknown with an id too large": {
			root: mediasource.Root{Unidentified: mediasource.ReasonSchemeUnknown, External: media.ExternalIDs{TVDB: 7, TMDB: 1 << 53}},
		},
		"a scheme episode id under None": {
			root:  mediasource.Root{Unidentified: mediasource.ReasonSchemeUnknown, External: media.ExternalIDs{TVDB: 7, TMDB: 8}},
			items: []mediasource.Item{{Native: "1", SchemeEpisodeID: 5}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			for i := range tc.items {
				if !tc.items[i].Unplaced && tc.items[i].SeriesNumbering == (media.Numbering{}) {
					tc.items[i].SeriesNumbering = numberedIn(media.TVDB, 1, 1)
				}
			}
			var l lib
			l.add(series("A"))
			tc.root.Native = series("B")
			l = append(l, struct {
				root  mediasource.Root
				items []mediasource.Item
			}{tc.root, tc.items})
			l.add(series("C"))
			set, _ := oneSet(t, &script{caps: allCaps, items: l.walk}, mediasource.Config{})
			var w walkLog
			if err := set.Items(t.Context(), "src", allKinds, w.yield, w.reports()); err != nil {
				t.Fatal(err)
			}
			if joined(w.yielded) != "A,C" || joined(w.unread) != "B" || w.causes[0] != mediasource.Protocol {
				t.Errorf("yielded %s unread %s causes %v, want A,C and B refused as protocol", joined(w.yielded), joined(w.unread), w.causes)
			}
		})
	}
}

// TestSetKeepsFilesOfOneItem: Native and Variant together are an item's
// identity, so two files of one episode pass; a movie's zero Order is never
// read.
func TestSetKeepsFilesOfOneItem(t *testing.T) {
	var l lib
	movie := mediasource.Root{Native: mediasource.NativeRef{ID: "m", Kind: media.Movie}, Scheme: media.TMDB, External: media.ExternalIDs{TMDB: 603}}
	l = append(l, struct {
		root  mediasource.Root
		items []mediasource.Item
	}{movie, []mediasource.Item{{Native: "m", Variant: "1"}, {Native: "m", Variant: "2"}}})
	set, _ := oneSet(t, &script{caps: allCaps, items: l.walk}, mediasource.Config{})
	var got []mediasource.Item
	if err := set.Items(t.Context(), "src", allKinds, func(_ mediasource.Root, items []mediasource.Item) error {
		got = items
		return nil
	}, (&walkLog{}).reports()); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Variant != "1" || got[1].Variant != "2" || got[0].Unidentified != mediasource.ReasonNone {
		t.Errorf("yielded %+v, want both files of m, keyed", got)
	}
}

// TestOrdersFalse: a source declaring no orders that lists a keyed series
// in another order contradicts itself and is refused as Protocol, while a
// root with no id, one with ids and no authority, and an episode with no
// number are yielded unkeyed with their reasons.
func TestOrdersFalse(t *testing.T) {
	noOrders := mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Episode: {}, media.Movie: {}}}
	both := media.ExternalIDs{TVDB: 81189, TMDB: 1396}
	keyOrder := mediasource.Order{ID: "official", KeyOrder: true}
	var l sourcetest.Library
	put := func(id string, r mediasource.Root, it mediasource.Item) {
		r.Native, r.Title = series(id), id
		l.Put(sourcetest.LibRoot{Root: r, Items: []mediasource.Item{it}})
	}
	put("noid", mediasource.Root{Unidentified: mediasource.ReasonNoID, Order: dvd}, episode("1", 1, 1))
	put("unknown", mediasource.Root{Unidentified: mediasource.ReasonSchemeUnknown, External: both}, episode("2", 1, 1))
	put("unplaced", mediasource.Root{Scheme: media.TVDB, External: both, Order: keyOrder}, mediasource.Item{Native: "3", Unplaced: true})
	put("dvd", mediasource.Root{Scheme: media.TVDB, External: both, Order: dvd}, episode("4", 1, 1))
	items, _, w, err := itemsOf(t, fakeSet(t, sourcetest.NewFake(&l, noOrders), &fakeJoin{}), "src")
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[mediasource.NativeID]mediasource.Reason{
		"noid": mediasource.ReasonNoID, "unknown": mediasource.ReasonSchemeUnknown, "unplaced": mediasource.ReasonNoNumber,
	} {
		if got := items[id]; len(got) != 1 || got[0].Unidentified != want || got[0].Numbering != (media.Numbering{}) {
			t.Errorf("%s yielded %+v, want one unkeyed item with reason %d", id, got, want)
		}
	}
	if joined(w.unread) != "dvd" || w.causes[0] != mediasource.Protocol {
		t.Errorf("unread %s causes %v, want dvd refused as protocol", joined(w.unread), w.causes)
	}
}
