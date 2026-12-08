package sonarr_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/arr/arrtest"
)

// newerBuild is a Sonarr v5 build newer than the v5 recording's.
const newerBuild = "5.0.1.3001"

// idSets edit one series' list entry to each set of ids it can carry.
var idSets = map[string]func(map[string]any){
	"none":      func(s map[string]any) { s["tvdbId"], s["tmdbId"], s["imdbId"] = 0, 0, "" },
	"imdb only": func(s map[string]any) { s["tvdbId"], s["tmdbId"] = 0, 0 },
	"tvdb only": func(s map[string]any) { s["tmdbId"], s["imdbId"] = 0, "" },
	"tmdb only": func(s map[string]any) { s["tvdbId"], s["imdbId"] = 0, "" },
	"both":      func(map[string]any) {},
}

// fireflyIDs are Firefly's recorded ids under each of idSets.
var fireflyIDs = map[string]media.ExternalIDs{
	"none":      {},
	"imdb only": {IMDb: 303461},
	"tvdb only": {TVDB: 78874},
	"tmdb only": {TMDB: 1437},
	"both":      {TVDB: 78874, TMDB: 1437, IMDb: 303461},
}

// upgrade makes srv answer as build version, its status included, as a
// server upgraded in place would.
func upgrade(t *testing.T, srv *arrtest.Server, api, version string) {
	t.Helper()
	srv.SetVersion(version)
	rewrite(t, srv, "/api/"+api+"/system/status", "system-status.json", func(s map[string]any) { s["version"] = version })
}

type identity struct {
	scheme media.Scheme
	reason mediasource.Reason
}

// TestSchemeByIDs: on every build, a series with a TVDB id is TVDB and
// keys by it, one with a TMDB id and no TVDB id is scheme_unknown, since
// Sonarr does not yet say which id it manages a series by, and one with
// neither is no_id. The "upgraded" rows read from a newer build than the
// probe's.
func TestSchemeByIDs(t *testing.T) {
	tvdb, noID, unknown := identity{media.TVDB, 0}, identity{media.None, mediasource.ReasonNoID}, identity{media.None, mediasource.ReasonSchemeUnknown}
	want := map[string]identity{"none": noID, "imdb only": noID, "tvdb only": tvdb, "tmdb only": unknown, "both": tvdb}
	for _, c := range []struct {
		name, dir, api, upgrade string
		id                      int
	}{
		{name: "v4", dir: v4Dir, api: "v3", id: fireflyV4},
		{name: "v4 upgraded", dir: v4Dir, api: "v3", id: fireflyV4, upgrade: "4.9.9.9999"},
		{name: "v5", dir: v5Dir, api: "v5", id: firefly},
		{name: "v5 upgraded", dir: v5Dir, api: "v5", id: firefly, upgrade: newerBuild},
	} {
		for ids, edit := range idSets {
			t.Run(c.name+", "+ids, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					srv := arrtest.Load(t, c.dir)
					rewrite(t, srv, "/api/"+c.api+"/series", "series.json", func(s map[string]any) {
						if s["id"] == float64(c.id) {
							edit(s)
						}
					})
					a, _ := adapter(t, srv, "")
					if _, err := a.Probe(t.Context()); err != nil {
						t.Fatal(err)
					}
					if c.upgrade != "" {
						upgrade(t, srv, c.api, c.upgrade)
					}
					w := walkItems(t, a)
					if w.err != nil {
						t.Fatal(w.err)
					}
					r := w.root(t, c.id)
					if got := (identity{r.Scheme, r.Unidentified}); got != want[ids] {
						t.Errorf("%s, %s: Scheme %v, Unidentified %v; want %v, %v", c.name, ids, got.scheme, got.reason, want[ids].scheme, want[ids].reason)
					}
					if r.External != fireflyIDs[ids] {
						t.Errorf("%s, %s: External %+v, want %+v", c.name, ids, r.External, fireflyIDs[ids])
					}
					keyed(t, c.name+", "+ids, &r, w.items[c.id])
				})
			})
		}
	}
}

