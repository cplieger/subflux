package seriesorder

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/skyhook"
)

func TestServiceIsTVDB(t *testing.T) {
	if got := newRig().svc.Scheme(); got != media.TVDB {
		t.Errorf("Scheme() = %d; want TVDB", got)
	}
}

// unknown is a join that must answer ErrOrderUnknown and not
// ErrOrderUnavailable, with nothing else.
func (r *rig) unknown(t *testing.T, q *mediasource.JoinQuery) error {
	t.Helper()
	_, _, err := r.join(t, q)
	if !errors.Is(err, mediasource.ErrOrderUnknown) || errors.Is(err, mediasource.ErrOrderUnavailable) {
		t.Fatalf("Join error %v, want one wrapping ErrOrderUnknown alone", err)
	}
	return err
}

// The join selects the reading's order by Order.Catalogue alone: a source
// code that differs from SkyHook's still finds the DVD order.
func TestJoinSelectsByCatalogueName(t *testing.T) {
	r := newRig()
	r.sky.record(t, firefly)
	q := dvdQuery(t, r.sky, "sonarr", firefly)
	q.Order = mediasource.Order{ID: "1", Label: "DVD", Catalogue: "dvd"}
	joined, _ := r.mustJoin(t, q)
	i := slices.IndexFunc(q.Episodes, func(l mediasource.Listed) bool { return l.Season == 1 && l.Episode == 1 })
	if i < 0 {
		t.Fatalf("the recorded DVD order lists no S01E01: %v", q.Episodes)
	}
	if want := (mediasource.Joined{Season: 1, Episode: 11, Absolute: 1, OK: true}); joined[i] != want {
		t.Errorf("DVD S01E01 joined to %+v, want %+v", joined[i], want)
	}
}

// An order SkyHook does not list for the series is unknown, a lasting fact:
// the next join asks SkyHook nothing and answers unknown again.
func TestJoinAbsentOrderUnknown(t *testing.T) {
	r := newRig()
	r.sky.record(t, firefly)
	q := dvdQuery(t, r.sky, "sonarr", firefly)
	q.Order = mediasource.Order{ID: "story", Catalogue: "alternate"}
	r.unknown(t, q)
	r.sky.take()
	r.unknown(t, q)
	if sent := r.sky.take(); len(sent) != 0 {
		t.Errorf("second join sent %v; want nothing, the reading's lack holds", sent)
	}
	if n := r.warns("does not list a series' order"); n != 1 {
		t.Errorf("%d WARNs for the unknown order; want one per streak", n)
	}
}

// A series SkyHook answers 404 for is unknown under another order, and
// keys by its own places under the key order.
func TestJoinAbsentSeries(t *testing.T) {
	r := newRig()
	eps := []mediasource.Listed{{Season: 1, Episode: 1, Title: "One"}}
	r.unknown(t, query("sonarr", 999, dvdOrder, language.Tag{}, eps))
	joined, ev := r.mustJoin(t, query("sonarr", 998, airedSeries, language.Tag{}, eps))
	if want := (mediasource.Joined{Season: 1, Episode: 1, OK: true}); len(joined) != 1 || joined[0] != want || ev != nil {
		t.Errorf("aired join of an absent series = %+v, evidence %v; want its own place and none", joined, ev)
	}
}

// A series SkyHook starts answering 404 for on the age refetch keeps its
// keys from a kept reading the list agrees with, as a dropped order does;
// a list agreeing with no kept reading is unknown.
func TestJoinAbsentSeriesKeepsAgreeingReading(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig()
		r.sky.record(t, firefly)
		q := dvdQuery(t, r.sky, "sonarr", firefly)
		moved := query("sonarr", firefly, dvdOrder, language.Tag{}, listed(swapShow(r.sky.get(firefly, english, "dvd"), 3, 4), false))
		want, first := r.mustJoin(t, q)
		time.Sleep(freshFor)
		r.sky.drop(firefly)
		r.sky.take()
		joined, ev := r.mustJoin(t, q)
		if n := fetches(r.sky.take()); n != 1 {
			t.Errorf("%d fetches for age, want 1", n)
		}
		if !slices.Equal(joined, want) || ev == nil || !ev.Bound.Catalogue.Fetched.Equal(first.Bound.Catalogue.Fetched) {
			t.Errorf("join after a 404 = %+v, evidence %+v; want the kept reading's keys and evidence", joined, ev)
		}
		r.unknown(t, moved)
	})
}

