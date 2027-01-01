package mediasource_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/language/languagetest"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/statedb/statedbtest"
)

// fakeJoin is a catalogue of scheme of, TVDB when None, recording each
// query and answering through answer, else each listed episode at its own
// place.
type fakeJoin struct {
	answer  func(mediasource.JoinQuery) ([]mediasource.Joined, *mediasource.RootEvidence, error)
	queries []mediasource.JoinQuery
	mu      sync.Mutex
	of      media.Scheme
}

func (j *fakeJoin) Scheme() media.Scheme { return cmp.Or(j.of, media.TVDB) }

func (j *fakeJoin) Join(ctx context.Context, q mediasource.JoinQuery) ([]mediasource.Joined, *mediasource.RootEvidence, error) {
	j.mu.Lock()
	j.queries = append(j.queries, q)
	answer := j.answer
	j.mu.Unlock()
	if answer == nil {
		return sourcetest.OwnPlaces{Of: j.Scheme()}.Join(ctx, q)
	}
	return answer(q)
}

func (j *fakeJoin) seen() []mediasource.JoinQuery {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.Clone(j.queries)
}

var errListedOtherwise = fmt.Errorf("%w: 2 episodes are listed otherwise than SkyHook lists them", mediasource.ErrOrderUnavailable)

var dvd = mediasource.Order{ID: "dvd", Label: "DVD Order", Catalogue: "dvd"}