// keyed checks that every item is numbered in its root's scheme and that a
// TVDB root's numbered items key by its TVDB id.
func keyed(t *testing.T, name string, r *mediasource.Root, items []mediasource.Item) {
	t.Helper()
	var n int
	for _, it := range items {
		if it.SeriesNumbering.Scheme != r.Scheme {
			t.Fatalf("%s: item %s numbered in %v, its root's scheme is %v", name, it.Native, it.SeriesNumbering.Scheme, r.Scheme)
		}
		if r.Scheme != media.TVDB || it.SeriesNumbering.Episode == 0 {
			continue
		}
		k, ok := media.Choose(media.Episode, r.External, it.SeriesNumbering)
		if !ok || !strings.HasPrefix(k.String(), "tvdb-"+itoa(int(r.External.TVDB))+"-") {
			t.Errorf("%s: item %s keys as %v, %v; want a tvdb-%d key", name, it.Native, k, ok, r.External.TVDB)
		}
		n++
	}
	if r.Scheme == media.TVDB && n == 0 {
		t.Errorf("%s: no numbered item to key", name)
	}
}

// TestRootReadOnNewerBuild is Root on a server upgraded after the probe to
// a newer v5 build: a series with both ids is still TVDB and keys by it.
func TestRootReadOnNewerBuild(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		srv := arrtest.Load(t, v5Dir)
		a, _ := adapter(t, srv, "")
		if _, err := a.Probe(t.Context()); err != nil {
			t.Fatal(err)
		}
		upgrade(t, srv, "v5", newerBuild)
		r, its, ok, err := a.Root(t.Context(), ref(firefly))
		if err != nil || !ok {
			t.Fatalf("Root = %v, %v", ok, err)
		}
		if r.Scheme != media.TVDB || r.Unidentified != 0 {
			t.Errorf("Root of both ids on %s = %v, %v; want TVDB", newerBuild, r.Scheme, r.Unidentified)
		}
		keyed(t, "Root on "+newerBuild, &r, its)
	})
}

// TestLogNamesSource: the adapter's own lines carry its source id.
func TestLogNamesSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		srv := arrtest.Load(t, v5Dir)
		a, l := adapter(t, srv, "")
		if _, err := a.Probe(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := l.String(); !oneLine(got, "level=INFO", "source server version", "source=sonarr", "version="+srv.Version()) {
			t.Errorf("the probe logged %q, want one INFO naming the source and its version", got)
		}
	})
}

// oneLine reports whether one line of log holds every part.
func oneLine(log string, parts ...string) bool {
	for line := range strings.Lines(log) {
		if !slices.ContainsFunc(parts, func(p string) bool { return !strings.Contains(line, p) }) {
			return true
		}
	}
	return false
}

// recordedEpisode is the part of a recorded episode the item facts come from.
type recordedEpisode struct {
	Title  string `json:"title"`
	ID     int    `json:"id"`
	TVDBID int    `json:"tvdbId"`
	FileID int    `json:"episodeFileId"`
}

