package tmdbcatalogue_test

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"testing"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
	"github.com/cplieger/subflux/internal/seriesorder"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/tmdbcatalogue"
	"go.yaml.in/yaml/v4"
)

var fakeRef = mediasource.NativeRef{ID: "s", Kind: media.Episode}

// listedRoot is the series as a source lists it in the DVD group's order f
// serves, one file per episode, each item's native id its TMDB episode id,
// which withIDs also lists as the episode's own id.
func listedRoot(f *tmdbcatalogue.FakeTMDB, withIDs bool) sourcetest.LibRoot {
	byID := map[uint64]tmdbcatalogue.FakeEpisode{}
	for _, eps := range f.Series[series].Seasons {
		for _, e := range eps {
			byID[e.ID] = e
		}
	}
	ids := media.ExternalIDs{TMDB: series}
	r := sourcetest.LibRoot{Root: mediasource.Root{
		Native: fakeRef, Title: "Fake", External: ids, Scheme: media.TMDB,
		Order: mediasource.Order{ID: "dvd", Label: "DVD", Catalogue: dvdGroup},
	}}
	for season, group := range f.Groups[dvdGroup].Groups {
		for i, id := range group {
			e := byID[id]
			r.Items = append(r.Items, mediasource.Item{
				Native: mediasource.NativeID(fmt.Sprint(id)), External: ids, Title: e.Title, AirDate: e.AirDate,
				VideoPath:       fmt.Sprintf("/tv/fake/%d.mkv", id),
				SeriesNumbering: media.Numbering{Scheme: media.TMDB, Season: season, Episode: i + 1},
			})
			if withIDs {
				r.Items[len(r.Items)-1].SchemeEpisodeID = id
			}
		}
	}
	return r
}

type catalogueRig struct {
	f   *tmdbcatalogue.FakeTMDB
	lib *sourcetest.Library
	set *mediasource.Set
	db  *statedb.Store
}

// newCatalogueRig is a source and the store the scan loop observes each
// walk into, over a Set whose TMDB catalogue is seriesorder over the real
// TMDB reader and the fake server.
func newCatalogueRig(t *testing.T) *catalogueRig {
	t.Helper()
	db, err := statedb.Open(filepath.Join(t.TempDir(), "subflux.bolt"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte("default:\n  - tag: en\n"), &doc); err != nil {
		t.Fatal(err)
	}
	p, errs := language.ParsePolicy(doc.Content[0])
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	if err := db.Activate(t.Context(), statedb.Activation{Sources: []media.SourceID{"src"}, Languages: p}); err != nil {
		t.Fatal(err)
	}
	r := &catalogueRig{f: fakeSeries(), lib: &sourcetest.Library{}, db: db}
	r.token(t, true)
	return r
}

// token builds the Set as the app does with a TMDB token in the settings,
// or without one, when no TMDB catalogue is built.
func (r *catalogueRig) token(t *testing.T, set bool) {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	var cats []mediasource.OrderCatalogue
	if set {
		cats = append(cats, seriesorder.New(tmdbcatalogue.NewOver(r.f, "test-token"), r.db, log))
	}
	caps := mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Episode: {Orders: true}}}
	var err error
	r.set, err = mediasource.NewSet([]mediasource.AdapterKind{sourcetest.FakeKind("fake", sourcetest.NewFake(r.lib, caps))},
		[]mediasource.Config{{ID: "src", Type: "fake"}}, mediasource.Deps{Logger: log}, cats)
	if err != nil {
		t.Fatal(err)
	}
}