// fakeSet is a Set of one Fake source per id, every one over f, with j
// its one catalogue, or none when j is nil.
func fakeSet(t *testing.T, f *sourcetest.Fake, j *fakeJoin, ids ...media.SourceID) *mediasource.Set {
	t.Helper()
	if len(ids) == 0 {
		ids = []media.SourceID{"src"}
	}
	cfgs := make([]mediasource.Config, len(ids))
	for i, id := range ids {
		cfgs[i] = mediasource.Config{ID: id, Type: "fake"}
	}
	var cats []mediasource.OrderCatalogue
	if j != nil {
		cats = append(cats, j)
	}
	set, err := mediasource.NewSet([]mediasource.AdapterKind{sourcetest.FakeKind("fake", f)}, cfgs, mediasource.Deps{Logger: slog.New(slog.DiscardHandler)}, cats)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// show is an episode root in order, with its TVDB id on root and items,
// unidentified with no id when tvdb is 0.
func show(id string, tvdb uint64, order mediasource.Order, items ...mediasource.Item) sourcetest.LibRoot {
	r := mediasource.Root{Native: series(id), Title: "Show " + id, External: media.ExternalIDs{TVDB: tvdb}, Order: order, Scheme: media.TVDB}
	if tvdb == 0 {
		r.Scheme, r.Unidentified = media.None, mediasource.ReasonNoID
	}
	for i := range items {
		items[i].External = r.External
	}
	return sourcetest.LibRoot{Root: r, Items: items}
}

func listedEpisode(id string, season, ep int, date, title string) mediasource.Item {
	it := episode(id, season, ep)
	it.AirDate, it.Title = date, title
	return it
}

func numbering(season, ep int) media.Numbering {
	return media.Numbering{Scheme: media.TVDB, Season: season, Episode: ep}
}

// itemsOf walks src and returns what it yielded per root, and the unread.
func itemsOf(t *testing.T, set *mediasource.Set, src media.SourceID) (map[mediasource.NativeID][]mediasource.Item, map[mediasource.NativeID]mediasource.Root, *walkLog, error) {
	t.Helper()
	items := map[mediasource.NativeID][]mediasource.Item{}
	roots := map[mediasource.NativeID]mediasource.Root{}
	var w walkLog
	err := set.Items(t.Context(), src, allKinds, func(r mediasource.Root, it []mediasource.Item) error {
		items[r.Native.ID], roots[r.Native.ID] = it, r
		return w.yield(r, it)
	}, w.reports())
	return items, roots, &w, err
}

func TestSetKeysAired(t *testing.T) {
	var l sourcetest.Library
	serenity := listedEpisode("1", 1, 1, "2002-12-20", "Serenity")
	serenity.Numbering = numbering(1, 1)
	l.Put(show("ff", 78874, dvd, serenity))
	aired := listedEpisode("2", 2, 3, "2012-04-15", "Blackwater")
	aired.Absolute = 19
	l.Put(show("got", 121361, mediasource.Order{ID: "official", KeyOrder: true}, aired))
	j := &fakeJoin{answer: func(q mediasource.JoinQuery) ([]mediasource.Joined, *mediasource.RootEvidence, error) {
		if q.Order.KeyOrder {
			return sourcetest.OwnPlaces{Of: media.TVDB}.Join(t.Context(), q)
		}
		return []mediasource.Joined{{Season: 1, Episode: 11, Absolute: 1, OK: true}}, nil, nil
	}}
	set := fakeSet(t, sourcetest.NewFake(&l, allCaps), j)
	items, _, _, err := itemsOf(t, set, "src")
	if err != nil {
		t.Fatal(err)
	}
	if got := items["ff"][0]; got.Numbering != numbering(1, 11) || got.Absolute != 1 || got.SeriesNumbering != numbering(1, 1) {
		t.Errorf("DVD S01E01 yielded Numbering %+v Absolute %d SeriesNumbering %+v, want aired S01E11, 1 and DVD S01E01", got.Numbering, got.Absolute, got.SeriesNumbering)
	}
	if got := items["got"][0]; got.Numbering != numbering(2, 3) || got.Absolute != 19 {
		t.Errorf("an aired-order episode yielded %+v absolute %d, want its own S02E03 and 19", got.Numbering, got.Absolute)
	}
	_, out, found, err := set.Root(t.Context(), "src", series("ff"))
	if err != nil || !found || out[0].Numbering != numbering(1, 11) {
		t.Errorf("Root = %v %v %+v, want the joined key", found, err, out)
	}
}

func TestSetJoinUnavailablePreserved(t *testing.T) {
	var l sourcetest.Library
	for i := range 5 {
		l.Put(show(fmt.Sprint("r", i), uint64(100+i), dvd, episode("1", 1, 1)))
	}
	j := &fakeJoin{answer: func(q mediasource.JoinQuery) ([]mediasource.Joined, *mediasource.RootEvidence, error) {
		if q.ID < 104 {
			return nil, nil, errListedOtherwise
		}
		return sourcetest.OwnPlaces{Of: media.TVDB}.Join(t.Context(), q)
	}}
	set := fakeSet(t, sourcetest.NewFake(&l, allCaps), j)
	_, roots, w, err := itemsOf(t, set, "src")
	if err != nil || len(w.unread) != 0 || joined(w.yielded) != "r0,r1,r2,r3,r4" {
		t.Fatalf("Items = %v, unread %s, yielded %s; want all five yielded", err, joined(w.unread), joined(w.yielded))
	}
	for i := range 4 {
		r := roots[mediasource.NativeID(fmt.Sprint("r", i))]
		wantPreserved(t, &r)
		if ae, ok := errors.AsType[*mediasource.OrderUnavailableError](r.Outcome.Cause); !ok || ae.Err.Error() != errListedOtherwise.Error() {
			t.Errorf("cause %v, want an OrderUnavailableError with the join's reason", r.Outcome.Cause)
		}
		if text := r.Outcome.Cause.Error(); !strings.Contains(text, "the episode order of a root cannot be read now") || strings.Contains(text, "Show") {
			t.Errorf("cause %q, want it naming neither the root's id nor the series' title", text)
		}
	}
	r4 := roots["r4"]
	wantRead(t, &r4)
	r, _, found, err := set.Root(t.Context(), "src", series("r0"))
	if err != nil || !found {
		t.Fatalf("Root = %v, %v; want the root, preserved", found, err)
	}
	wantPreserved(t, &r)
}

// A join the catalogue refused its token for preserves the root with cause
// Unauthorized and the root's scheme, so the alert names the token; an
// outage stays Unreachable.
func TestSetJoinRefusedPreservedUnauthorized(t *testing.T) {
	refused := fmt.Errorf("%w: %w", mediasource.ErrOrderUnavailable, mediasource.ErrCatalogueRefused)
	for name, tc := range map[string]struct {
		err  error
		want mediasource.Cause
	}{"refused": {refused, mediasource.Unauthorized}, "outage": {errListedOtherwise, mediasource.Unreachable}} {
		t.Run(name, func(t *testing.T) {
			var l sourcetest.Library
			root := show("r", 100, dvd, episode("1", 1, 1))
			root.Root.Scheme, root.Root.External = media.TMDB, media.ExternalIDs{TMDB: 100}
			root.Items[0].External, root.Items[0].SeriesNumbering.Scheme = root.Root.External, media.TMDB
			l.Put(root)
			j := &fakeJoin{of: media.TMDB, answer: func(mediasource.JoinQuery) ([]mediasource.Joined, *mediasource.RootEvidence, error) {
				return nil, nil, tc.err
			}}
			r, _, found, err := fakeSet(t, sourcetest.NewFake(&l, allCaps), j).Root(t.Context(), "src", series("r"))
			if err != nil || !found {
				t.Fatalf("Root = %v, %v; want the root, preserved", found, err)
			}
			if c := r.Outcome.Cause; !r.Outcome.Preserved || c == nil || c.Cause != tc.want || !errors.Is(c, mediasource.ErrOrderUnavailable) {
				t.Errorf("outcome %+v, want preserved, its cause %v wrapping ErrOrderUnavailable", r.Outcome, tc.want)
			}
			if oe, ok := errors.AsType[*mediasource.OrderUnavailableError](r.Outcome.Cause); !ok || oe.Scheme != media.TMDB {
				t.Errorf("cause %v, want an OrderUnavailableError of scheme TMDB", r.Outcome.Cause)
			}
		})
	}
}

func TestSetCarriesJoinEvidence(t *testing.T) {
	var l sourcetest.Library
	l.Put(show("ff", 78874, dvd, episode("1", 1, 1)))
	l.Put(show("untagged", 0, dvd, episode("1", 1, 1)))
	stale := evidence(t, 1, time.Now())
	movie := sourcetest.LibRoot{Root: mediasource.Root{Native: mediasource.NativeRef{ID: "m", Kind: media.Movie}, Evidence: &stale, Unidentified: mediasource.ReasonNoID}, Items: []mediasource.Item{{Native: "m"}}}
	l.Put(movie)
	want := evidence(t, 78874, time.Now())
	j := &fakeJoin{answer: func(q mediasource.JoinQuery) ([]mediasource.Joined, *mediasource.RootEvidence, error) {
		joined, _, err := sourcetest.OwnPlaces{Of: media.TVDB}.Join(t.Context(), q)
		return joined, &want, err
	}}
	set := fakeSet(t, sourcetest.NewFake(&l, allCaps), j)
	_, roots, _, err := itemsOf(t, set, "src")
	if err != nil {
		t.Fatal(err)
	}
	if got := roots["ff"].Evidence; got == nil || got.Bound.Catalogue.ID != 78874 {
		t.Errorf("the joined root carries %v, want the join's evidence", got)
	}
	if roots["untagged"].Evidence != nil || roots["m"].Evidence != nil {
		t.Error("a root that joins nothing carries evidence")
	}
	if q := j.seen(); len(q) != 1 || q[0].ID != 78874 {
		t.Errorf("joined %d roots, want Firefly alone", len(q))
	}
}

// TestSetJoinNotOK: an episode the key order lacks is kept by its own id, whatever order the
// source shows, and not at all without one.
func TestSetJoinNotOK(t *testing.T) {
	byID, _ := media.ByID(media.TVDB, 4711)
	t.Run("the DVD order", func(t *testing.T) { joinNotOK(t, dvd, 4711, byID, mediasource.ReasonNone) })
	t.Run("an alternate order", func(t *testing.T) {
		joinNotOK(t, mediasource.Order{ID: "alt", Catalogue: "group-7"}, 4711, byID, mediasource.ReasonNone)
	})
	t.Run("no id", func(t *testing.T) { joinNotOK(t, dvd, 0, media.Numbering{}, mediasource.ReasonNotInCatalogue) })
}

func joinNotOK(t *testing.T, order mediasource.Order, id uint64, want media.Numbering, why mediasource.Reason) {
	var l sourcetest.Library
	it := episode("1", 1, 3)
	it.Absolute, it.Numbering, it.SchemeEpisodeID = 3, numbering(1, 3), id
	l.Put(show("office", 73244, order, it))
	set := fakeSet(t, sourcetest.NewFake(&l, allCaps), &fakeJoin{answer: func(mediasource.JoinQuery) ([]mediasource.Joined, *mediasource.RootEvidence, error) {
		return []mediasource.Joined{{}}, nil, nil
	}})
	items, _, _, err := itemsOf(t, set, "src")
	if err != nil {
		t.Fatal(err)
	}
	if got := items["office"][0]; got.Numbering != want || got.Absolute != 0 || got.Unidentified != why {
		t.Errorf("an unplaced episode yielded %+v absolute %d for %v, want %+v for %v", got.Numbering, got.Absolute, got.Unidentified, want, why)
	}
}

func TestSetJoinQueryNamesSource(t *testing.T) {
	var l sourcetest.Library
	fr, _ := language.Parse("fr")
	r := show("ff", 78874, dvd, listedEpisode("1", 1, 1, "2002-12-20", "Serenity"), listedEpisode("2", 1, 2, "2002-09-20", "The Train Job"))
	r.Root.Language = fr
	r.Items[0].Absolute = 7
	l.Put(r)
	j := &fakeJoin{}
	set := fakeSet(t, sourcetest.NewFake(&l, allCaps), j, "a", "b")
	for _, src := range []media.SourceID{"a", "b"} {
		if _, _, _, err := itemsOf(t, set, src); err != nil {
			t.Fatal(err)
		}
	}
	q := j.seen()
	if len(q) != 2 || q[0].Source != "a" || q[1].Source != "b" {
		t.Fatalf("queries %+v, want one per source", q)
	}
	want := []mediasource.Listed{{AirDate: "2002-12-20", Title: "Serenity", Season: 1, Episode: 1, Absolute: 7}, {AirDate: "2002-09-20", Title: "The Train Job", Season: 1, Episode: 2}}
	if got := q[0]; got.Root != series("ff") || got.ID != 78874 || got.Order != dvd || got.Language != fr || got.Display != "Fake" || !slices.Equal(got.Episodes, want) {
		t.Errorf("query %+v, want the root, its series, order, language, its kind's display and episodes in the source's order", got)
	}
}

func TestSetJoinStoreErrorFailsCall(t *testing.T) {
	errDisk := errors.New("could not read the root's evidence: disk gone")
	for name, answer := range map[string]func(mediasource.JoinQuery) ([]mediasource.Joined, *mediasource.RootEvidence, error){
		"a store failure": func(mediasource.JoinQuery) ([]mediasource.Joined, *mediasource.RootEvidence, error) {
			return nil, nil, errDisk
		},
		"a short join answer": func(mediasource.JoinQuery) ([]mediasource.Joined, *mediasource.RootEvidence, error) {
			return nil, nil, nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			var l sourcetest.Library
			l.Put(show("ff", 78874, dvd, episode("1", 1, 1)))
			set := fakeSet(t, sourcetest.NewFake(&l, allCaps), &fakeJoin{answer: answer})
			var se *mediasource.SourceError
			_, _, w, err := itemsOf(t, set, "src")
			if err == nil || errors.As(err, &se) || len(w.unread)+len(w.yielded) != 0 {
				t.Errorf("Items = %v (unread %v), want the call failed with no *SourceError", err, w.unread)
			}
			if _, _, _, err := set.Root(t.Context(), "src", series("ff")); err == nil || errors.As(err, &se) {
				t.Errorf("Root = %v, want the call failed with no *SourceError", err)
			}
			if name == "a store failure" && !errors.Is(err, errDisk) {
				t.Errorf("Items = %v, want the store's error", err)
			}
		})
	}
}

