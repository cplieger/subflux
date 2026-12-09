package seriesorder

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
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