// TestEpisodeFacts checks each recorded episode's TVDB id, file id and
// placeholder title against the item, under TVDB and under None: the walk
// yields exactly the recorded episodes, TBA titles and files two episodes
// share among them.
func TestEpisodeFacts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var tba, shared int
		for _, c := range []struct {
			dir, file string
			series    int
		}{{v5Dir, "episode-254.json", shoah}, {v5Dir, "episode-2188.json", firefly}, {v4Dir, "episode-133.json", fireflyV4}} {
			var recs []recordedEpisode
			if err := json.Unmarshal(arrtest.Load(t, c.dir).Body(c.file), &recs); err != nil {
				t.Fatal(err)
			}
			byID := map[mediasource.NativeID]recordedEpisode{}
			fileUses := map[int]int{}
			for _, e := range recs {
				byID[mediasource.NativeID(itoa(e.ID))] = e
				if e.FileID > 0 {
					fileUses[e.FileID]++
				}
			}
			for _, ids := range []string{"both", "none"} {
				srv := arrtest.Load(t, c.dir)
				rewrite(t, srv, "/api/"+map[string]string{v5Dir: "v5", v4Dir: "v3"}[c.dir]+"/series", "series.json", func(s map[string]any) {
					if s["id"] == float64(c.series) {
						idSets[ids](s)
					}
				})
				w := walkItems(t, first(adapter(t, srv, "")))
				if w.err != nil || len(w.unread) != 0 {
					t.Fatalf("%s %s: walk = %v, unread %v", c.file, ids, w.err, w.unread)
				}
				w.root(t, c.series)
				got := map[mediasource.NativeID]bool{}
				for _, it := range w.items[c.series] {
					e, ok := byID[it.Native]
					if !ok || got[it.Native] {
						t.Fatalf("%s %s: item %s is not recorded or is yielded twice", c.file, ids, it.Native)
					}
					got[it.Native] = true
					wantEp := uint64(0)
					if ids == "both" && e.TVDBID > 0 {
						wantEp = uint64(e.TVDBID)
					}
					wantVariant := mediasource.NativeID("")
					if e.FileID > 0 {
						wantVariant = mediasource.NativeID(itoa(e.FileID))
						if fileUses[e.FileID] > 1 {
							shared++
						}
					}
					if e.Title == "TBA" {
						tba++
					}
					if it.SchemeEpisodeID != wantEp || it.Variant != wantVariant || it.TitleUnknown != (e.Title == "TBA") || it.Title != e.Title {
						t.Errorf("%s %s: item %s = SchemeEpisodeID %d, Variant %q, TitleUnknown %v, Title %q; want %d, %q, %v, %q",
							c.file, ids, it.Native, it.SchemeEpisodeID, it.Variant, it.TitleUnknown, it.Title, wantEp, wantVariant, e.Title == "TBA", e.Title)
					}
				}
				if len(got) != len(byID) {
					t.Errorf("%s %s: %d items yielded, want the %d recorded", c.file, ids, len(got), len(byID))
				}
			}
		}
		if tba == 0 || shared == 0 {
			t.Errorf("the recordings yielded %d TBA items and %d sharing a file, want some of each", tba, shared)
		}
	})
}

// TestOrderNamesCatalogueOrder: a TVDB series' non-key order names TVDB's
// season type; its key order and a series under None name none.
func TestOrderNamesCatalogueOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := walkItems(t, first(adapter(t, arrtest.Load(t, v5Dir), "")))
		for _, c := range []struct {
			id   int
			want mediasource.Order
		}{
			{shoah, mediasource.Order{ID: "official", Label: "Aired Order", KeyOrder: true}},
			{firefly, mediasource.Order{ID: "dvd", Label: "DVD Order", Catalogue: "dvd"}},
			{monogatari, mediasource.Order{ID: "alternate", Label: "Book Order", Catalogue: "alternate"}},
		} {
			if got := w.root(t, c.id).Order; got != c.want {
				t.Errorf("series %d Order = %+v, want %+v", c.id, got, c.want)
			}
		}
		srv := arrtest.Load(t, v5Dir)
		rewrite(t, srv, "/api/v5/series", "series.json", idSets["none"])
		none := walkItems(t, first(adapter(t, srv, "")))
		if none.err != nil || len(none.roots) != 3 {
			t.Fatalf("walk under None = %v with %d roots, want 3", none.err, len(none.roots))
		}
		for _, r := range none.roots {
			if r.Order.KeyOrder || r.Order.Catalogue != "" {
				t.Errorf("series %s under None: Order %+v, want no key order and no catalogue order", r.Native.ID, r.Order)
			}
		}
	})
}