func TestSetJoinCancelled(t *testing.T) {
	var l sourcetest.Library
	l.Put(show("ff", 78874, dvd, episode("1", 1, 1)))
	ctx, cancel := context.WithCancel(t.Context())
	set := fakeSet(t, sourcetest.NewFake(&l, allCaps), &fakeJoin{answer: func(mediasource.JoinQuery) ([]mediasource.Joined, *mediasource.RootEvidence, error) {
		cancel()
		return nil, nil, context.Canceled
	}})
	var w walkLog
	if err := set.Items(ctx, "src", allKinds, w.yield, w.reports()); !errors.Is(err, context.Canceled) || len(w.unread) != 0 {
		t.Errorf("Items = %v unread %v, want the cancellation and no unread root", err, w.unread)
	}
}

func TestNewSetRefusesBadCatalogues(t *testing.T) {
	f := sourcetest.NewFake(&sourcetest.Library{}, allCaps)
	kinds := []mediasource.AdapterKind{sourcetest.FakeKind("fake", f)}
	cfgs := []mediasource.Config{{ID: "src", Type: "fake"}}
	refused := map[string][]mediasource.OrderCatalogue{
		"a nil catalogue":        {nil},
		"a typed nil catalogue":  {(*fakeJoin)(nil)},
		"two of one scheme":      {&fakeJoin{of: media.TMDB}, &fakeJoin{}, &fakeJoin{of: media.TMDB}},
		"one of no scheme":       {sourcetest.OwnPlaces{}},
		"one of an unknown kind": {sourcetest.OwnPlaces{Of: media.IMDb + 1}},
	}
	for name, cats := range refused {
		if set, err := mediasource.NewSet(kinds, cfgs, mediasource.Deps{}, cats); err == nil || set != nil {
			t.Errorf("NewSet with %s = %v, %v; want a refusal", name, set, err)
		}
	}
	set, err := mediasource.NewSet(kinds, cfgs, mediasource.Deps{}, nil)
	if err != nil {
		t.Fatalf("NewSet with no catalogue = %v; want a Set", err)
	}
	set.Close()
}

