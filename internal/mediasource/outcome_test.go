package mediasource_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
)

var everyScheme = []media.Scheme{media.TVDB, media.TMDB, media.IMDb}

// schemeShow is series "s" keyed by scheme with id 500, in order, its two
// episodes S01E01 and S01E02 carrying scheme episode ids 901 and 902.
func schemeShow(scheme media.Scheme, order mediasource.Order) sourcetest.LibRoot {
	return schemeRoot("s", 500, scheme, order)
}

// schemeRoot is schemeShow as series native keyed by id.
func schemeRoot(native string, id uint64, scheme media.Scheme, order mediasource.Order) sourcetest.LibRoot {
	var ids media.ExternalIDs
	switch scheme {
	case media.TVDB:
		ids.TVDB = id
	case media.TMDB:
		ids.TMDB = id
	case media.IMDb:
		ids.IMDb = id
	case media.None:
		// a root with no scheme carries no external id
	}
	r := mediasource.Root{Native: series(native), Title: "Show " + native, External: ids, Scheme: scheme, Order: order}
	items := make([]mediasource.Item, 2)
	for i := range items {
		items[i] = mediasource.Item{
			Native:          mediasource.NativeID(fmt.Sprint(i + 1)),
			SeriesNumbering: media.Numbering{Scheme: scheme, Season: 1, Episode: i + 1},
			SchemeEpisodeID: uint64(901 + i),
			Absolute:        i + 1,
		}
	}
	return sourcetest.LibRoot{Root: r, Items: items}
}

// outcomeOf walks one schemeShow under j, nil for no catalogue, and fails
// unless the root is yielded and nothing is unread.
func outcomeOf(t *testing.T, scheme media.Scheme, order mediasource.Order, j *fakeJoin) ([]mediasource.Item, mediasource.Root) {
	t.Helper()
	var l sourcetest.Library
	l.Put(schemeShow(scheme, order))
	if j != nil {
		j.of = scheme
	}
	items, roots, w, err := itemsOf(t, fakeSet(t, sourcetest.NewFake(&l, allCaps), j), "src")
	if err != nil || len(w.unread) != 0 || joined(w.yielded) != "s" {
		t.Fatalf("Items = %v, unread %v, yielded %v; want the root yielded", err, w.unread, w.yielded)
	}
	return items["s"], roots["s"]
}

// wantRead fails unless r is a reading, not preserved.
func wantRead(t *testing.T, r *mediasource.Root) {
	t.Helper()
	if r.Outcome != (mediasource.Outcome{}) {
		t.Errorf("outcome %+v; want a reading", r.Outcome)
	}
}

// wantPreserved fails unless r is preserved for its catalogue's failure.
func wantPreserved(t *testing.T, r *mediasource.Root) {
	t.Helper()
	se := r.Outcome.Cause
	if !r.Outcome.Preserved || se == nil || se.Cause != mediasource.Unreachable || !errors.Is(se, mediasource.ErrOrderUnavailable) {
		t.Errorf("outcome %+v; want preserved, its cause Unreachable wrapping ErrOrderUnavailable", r.Outcome)
	}
}

// wantKeys fails unless items are schemeRoot's, natives 1 to n in order,
// each keyed as want's.
func wantKeys(t *testing.T, items []mediasource.Item, want ...mediasource.Item) {
	t.Helper()
	if len(items) != len(want) {
		t.Fatalf("%d items, want %d", len(items), len(want))
	}
	for i, it := range items {
		if it.Native != mediasource.NativeID(fmt.Sprint(i+1)) {
			t.Errorf("item %d is %s, want %d", i, it.Native, i+1)
		}
		if it.Numbering != want[i].Numbering || it.Unidentified != want[i].Unidentified || it.Absolute != want[i].Absolute {
			t.Errorf("item %s: Numbering %+v reason %d absolute %d; want %+v reason %d absolute %d",
				it.Native, it.Numbering, it.Unidentified, it.Absolute, want[i].Numbering, want[i].Unidentified, want[i].Absolute)
		}
	}
}

func keyed(scheme media.Scheme, season, ep, abs int) mediasource.Item {
	return mediasource.Item{Numbering: media.Numbering{Scheme: scheme, Season: season, Episode: ep}, Absolute: abs}
}

func unkeyed(r mediasource.Reason) mediasource.Item { return mediasource.Item{Unidentified: r} }