// A listed episode carrying its TVDB id is placed by that id before its
// numbers or title: The Office's Dundies listed at a place no order holds.
func TestJoinPlacesByEpisodeID(t *testing.T) {
	r := newRig()
	q := office(r)
	q.Episodes = append(q.Episodes[:4:4], mediasource.Listed{Season: 7, Episode: 9, Title: "Renamed", ID: 4})
	joined, _ := r.mustJoin(t, q)
	if want := (mediasource.Joined{Season: 2, Episode: 1, OK: true}); joined[4] != want {
		t.Errorf("episode id 4 joined to %+v, want its aired %+v", joined[4], want)
	}
	if want := (mediasource.Joined{}); joined[2] != want {
		t.Errorf("deleted scenes with no id joined to %+v, want unplaced", joined[2])
	}
}

// A source's order text, which a faulty source can fill with its own
// credential, reaches neither the WARN nor the error of an unknown order,
// a disagreeing list or an unplaced episode.
func TestOrderTextNeverLogged(t *testing.T) {
	const secret = "apikey0123456789abcdef"
	r := newRig()
	r.sky.record(t, firefly)
	q := dvdQuery(t, r.sky, "sonarr", firefly)
	q.Order = mediasource.Order{ID: secret, Label: secret, Catalogue: secret}
	err := r.unknown(t, q)
	q = office(r)
	q.Order = mediasource.Order{ID: secret, Label: secret, Catalogue: "dvd"}
	r.mustJoin(t, q)
	d := dvdQuery(t, r.sky, "radarr", firefly)
	d.Order = mediasource.Order{ID: secret, Label: secret, Catalogue: "dvd"}
	d.Episodes = append(d.Episodes, mediasource.Listed{AirDate: "2030-01-01", Title: "Unknown", Season: 9, Episode: 9})
	disagree := r.unread(t, d)
	for _, e := range []error{err, disagree} {
		if strings.Contains(e.Error(), secret) {
			t.Errorf("the order's text reached the error %q", e)
		}
	}
	if strings.Contains(r.logs.String(), secret) {
		t.Errorf("the order's text reached the log %s", r.logs)
	}
	if n := r.warns("stay unidentified"); n != 2 {
		t.Errorf("%d WARNs, want the unknown order's and the unplaced episodes'", n)
	}
	if n := r.warns("listed otherwise"); n != 1 {
		t.Errorf("%d disagreement WARNs, want 1", n)
	}
}

// An id above skyhook's 2^31-1 maps to 0, which Show refuses with nothing
// sent, never to a truncated or negative id another series holds.
func TestShowIDBounded(t *testing.T) {
	for id, want := range map[uint64]int{1: 1, 1<<31 - 1: 1<<31 - 1, 1 << 31: 0, 1 << 32: 0, 1<<64 - 1: 0} {
		if got := showID(id); got != want {
			t.Errorf("showID(%d) = %d, want %d", id, got, want)
		}
	}
}

// listOrders sets the orders Firefly's aired answer lists.
func listOrders(r *rig, orders ...skyhook.Order) {
	off := r.sky.get(firefly, english, airedOrder)
	off.Orders = orders
	r.sky.set(firefly, english, airedOrder, off)
}

var (
	dvdType      = skyhook.Order{Type: "dvd", Name: "DVD Order"}
	regionalType = skyhook.Order{Type: "regional", Name: "Regional Order"}
)