// TestMediaServerDepsHoldNoCatalogue: Deps, which every adapter's and
// media server's New receives, carries no OrderCatalogue.
func TestMediaServerDepsHoldNoCatalogue(t *testing.T) {
	join := reflect.TypeFor[mediasource.OrderCatalogue]()
	deps := reflect.TypeFor[mediasource.Deps]()
	for f := range deps.Fields() {
		if f.Type.Implements(join) || f.Type == join {
			t.Errorf("Deps.%s can carry an OrderCatalogue", f.Name)
		}
	}
}

// evidence is one valid reading of tvdb in DVD order: S01E01 aired S01E11.
func evidence(t *testing.T, tvdb uint64, fetched time.Time) mediasource.RootEvidence {
	t.Helper()
	ev := mediasource.RootEvidence{Bound: mediasource.SeriesEvidence{
		Catalogue: mediasource.Catalogue{
			Fetched: fetched.UTC().Round(0),
			Scheme:  media.TVDB, ID: tvdb,
			Episodes: []mediasource.CatalogueEpisode{{AirDate: "2002-12-20", ID: 297989, Season: 1, Episode: 11, Absolute: 1}},
			Orders:   []mediasource.CatalogueOrder{{ID: "dvd", Label: "DVD Order", Places: []mediasource.Place{{Season: 1, Episode: 1, Listed: true}}}},
		},
		Titles: []mediasource.TitleSet{{Language: "eng", Found: true, Titles: []mediasource.EpisodeTitle{{Title: "Serenity", ID: 297989}}}},
	}}
	if err := ev.Validate(); err != nil {
		t.Fatal(err)
	}
	return ev
}