// TestOutcomesPerScheme runs each keying outcome identically for a TVDB, a
// TMDB and an IMDb root: the scheme's name never decides one.
func TestOutcomesPerScheme(t *testing.T) {
	keyOrder := mediasource.Order{ID: "official", KeyOrder: true}
	alt := mediasource.Order{ID: "alt", Label: "Alternate", Catalogue: "group-7"}
	for _, scheme := range everyScheme {
		t.Run(fmt.Sprintf("scheme %d", scheme), func(t *testing.T) {
			t.Run("key order with no catalogue", func(t *testing.T) {
				items, root := outcomeOf(t, scheme, keyOrder, nil)
				wantKeys(t, items, keyed(scheme, 1, 1, 1), keyed(scheme, 1, 2, 2))
				wantRead(t, &root)
				if root.Evidence != nil {
					t.Errorf("evidence %v with no catalogue", root.Evidence)
				}
			})
			t.Run("key order joins the catalogue for its evidence", func(t *testing.T) {
				ev := &mediasource.RootEvidence{}
				j := &fakeJoin{answer: func(q mediasource.JoinQuery) ([]mediasource.Joined, *mediasource.RootEvidence, error) {
					return []mediasource.Joined{{Season: 9, Episode: 9, OK: true}, {}}, ev, nil
				}}
				items, root := outcomeOf(t, scheme, keyOrder, j)
				wantKeys(t, items, keyed(scheme, 1, 1, 1), keyed(scheme, 1, 2, 2))
				if root.Evidence != ev || len(j.seen()) != 1 {
					t.Errorf("evidence %p after %d joins; want the catalogue's %p after one", root.Evidence, len(j.seen()), ev)
				}
			})
			t.Run("key order catalogue cannot answer now", func(t *testing.T) {
				j := &fakeJoin{answer: func(mediasource.JoinQuery) ([]mediasource.Joined, *mediasource.RootEvidence, error) {
					return nil, nil, errListedOtherwise
				}}
				items, root := outcomeOf(t, scheme, keyOrder, j)
				wantKeys(t, items, keyed(scheme, 1, 1, 1), keyed(scheme, 1, 2, 2))
				wantRead(t, &root)
				if root.Evidence != nil {
					t.Errorf("evidence %v from a catalogue that cannot answer", root.Evidence)
				}
			})
			t.Run("catalogue places by episode id, one not in it", func(t *testing.T) {
				j := &fakeJoin{answer: func(q mediasource.JoinQuery) ([]mediasource.Joined, *mediasource.RootEvidence, error) {
					out := make([]mediasource.Joined, len(q.Episodes))
					for i, e := range q.Episodes {
						if e.ID == 901 {
							out[i] = mediasource.Joined{Season: 2, Episode: 5, Absolute: 30, OK: true}
						}
					}
					return out, &mediasource.RootEvidence{}, nil
				}}
				items, root := outcomeOf(t, scheme, alt, j)
				own, ok := media.ByID(scheme, 902)
				if !ok {
					t.Fatal("no key for an episode's own id")
				}
				wantKeys(t, items, keyed(scheme, 2, 5, 30), mediasource.Item{Numbering: own})
				wantRead(t, &root)
				q := j.seen()
				if len(q) != 1 || q[0].ID != 500 || q[0].Order != alt || q[0].Episodes[0].ID != 901 || q[0].Episodes[1].ID != 902 {
					t.Errorf("queries %+v; want one naming series 500, the order and each episode's id", q)
				}
			})
			t.Run("catalogue cannot answer now", func(t *testing.T) {
				j := &fakeJoin{answer: func(mediasource.JoinQuery) ([]mediasource.Joined, *mediasource.RootEvidence, error) {
					return nil, nil, errListedOtherwise
				}}
				items, root := outcomeOf(t, scheme, alt, j)
				wantKeys(t, items, unkeyed(mediasource.ReasonNone), unkeyed(mediasource.ReasonNone))
				wantPreserved(t, &root)
				if root.Evidence != nil {
					t.Errorf("evidence %v from a catalogue that cannot answer", root.Evidence)
				}
			})
			t.Run("no catalogue for the scheme", func(t *testing.T) {
				items, root := outcomeOf(t, scheme, alt, nil)
				wantKeys(t, items, unkeyed(mediasource.ReasonOrderUnknown), unkeyed(mediasource.ReasonOrderUnknown))
				wantRead(t, &root)
			})
			t.Run("catalogue lacks the order", func(t *testing.T) {
				j := &fakeJoin{answer: func(mediasource.JoinQuery) ([]mediasource.Joined, *mediasource.RootEvidence, error) {
					return nil, nil, fmt.Errorf("%w: no group-7", mediasource.ErrOrderUnknown)
				}}
				items, root := outcomeOf(t, scheme, alt, j)
				wantKeys(t, items, unkeyed(mediasource.ReasonOrderUnknown), unkeyed(mediasource.ReasonOrderUnknown))
				wantRead(t, &root)
				if root.Evidence != nil {
					t.Errorf("evidence %v from a catalogue lacking the order", root.Evidence)
				}
			})
			t.Run("an order the source cannot name in the catalogue", func(t *testing.T) {
				j := &fakeJoin{}
				items, _ := outcomeOf(t, scheme, mediasource.Order{ID: "alt"}, j)
				wantKeys(t, items, unkeyed(mediasource.ReasonOrderUnknown), unkeyed(mediasource.ReasonOrderUnknown))
				if n := len(j.seen()); n != 0 {
					t.Errorf("%d joins for an order with no catalogue name; want none", n)
				}
			})
		})
	}
}

