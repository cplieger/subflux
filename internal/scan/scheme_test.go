package scan_test

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
	"github.com/cplieger/subflux/internal/statedb"
)

// TestOrdersFalseStoresUnidentified: through the Set and the store, a
// source without orders that lists a series with no id, one with ids and
// no authority, and an episode with no number has each stored as an
// unidentified sighting, none refused, beside the series' keyed episode.
func TestOrdersFalseStoresUnidentified(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		caps := mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Episode: {Changes: true}}, Folders: true}
		r := newRig(t, caps, daily)
		both := media.ExternalIDs{TVDB: 81189, TMDB: 1396}
		numbered := func(id mediasource.NativeID) mediasource.Item {
			return mediasource.Item{Native: id, VideoPath: "/tv/" + string(id) + ".mkv", SeriesNumbering: media.Numbering{Scheme: media.TVDB, Season: 1, Episode: 1}}
		}
		put := func(id mediasource.NativeID, root mediasource.Root, items ...mediasource.Item) {
			root.Native, root.Title = mediasource.NativeRef{ID: id, Kind: media.Episode}, "Show "+string(id)
			r.lib.Put(sourcetest.LibRoot{Root: root, Items: items})
		}
		put("1", mediasource.Root{Unidentified: mediasource.ReasonNoID}, numbered("11"))
		put("2", mediasource.Root{Unidentified: mediasource.ReasonSchemeUnknown, External: both}, numbered("21"))
		put("3", mediasource.Root{Scheme: media.TVDB, External: both, Order: mediasource.Order{ID: "official", KeyOrder: true}},
			numbered("31"), mediasource.Item{Native: "32", Unplaced: true, VideoPath: "/tv/32.mkv"})
		r.start(t)
		advance(30 * time.Second)
		if _, ok := r.alert(sourceAlert); ok {
			t.Error("the walk raised a source alert, want every root read")
		}
		if got := r.listed(t); !slices.Equal(got, []string{"Show 3"}) {
			t.Errorf("listed %v, want the keyed series alone", got)
		}
		rowsPage, err := r.db.Unidentified(t.Context(), statedb.From{}, 10)
		rows := rowsPage.Rows
		if err != nil {
			t.Fatal(err)
		}
		var got []mediasource.NativeID
		for _, row := range rows {
			got = append(got, row.Item.Native)
		}
		slices.Sort(got)
		if !slices.Equal(got, []mediasource.NativeID{"11", "21", "32"}) {
			t.Errorf("unidentified sightings %v, want 11, 21 and 32", got)
		}
	})
}