// library is a statedb under t.TempDir with src active, wanting en.
func library(t *testing.T, src media.SourceID) *statedb.Store {
	t.Helper()
	s := statedbtest.Open(t)
	p := languagetest.Policy(t, "en")
	statedbtest.AddSources(t, s, src)
	if err := s.Activate(t.Context(), statedb.Activation{Languages: p}); err != nil {
		t.Fatal(err)
	}
	return s
}

// wholePass is one complete whole pass of src through set into s, keeping
// the roots reported unread, as scan's pass does.
func wholePass(t *testing.T, s *statedb.Store, set *mediasource.Set, src media.SourceID) []mediasource.NativeRef {
	t.Helper()
	p := s.BeginRead(src, statedb.Scope{})
	var keep []mediasource.NativeRef
	err := set.Items(t.Context(), src, allKinds, func(r mediasource.Root, items []mediasource.Item) error {
		_, err := p.Report(t.Context(), &r, items)
		return err
	}, mediasource.Unread{Root: func(ref mediasource.NativeRef, _ *mediasource.SourceError) error {
		keep = append(keep, ref)
		return nil
	}})
	if err != nil {
		t.Fatalf("Items: %v", err)
	}
	if err := p.End(t.Context(), statedb.End{Whole: true, Unread: keep}); err != nil {
		t.Fatalf("FinishPass: %v", err)
	}
	return keep
}

func episodeKey(t *testing.T, tvdb uint64, season, ep int) media.Key {
	t.Helper()
	k, ok := media.Choose(media.Episode, media.ExternalIDs{TVDB: tvdb}, numbering(season, ep))
	if !ok {
		t.Fatalf("no key for %d S%02dE%02d", tvdb, season, ep)
	}
	return k
}