// Another order's outage leaves the asked order's outcome to its own
// answer: a DVD order SkyHook answers 404 for or does not list is unknown,
// whatever the regional order answers.
func TestSiblingOrderOutageLeavesTheAskedOrder(t *testing.T) {
	t.Run("asked order 404", func(t *testing.T) {
		r := newRig()
		r.sky.record(t, firefly)
		q := dvdQuery(t, r.sky, "sonarr", firefly)
		listOrders(r, dvdType, regionalType)
		r.sky.forget(firefly, english, "dvd")
		r.sky.failOrder("regional", errSkyHookDown)
		r.unknown(t, q)
	})
	t.Run("asked order not listed", func(t *testing.T) {
		r := newRig()
		r.sky.record(t, firefly)
		q := dvdQuery(t, r.sky, "sonarr", firefly)
		listOrders(r, regionalType)
		r.sky.failOrder("regional", errSkyHookDown)
		r.unknown(t, q)
	})
}

// The asked order's own outage, with no reading kept, is unavailable.
func TestAskedOrderOutageIsUnavailable(t *testing.T) {
	r := newRig()
	r.sky.record(t, firefly)
	q := dvdQuery(t, r.sky, "sonarr", firefly)
	listOrders(r, dvdType, regionalType)
	r.sky.set(firefly, english, "regional", r.sky.get(firefly, english, "dvd"))
	r.sky.failOrder("dvd", errSkyHookDown)
	r.unread(t, q)
}

// stallingShows lists three orders beside the aired one and answers one alone;
// asked for another it says nothing until its caller gives up.
type stallingShows struct{ answers string }

func (s stallingShows) Show(ctx context.Context, _ int, _, order string) (skyhook.Show, bool, error) {
	switch order {
	case airedOrder:
		return skyhook.Show{Orders: []skyhook.Order{{Type: "alternate"}, {Type: "dvd"}, {Type: "regional"}}}, true, nil
	case s.answers:
		return skyhook.Show{}, true, nil
	}
	<-ctx.Done()
	return skyhook.Show{}, false, ctx.Err()
}

// TestAskedOrderReadFirst: orders nobody follows that never answer cost the one
// a series follows nothing, and leave the caller its time.
func TestAskedOrderReadFirst(t *testing.T) {
	for _, asked := range []string{"alternate", "dvd", "regional"} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), joinBudget)
			defer cancel()
			start := time.Now()
			got, err := skyReader{sky: stallingShows{answers: asked}}.Read(ctx, firefly, asked)
			if err != nil || len(got.Orders) != 1 || got.Orders[0].ID != asked || !got.Partial {
				t.Errorf("%s: orders %+v, partial %v, %v; want it alone, partial", asked, got.Orders, got.Partial, err)
			}
			if took := time.Since(start); took != OtherOrders {
				t.Errorf("%s: read in %v, want %v", asked, took, OtherOrders)
			}
		})
	}
}

// A reading a failed other order was left out of joins, and the next join
// asks again until that order answers.
func TestPartialReadingAsksAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig()
		r.sky.record(t, firefly)
		q := dvdQuery(t, r.sky, "sonarr", firefly)
		listOrders(r, dvdType, regionalType)
		r.sky.failOrder("regional", errSkyHookDown)
		joined, ev := r.mustJoin(t, q)
		if !allOK(joined) || slices.ContainsFunc(ev.Bound.Catalogue.Orders, func(o mediasource.CatalogueOrder) bool { return o.ID == "regional" }) {
			t.Fatalf("joined %+v, orders %+v; want every episode placed and no regional order", joined, ev.Bound.Catalogue.Orders)
		}
		r.sky.take()
		time.Sleep(time.Minute)
		r.mustJoin(t, q)
		if n := fetches(r.sky.take()); n != 1 {
			t.Errorf("%d fetches after a partial reading, want 1", n)
		}
		r.sky.failOrder("regional", nil)
		r.sky.set(firefly, english, "regional", r.sky.get(firefly, english, "dvd"))
		time.Sleep(time.Minute)
		_, ev = r.mustJoin(t, q)
		if n := fetches(r.sky.take()); n != 1 || !slices.ContainsFunc(ev.Bound.Catalogue.Orders, func(o mediasource.CatalogueOrder) bool { return o.ID == "regional" }) {
			t.Errorf("%d fetches, orders %+v; want 1 fetch reading the regional order", n, ev.Bound.Catalogue.Orders)
		}
		time.Sleep(time.Minute)
		r.mustJoin(t, q)
		if sent := r.sky.take(); len(sent) != 0 {
			t.Errorf("a complete reading's join sent %v", sent)
		}
	})
}