// walk is one complete whole pass, as the scan loop runs it, answering the
// one root the Set yields.
func (r *catalogueRig) walk(t *testing.T) (mediasource.Root, []mediasource.Item) {
	t.Helper()
	ctx := t.Context()
	pass, err := r.db.BeginPass(ctx, "src", statedb.PassScope{Kinds: []media.Kind{media.Episode}})
	if err != nil {
		t.Fatal(err)
	}
	var root mediasource.Root
	var items []mediasource.Item
	n := 0
	err = r.set.Items(ctx, "src", []media.Kind{media.Episode}, func(rt mediasource.Root, it []mediasource.Item) error {
		root, items, n = rt, it, n+1
		return r.db.ObserveItems(ctx, "src", pass, rt, it)
	}, mediasource.Unread{
		Root: func(ref mediasource.NativeRef, se *mediasource.SourceError) error {
			return fmt.Errorf("root %s unread: %w", ref.ID, se)
		},
		Kind: func(k media.Kind, se *mediasource.SourceError) error { return fmt.Errorf("kind %d unread: %w", k, se) },
	})
	if err != nil || n != 1 {
		t.Fatalf("Items = %v after %d roots; want the series yielded", err, n)
	}
	if _, err := r.db.FinishPass(ctx, "src", pass, true, statedb.PassEnd{Cursor: statedb.KeepCursor()}); err != nil {
		t.Fatal(err)
	}
	return root, items
}

// keyOf is the key of TMDB episode id at its place in the series' seasons.
func (r *catalogueRig) keyOf(t *testing.T, id uint64) media.Key {
	t.Helper()
	for season, eps := range r.f.Series[series].Seasons {
		for _, e := range eps {
			if e.ID != id {
				continue
			}
			k, ok := media.Choose(media.Episode, media.ExternalIDs{TMDB: series}, media.Numbering{Scheme: media.TMDB, Season: season, Episode: e.Number})
			if !ok {
				t.Fatalf("no key for episode %d", id)
			}
			return k
		}
	}
	t.Fatalf("the fake series lacks episode %d", id)
	return media.Key{}
}

func nativeOf(it *mediasource.Item) uint64 {
	var id uint64
	_, _ = fmt.Sscan(string(it.Native), &id)
	return id
}

// wantKeyed fails unless the root was read and every listed episode is
// keyed at its season place, in the Set's answer and in the store, under a
// root not preserved; it returns each key's file instance.
func (r *catalogueRig) wantKeyed(t *testing.T, root *mediasource.Root, items []mediasource.Item) map[media.Key]statedb.InstanceID {
	t.Helper()
	if root.Outcome != (mediasource.Outcome{}) {
		t.Errorf("outcome %+v; want a reading", root.Outcome)
	}
	inst := map[media.Key]statedb.InstanceID{}
	for i := range items {
		it := &items[i]
		k := r.keyOf(t, nativeOf(it))
		if got, ok := media.Choose(media.Episode, it.External, it.Numbering); !ok || got != k || it.Unidentified != mediasource.ReasonNone {
			t.Errorf("episode %s keyed %v (%v, reason %d); want %v", it.Native, got, ok, it.Unidentified, k)
		}
		row, found, err := r.db.ItemRow(t.Context(), k)
		if err != nil || !found || row.Item.Native != it.Native {
			t.Errorf("store holds %v: %q, found %v, err %v; want episode %s", k, row.Item.Native, found, err, it.Native)
		}
		if _, sr, _, _ := r.db.Item(t.Context(), k); sr.Outcome.Preserved {
			t.Errorf("%v's root stored preserved; want it read", k)
		}
		inst[k] = row.Inst
	}
	return inst
}

// wantOrderUnknown fails unless the root was read with every episode
// unnumbered, order_unknown, listed so on the Unidentified page, its keys
// held out of the library and no usable evidence.
func (r *catalogueRig) wantOrderUnknown(t *testing.T, root *mediasource.Root, items []mediasource.Item) {
	t.Helper()
	if root.Outcome != (mediasource.Outcome{}) {
		t.Errorf("outcome %+v; want a reading", root.Outcome)
	}
	for i := range items {
		it := &items[i]
		if it.Numbering != (media.Numbering{}) || it.Unidentified != mediasource.ReasonOrderUnknown {
			t.Errorf("episode %s numbered %+v, reason %d; want none, order_unknown", it.Native, it.Numbering, it.Unidentified)
		}
		if _, found, err := r.db.ItemRow(t.Context(), r.keyOf(t, nativeOf(it))); err != nil || found {
			t.Errorf("episode %s's key listed (%v, %v); want it held", it.Native, found, err)
		}
	}
	rows, _, err := r.db.Unidentified(t.Context(), "", 500)
	if err != nil || len(rows) != len(items) {
		t.Fatalf("Unidentified = %d rows, %v; want the %d episodes", len(rows), err, len(items))
	}
	for i := range rows {
		if rows[i].Item.Unidentified != mediasource.ReasonOrderUnknown {
			t.Errorf("episode %s listed with reason %d; want order_unknown", rows[i].Item.Native, rows[i].Item.Unidentified)
		}
	}
	if ev, found := r.evidence(t); found {
		t.Errorf("usable evidence %v; want none", ev.Bound.Catalogue.Fetched)
	}
	r.wantPreserved(t, nil)
}