func TestSetStaleDisagreementRetiresNothing(t *testing.T) {
	s := library(t, "src")
	var l sourcetest.Library
	pilot := listedEpisode("1", 1, 1, "2002-12-20", "Serenity")
	pilot.VideoPath = "/tv/Firefly/Firefly - S01E01.mkv"
	l.Put(show("ff", 78874, dvd, pilot))
	j := &fakeJoin{answer: func(mediasource.JoinQuery) ([]mediasource.Joined, *mediasource.RootEvidence, error) {
		return []mediasource.Joined{{Season: 1, Episode: 11, Absolute: 1, OK: true}}, nil, nil
	}}
	set := fakeSet(t, sourcetest.NewFake(&l, allCaps), j)
	wholePass(t, s, set, "src")
	k := episodeKey(t, 78874, 1, 11)
	row, found, err := statedbtest.ItemRow(t.Context(), s, k)
	if err != nil || !found {
		t.Fatalf("ItemRow = %v, %v after the keyed pass", found, err)
	}
	en, _ := language.Parse("en")
	if err := s.PutExternal(t.Context(), row.Inst, []statedb.LocalFile{{Name: "Firefly - S01E11.en.srt", Tag: en}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLock(t.Context(), row.Inst, en, language.Standard, true); err != nil {
		t.Fatal(err)
	}

	j.mu.Lock()
	j.answer = func(mediasource.JoinQuery) ([]mediasource.Joined, *mediasource.RootEvidence, error) {
		return nil, nil, errListedOtherwise
	}
	j.mu.Unlock()
	if keep := wholePass(t, s, set, "src"); len(keep) != 0 {
		t.Fatalf("the pass kept %v, want the root preserved, not unread", keep)
	}
	row, found, err = statedbtest.ItemRow(t.Context(), s, k)
	if err != nil || !found || len(row.Coverage) == 0 || !slices.ContainsFunc(row.Coverage, func(c statedb.CoverageRow) bool { return c.Locked }) {
		t.Errorf("after the preserved pass ItemRow = %v %v, coverage %+v; want the record, its coverage and its lock", found, err, row.Coverage)
	}
	r, _, found, err := set.Root(t.Context(), "src", series("ff"))
	if err != nil || !found || !r.Outcome.Preserved {
		t.Errorf("a batch's Root = %v, %v, outcome %+v; want the root, preserved", found, err, r.Outcome)
	}
}

func TestSetEvidenceWrittenWithKeys(t *testing.T) {
	s := library(t, "src")
	var l sourcetest.Library
	l.Put(show("ff", 78874, dvd, listedEpisode("1", 1, 1, "2002-12-20", "Serenity")))
	r1 := evidence(t, 78874, time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC))
	unavailable := map[uint64]bool{}
	var mu sync.Mutex
	j := &fakeJoin{answer: func(q mediasource.JoinQuery) ([]mediasource.Joined, *mediasource.RootEvidence, error) {
		mu.Lock()
		defer mu.Unlock()
		if unavailable[q.ID] {
			return nil, nil, errListedOtherwise
		}
		ev := r1
		return []mediasource.Joined{{Season: 1, Episode: 11, Absolute: 1, OK: true}}, &ev, nil
	}}
	set := fakeSet(t, sourcetest.NewFake(&l, allCaps), j)
	stored := func(id string) (mediasource.RootEvidence, bool) {
		t.Helper()
		ev, found, err := s.RootEvidence(t.Context(), "src", series(id))
		if err != nil {
			t.Fatal(err)
		}
		return ev, found
	}
	wholePass(t, s, set, "src")
	if got, found := stored("ff"); !found || !got.Bound.Catalogue.Fetched.Equal(r1.Bound.Catalogue.Fetched) {
		t.Fatalf("RootEvidence = %+v %v, want R1 stored with the keys", got, found)
	}

	mu.Lock()
	unavailable[78874] = true
	mu.Unlock()
	l.Put(show("new", 4242, dvd, episode("1", 1, 1)))
	mu.Lock()
	unavailable[4242] = true
	mu.Unlock()
	wholePass(t, s, set, "src")
	if got, found := stored("ff"); !found || !got.Bound.Catalogue.Fetched.Equal(r1.Bound.Catalogue.Fetched) {
		t.Errorf("a preserved pass left %+v %v, want R1", got, found)
	}
	if _, found, err := statedbtest.ItemRow(t.Context(), s, episodeKey(t, 78874, 1, 11)); err != nil || !found {
		t.Errorf("a preserved pass dropped the stored key: %v %v", found, err)
	}
	if _, found := stored("new"); found {
		t.Error("a root whose first join failed has evidence")
	}
	l.Remove(series("new"))
	wholePass(t, s, set, "src")
	if _, found := stored("new"); found {
		t.Error("a root gone from its source has evidence")
	}
}