// A partial reading's owed ask survives a restart: the next service's
// first join asks the failed order again.
func TestPartialReadingAsksAgainAfterRestart(t *testing.T) {
	r := newRig()
	r.sky.record(t, firefly)
	q := dvdQuery(t, r.sky, "sonarr", firefly)
	listOrders(r, dvdType, regionalType)
	r.sky.failOrder("regional", errSkyHookDown)
	r.mustJoin(t, q)
	r.sky.failOrder("regional", nil)
	r.sky.set(firefly, english, "regional", r.sky.get(firefly, english, "dvd"))
	r.restart()
	r.sky.take()
	_, ev := r.mustJoin(t, q)
	if n := fetches(r.sky.take()); n != 1 || !slices.ContainsFunc(ev.Bound.Catalogue.Orders, func(o mediasource.CatalogueOrder) bool { return o.ID == "regional" }) {
		t.Errorf("%d fetches, orders %+v after a restart; want 1 fetch reading the regional order", n, ev.Bound.Catalogue.Orders)
	}
}

// A fetch reading every order ends what a partial reading owed, even when
// the list still agrees only with the partial one: the complete reading
// waits Held and later joins send nothing.
func TestCompleteHeldReadingEndsPartialAsk(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig()
		r.sky.record(t, firefly)
		q := dvdQuery(t, r.sky, "sonarr", firefly)
		listOrders(r, dvdType, regionalType)
		r.sky.failOrder("regional", errSkyHookDown)
		r.mustJoin(t, q)
		time.Sleep(8 * 24 * time.Hour)
		r.sky.failOrder("regional", nil)
		r.sky.set(firefly, english, "regional", r.sky.get(firefly, english, "dvd"))
		r.sky.set(firefly, english, "dvd", swapShow(r.sky.get(firefly, english, "dvd"), 3, 4))
		r.sky.take()
		_, ev := r.mustJoin(t, q)
		if n := fetches(r.sky.take()); n != 1 || ev.Held == nil || ev.Held.Catalogue.Partial {
			t.Fatalf("%d fetches, evidence %+v; want 1 age fetch whose complete reading is Held", n, ev)
		}
		for i := range 3 {
			time.Sleep(time.Minute)
			r.mustJoin(t, q)
			if n := fetches(r.sky.take()); n != 0 {
				t.Errorf("join %d after the complete reading: %d fetches, want 0", i, n)
			}
		}
	})
}

// A list with no episodes agrees only with a reading holding its order: a
// kept reading lacking the DVD order is asked again, and a fetch lacking it
// answers unknown with no evidence.
func TestEmptyListAgreesOnlyWithItsOrder(t *testing.T) {
	r := newRig()
	r.sky.record(t, firefly)
	listOrders(r)
	r.mustJoin(t, query("sonarr", firefly, airedSeries, language.Tag{}, listed(r.sky.get(firefly, english, airedOrder), true)))
	r.sky.take()
	empty := query("sonarr", firefly, dvdOrder, language.Tag{}, nil)
	r.unknown(t, empty)
	if n := fetches(r.sky.take()); n != 1 {
		t.Errorf("%d fetches, want 1: the kept reading lacks the order", n)
	}
}