// lock gives each key's file an English subtitle and locks the key on it,
// title state a key keeps only while it is stored or held.
func (r *catalogueRig) lock(t *testing.T, keyed map[media.Key]statedb.InstanceID) {
	t.Helper()
	en, _ := language.Parse("en")
	for _, inst := range keyed {
		if err := r.db.PutExternal(t.Context(), inst, []statedb.LocalFile{{Name: fmt.Sprintf("%d.en.srt", inst), Tag: en}}); err != nil {
			t.Fatal(err)
		}
		if err := r.db.SetLock(t.Context(), inst, en, language.Standard, true); err != nil {
			t.Fatal(err)
		}
	}
}

// wantLocked fails unless every key of keyed is stored at its file
// instance, its English pair still locked.
func (r *catalogueRig) wantLocked(t *testing.T, keyed map[media.Key]statedb.InstanceID) {
	t.Helper()
	for k, inst := range keyed {
		row, found, err := r.db.ItemRow(t.Context(), k)
		if err != nil || !found || row.Inst != inst {
			t.Errorf("store holds %v: instance %v, found %v, err %v; want instance %v", k, row.Inst, found, err, inst)
		}
		if len(row.Coverage) != 1 || !row.Coverage[0].Locked {
			t.Errorf("%v's coverage %+v; want its English pair locked", k, row.Coverage)
		}
	}
}

func (r *catalogueRig) evidence(t *testing.T) (mediasource.RootEvidence, bool) {
	t.Helper()
	ev, found, err := r.db.RootEvidence(t.Context(), "src", fakeRef)
	if err != nil {
		t.Fatal(err)
	}
	return ev, found
}

// wantPreserved fails unless the store's conditions name exactly want as
// preserved roots, which a restart's alert is seeded from.
func (r *catalogueRig) wantPreserved(t *testing.T, want []statedb.PreservedRoot) {
	t.Helper()
	c, err := r.db.SourceConditions(t.Context(), "src")
	if err != nil || !slices.Equal(c.Preserved, want) {
		t.Errorf("stored preserved roots %+v, %v; want %+v", c.Preserved, err, want)
	}
}

// The real TMDB catalogue through a refused token, recovery, the token's
// removal and return, and a group TMDB stops listing, with episode ids
// listed and without: each pass keys the episodes, preserves the root or
// marks the order unknown, and no pass loses a stored key or reading.
func TestRealCatalogueOutcomes(t *testing.T) {
	for _, withIDs := range []bool{true, false} {
		t.Run(fmt.Sprintf("episode ids %v", withIDs), func(t *testing.T) { realCatalogueOutcomes(t, withIDs) })
	}
}