// TestEmptyRootStaysPreserved: a root listing no item, its catalogue
// unable to answer, is preserved, never Excluded, so what the store holds
// under it stays held.
func TestEmptyRootStaysPreserved(t *testing.T) {
	var l sourcetest.Library
	show := schemeShow(media.TVDB, mediasource.Order{ID: "alt", Catalogue: "group-7"})
	show.Items = nil
	l.Put(show)
	j := &fakeJoin{of: media.TVDB, answer: func(mediasource.JoinQuery) ([]mediasource.Joined, *mediasource.RootEvidence, error) {
		return nil, nil, errListedOtherwise
	}}
	_, roots, w, err := itemsOf(t, fakeSet(t, sourcetest.NewFake(&l, allCaps), j), "src")
	if err != nil || joined(w.yielded) != "s" {
		t.Fatalf("Items = %v, yielded %v; want the root yielded", err, w.yielded)
	}
	root := roots["s"]
	wantPreserved(t, &root)
}

// TestThirtyThreeRootWalks walks 33 roots in an order no catalogue places
// now ahead of a healthy one: each walk completes and keys the 34th, the
// 33 counting toward neither the unread bound nor the failure run.
func TestThirtyThreeRootWalks(t *testing.T) {
	unknown := fmt.Errorf("%w: no dvd order", mediasource.ErrOrderUnknown)
	cases := []struct {
		fail      error
		name      string
		scheme    media.Scheme
		preserved bool
	}{
		{name: "no catalogue for the scheme", scheme: media.TMDB},
		{name: "a catalogue lacking the order", scheme: media.TVDB, fail: unknown},
		{name: "an unavailable catalogue", scheme: media.TVDB, fail: errListedOtherwise, preserved: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var l sourcetest.Library
			for i := range 33 {
				l.Put(schemeRoot(fmt.Sprintf("r%02d", i), uint64(100+i), c.scheme, dvd))
			}
			l.Put(schemeRoot("healthy", 1000, media.TVDB, dvd))
			j := &fakeJoin{answer: func(q mediasource.JoinQuery) ([]mediasource.Joined, *mediasource.RootEvidence, error) {
				if q.ID < 1000 && c.fail != nil {
					return nil, nil, c.fail
				}
				out := make([]mediasource.Joined, len(q.Episodes))
				for i := range out {
					out[i] = mediasource.Joined{Season: 3, Episode: i + 1, OK: true}
				}
				return out, &mediasource.RootEvidence{}, nil
			}}
			items, roots, w, err := itemsOf(t, fakeSet(t, sourcetest.NewFake(&l, allCaps), j), "src")
			if err != nil || len(w.unread) != 0 || len(w.yielded) != 34 {
				t.Fatalf("Items = %v, unread %v, %d yielded; want all 34 yielded and none unread", err, w.unread, len(w.yielded))
			}
			wantKeys(t, items["healthy"], keyed(media.TVDB, 3, 1, 0), keyed(media.TVDB, 3, 2, 0))
			for i := range 33 {
				id := mediasource.NativeID(fmt.Sprintf("r%02d", i))
				r := roots[id]
				if c.preserved {
					wantPreserved(t, &r)
					continue
				}
				wantRead(t, &r)
				wantKeys(t, items[id], unkeyed(mediasource.ReasonOrderUnknown), unkeyed(mediasource.ReasonOrderUnknown))
			}
		})
	}
}

// TestPreservedRootsEndAFailureRun walks three roots the source cannot
// read, each followed by one the catalogue preserves: the source answered
// each preserved root, so no three failures are consecutive and the walk
// reaches the healthy last root.
func TestPreservedRootsEndAFailureRun(t *testing.T) {
	var l sourcetest.Library
	for i := range 3 {
		bad := schemeRoot(fmt.Sprintf("bad%d", i), uint64(100+i), media.TVDB, dvd)
		bad.Items[0].Native = "bad/id"
		l.Put(bad)
		l.Put(schemeRoot(fmt.Sprintf("kept%d", i), uint64(200+i), media.TVDB, dvd))
	}
	l.Put(schemeRoot("healthy", 1000, media.TVDB, dvd))
	j := &fakeJoin{answer: func(q mediasource.JoinQuery) ([]mediasource.Joined, *mediasource.RootEvidence, error) {
		if q.ID < 1000 {
			return nil, nil, errListedOtherwise
		}
		return []mediasource.Joined{{Season: 3, Episode: 1, OK: true}, {Season: 3, Episode: 2, OK: true}}, &mediasource.RootEvidence{}, nil
	}}
	items, roots, w, err := itemsOf(t, fakeSet(t, sourcetest.NewFake(&l, allCaps), j), "src")
	if err != nil || joined(w.unread) != "bad0,bad1,bad2" {
		t.Fatalf("Items = %v, unread %s; want the walk whole with the three bad roots unread", err, joined(w.unread))
	}
	for i := range 3 {
		r := roots[mediasource.NativeID(fmt.Sprintf("kept%d", i))]
		wantPreserved(t, &r)
	}
	wantKeys(t, items["healthy"], keyed(media.TVDB, 3, 1, 0), keyed(media.TVDB, 3, 2, 0))
}
