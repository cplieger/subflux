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

// aboveCeiling is a Sonarr v5 build newer than the v5 recording's, the
// newest the adapter is verified on.
const aboveCeiling = "5.0.1.3001"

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

// TestSchemeByReadVersion is the 7.1 table: the scheme of a series by its
// ids and by the build of the read that supplied it, which is newer than
// the probe's in the "upgraded" rows.
func TestSchemeByReadVersion(t *testing.T) {
	tvdb, noID, unknown := identity{media.TVDB, 0}, identity{media.None, mediasource.ReasonNoID}, identity{media.None, mediasource.ReasonSchemeUnknown}
	verified := map[string]identity{"none": noID, "imdb only": noID, "tvdb only": tvdb, "tmdb only": noID, "both": tvdb}
	for _, c := range []struct {
		name, dir, api, upgrade string
		id                      int
		want                    map[string]identity
		unverified              bool
	}{
		{name: "v4", dir: v4Dir, api: "v3", id: fireflyV4, want: verified},
		{name: "v4 upgraded", dir: v4Dir, api: "v3", id: fireflyV4, upgrade: "4.9.9.9999", want: verified},
		{name: "v5 at the ceiling", dir: v5Dir, api: "v5", id: firefly, want: verified},
		{name: "v5 downgraded below the ceiling", dir: v5Dir, api: "v5", id: firefly, upgrade: "5.0.0.2701", want: verified},
		{
			name: "v5 upgraded above the ceiling", dir: v5Dir, api: "v5", id: firefly, upgrade: aboveCeiling, unverified: true,
			want: map[string]identity{"none": noID, "imdb only": noID, "tvdb only": tvdb, "tmdb only": unknown, "both": unknown},
		},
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
					p, err := a.Probe(t.Context())
					if err != nil {
						t.Fatal(err)
					}
					read := p.Version
					if c.upgrade != "" {
						upgrade(t, srv, c.api, c.upgrade)
						read = c.upgrade
					}
					w := walkItems(t, a)
					if w.err != nil {
						t.Fatal(w.err)
					}
					r := w.root(t, c.id)
					if got := (identity{r.Scheme, r.Unidentified}); got != c.want[ids] {
						t.Errorf("%s, %s: Scheme %v, Unidentified %v; want %v, %v", c.name, ids, got.scheme, got.reason, c.want[ids].scheme, c.want[ids].reason)
					}
					if r.External != fireflyIDs[ids] {
						t.Errorf("%s, %s: External %+v, want %+v", c.name, ids, r.External, fireflyIDs[ids])
					}
					if want := map[bool]string{true: read}[c.unverified]; r.Unverified != want {
						t.Errorf("%s, %s: Unverified %q, want %q (probe %s, read %s)", c.name, ids, r.Unverified, want, p.Version, read)
					}
					for _, it := range w.items[c.id] {
						if it.SeriesNumbering.Scheme != r.Scheme {
							t.Fatalf("%s, %s: item %s numbered in %v, its root's scheme is %v", c.name, ids, it.Native, it.SeriesNumbering.Scheme, r.Scheme)
						}
					}
				})
			})
		}
	}
}

// TestRootReadAboveCeiling is Root on a server upgraded after the probe:
// the version named is the read's.
func TestRootReadAboveCeiling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		srv := arrtest.Load(t, v5Dir)
		a, _ := adapter(t, srv, "")
		if _, err := a.Probe(t.Context()); err != nil {
			t.Fatal(err)
		}
		upgrade(t, srv, "v5", aboveCeiling)
		r, _, ok, err := a.Root(t.Context(), ref(firefly))
		if err != nil || !ok {
			t.Fatalf("Root = %v, %v", ok, err)
		}
		if r.Scheme != media.None || r.Unidentified != mediasource.ReasonSchemeUnknown || r.Unverified != aboveCeiling {
			t.Errorf("Root of both ids above the ceiling = %v, %v, %q; want None, scheme_unknown, %q", r.Scheme, r.Unidentified, r.Unverified, aboveCeiling)
		}
	})
}

// TestUnverifiedBuildLogged walks at the ceiling, above it twice and at it
// again: one Warn when the build turns unverified, naming it and the series
// left scheme_unknown, and one Info when it is verified again.
func TestUnverifiedBuildLogged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		srv := arrtest.Load(t, v5Dir)
		recorded := srv.Version()
		a, l := adapter(t, srv, "")
		walk := func() string {
			t.Helper()
			before := len(l.String())
			if w := walkItems(t, a); w.err != nil {
				t.Fatal(w.err)
			}
			return l.String()[before:]
		}
		if got := walk(); strings.Contains(got, "Sonarr build") {
			t.Errorf("a walk at the ceiling logged %q, want no build line", got)
		}
		upgrade(t, srv, "v5", aboveCeiling)
		if got := walk(); !oneLine(got, "level=WARN", "Sonarr build", "source=sonarr", "version="+aboveCeiling, "verified=5.0.0.3041", "scheme_unknown=3") {
			t.Errorf("the first walk above the ceiling logged %q, want one WARN naming the source, %s, the verified build and scheme_unknown=3", got, aboveCeiling)
		}
		if got := walk(); strings.Contains(got, "Sonarr build") {
			t.Errorf("a second walk on the same unverified build logged %q, want nothing", got)
		}
		upgrade(t, srv, "v5", recorded)
		if got := walk(); !oneLine(got, "level=INFO", "verified again", "source=sonarr", "version="+recorded) {
			t.Errorf("a walk back at the ceiling logged %q, want one INFO naming the source and %s", got, recorded)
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