func realCatalogueOutcomes(t *testing.T, withIDs bool) {
	r := newCatalogueRig(t)
	r.lib.Put(listedRoot(r.f, withIDs))
	root, items := r.walk(t)
	keyed := r.wantKeyed(t, &root, items)
	r.lock(t, keyed)
	first, found := r.evidence(t)
	if !found || first.Bound.Catalogue.Scheme != media.TMDB || first.Bound.Catalogue.ID != series {
		t.Fatalf("evidence %+v, %v after the first walk; want TMDB's reading of series %d", first.Bound.Catalogue, found, series)
	}

	// TMDB swaps the DVD group's last two episodes and the source lists the
	// swap, while TMDB refuses the token: the kept reading places the new
	// list wrongly, so the root is preserved and nothing stored moves.
	r.f.Set(func(f *tmdbcatalogue.FakeTMDB) {
		g := f.Groups[dvdGroup]
		g.Groups = [][]uint64{{90}, {12, 11, 14, 13}}
		f.Groups[dvdGroup], f.Status = g, http.StatusUnauthorized
	})
	r.lib.Put(listedRoot(r.f, withIDs))
	t.Run("a 401 preserves the root, the token named", func(t *testing.T) {
		root, items := r.walk(t)
		if c := root.Outcome.Cause; !root.Outcome.Preserved || c == nil || c.Cause != mediasource.Unauthorized || !errors.Is(c, mediasource.ErrOrderUnavailable) {
			t.Errorf("outcome %+v; want preserved, cause unauthorized", root.Outcome)
		}
		if seen := r.f.Set(func(*tmdbcatalogue.FakeTMDB) {}); len(seen) == 0 || seen[0].Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("TMDB asked %d times; want the walk asking with the token", len(seen))
		}
		r.wantLocked(t, keyed)
		if ev, found := r.evidence(t); !found || !ev.Bound.Catalogue.Fetched.Equal(first.Bound.Catalogue.Fetched) {
			t.Errorf("evidence fetched %v, found %v; want the first reading %v kept", ev.Bound.Catalogue.Fetched, found, first.Bound.Catalogue.Fetched)
		}
		r.wantPreserved(t, []statedb.PreservedRoot{{Root: fakeRef, Title: "Fake", Cause: mediasource.Unauthorized, Scheme: media.TMDB}})
		if len(items) != len(keyed) {
			t.Errorf("%d items yielded; want %d", len(items), len(keyed))
		}
	})

	r.f.Set(func(f *tmdbcatalogue.FakeTMDB) { f.Status = 0 })
	var second mediasource.RootEvidence
	t.Run("recovery keys the new list", func(t *testing.T) {
		root, items := r.walk(t)
		r.wantKeyed(t, &root, items)
		r.wantLocked(t, keyed)
		var found bool
		if second, found = r.evidence(t); !found || !second.Bound.Catalogue.Fetched.After(first.Bound.Catalogue.Fetched) {
			t.Errorf("evidence fetched %v, found %v; want a reading newer than %v", second.Bound.Catalogue.Fetched, found, first.Bound.Catalogue.Fetched)
		}
		r.wantPreserved(t, nil)
	})

	r.token(t, false)
	r.f.Set(func(*tmdbcatalogue.FakeTMDB) {})
	t.Run("the token removed is order_unknown", func(t *testing.T) {
		root, items := r.walk(t)
		r.wantOrderUnknown(t, &root, items)
		if seen := r.f.Set(func(*tmdbcatalogue.FakeTMDB) {}); len(seen) != 0 {
			t.Errorf("TMDB asked %d times with no token; want none", len(seen))
		}
	})

	r.token(t, true)
	t.Run("the token's return reclaims every key", func(t *testing.T) {
		root, items := r.walk(t)
		r.wantKeyed(t, &root, items)
		r.wantLocked(t, keyed)
		if ev, found := r.evidence(t); !found || ev.Bound.Catalogue.Fetched.Before(second.Bound.Catalogue.Fetched) {
			t.Errorf("evidence fetched %v, found %v; want a reading usable again", ev.Bound.Catalogue.Fetched, found)
		}
	})

	// TMDB stops listing the DVD group while the source lists the first
	// order again: the catalogue answered and lacks the order.
	r.f.Set(func(f *tmdbcatalogue.FakeTMDB) {
		s := f.Series[series]
		s.Groups = nil
		f.Series[series] = s
		g := f.Groups[dvdGroup]
		g.Groups = [][]uint64{{90}, {12, 11, 13, 14}}
		f.Groups[dvdGroup] = g
	})
	r.lib.Put(listedRoot(r.f, withIDs))
	t.Run("an absent group is order_unknown", func(t *testing.T) {
		root, items := r.walk(t)
		r.wantOrderUnknown(t, &root, items)
	})
}
