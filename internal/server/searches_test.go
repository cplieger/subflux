package server_test

import (
	"context"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/server"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/wirespec"
)

// scanned is a full scan of the source sonarr that lists one series with an episode in each
// of videos.
func (r *rig) scanned(videos ...string) {
	r.t.Helper()
	read := r.db.BeginRead(sonarr, statedb.Scope{})
	root := series("7", "Ex", 1)
	items := slices.Collect(func(yield func(mediasource.Item) bool) {
		for i, v := range videos {
			if !yield(episode(i+1, v)) {
				return
			}
		}
	})
	_, err := read.Report(r.t.Context(), &root, items)
	r.must(err)
	r.must(read.End(r.t.Context(), statedb.End{Whole: true}))
}

// do makes a call that answers nothing.
func (r *rig) do(row, target string) {
	r.t.Helper()
	if status, e := r.call(row, http.MethodPost, target, "", nil); status != http.StatusNoContent {
		r.t.Fatalf("POST %s = %d %s %q", target, status, e.Code, e.Message)
	}
}

// TestSearches: what is searched, by which sites, what comes next and how much is left can
// be seen, halted and dropped, and the round keeps what came of it.
func TestSearches(t *testing.T) {
	r := newRig(t)
	r.scanned(r.file("1.mkv", "one"), "/tv/2.mkv", "/tv/3.mkv", "/tv/4.mkv", "/tv/5.mkv")
	before := time.Now().Add(-time.Minute)
	got := get[wirespec.SearchesDoc](r, "searches.get", "/api/searches")
	if len(got.Rounds) != 1 || got.Rounds[0].Began.Before(before) || got.Rounds[0].Last.Before(before) {
		t.Fatalf("the rounds %+v, want one of now", got.Rounds)
	}
	got.Rounds[0].Began, got.Rounds[0].Last = time.Time{}, time.Time{}
	next := func(e int) wirespec.WaitingDoc {
		k := keyOf(t, "tvdb-1-s01e0"+string(rune('0'+e)))
		rows, err := r.db.Copies(t.Context(), k)
		r.must(err)
		return wirespec.WaitingDoc{Title: "Ex", Year: 2020, Item: k, Instance: rows[0].Inst}
	}
	round := wirespec.RoundDoc{Source: sonarr, ID: 1, Asked: 5, Left: 5, Runs: true}
	if want := (wirespec.SearchesDoc{Now: []wirespec.SearchingDoc{}, Next: []wirespec.WaitingDoc{next(1), next(2), next(3)}, Rounds: []wirespec.RoundDoc{round}, Left: 5}); !reflect.DeepEqual(got, want) {
		t.Errorf("before any search\n%+v, want\n%+v", got, want)
	}

	r.do("searches.pause", "/api/searches/pause")
	since := get[wirespec.SearchesDoc](r, "searches.get", "/api/searches").PausedSince
	r.do("searches.pause", "/api/searches/pause")
	if got := get[wirespec.SearchesDoc](r, "searches.get", "/api/searches").PausedSince; since.Before(before) || !got.Equal(since) {
		t.Errorf("halted since %v, then %v", since, got)
	}
	r.asking = make(chan struct{}, 1)
	ctx, stop := context.WithCancel(context.WithoutCancel(t.Context()))
	drained := make(chan struct{})
	go func() { defer close(drained); _ = r.active.Search.Drain(ctx) }()
	defer func() { stop(); <-drained }()
	r.must(r.db.EnqueueWork(t.Context(), []statedb.InstanceID{next(1).Instance}, statedb.Item))
	select {
	case <-r.asking:
	case <-time.After(20 * time.Second):
		t.Fatal("what a person asks for is not searched while the rest is halted")
	}
	got = get[wirespec.SearchesDoc](r, "searches.get", "/api/searches")
	if len(got.Now) != 1 || got.Now[0].Item != next(1).Item || !got.Now[0].ByPerson || got.Now[0].Since.Before(before) || !slices.Equal(got.Now[0].Sites, []wirespec.SiteAskedDoc{{Site: "asite", State: search.Asked}}) || got.Left != 4 {
		t.Errorf("being searched: %+v with %d left, want the first episode at asite and four", got.Now, got.Left)
	}

	r.do("rounds.drop", "/api/rounds/1/drop")
	r.do("rounds.drop", "/api/rounds/1/drop")
	r.do("searches.resume", "/api/searches/resume")
	got = get[wirespec.SearchesDoc](r, "searches.get", "/api/searches")
	if !got.PausedSince.IsZero() || len(got.Next) > 0 || len(got.Rounds) > 0 || got.Left != 0 {
		t.Errorf("after the rest was dropped: %+v", got)
	}
	rounds := get[httpwire.List[wirespec.RoundDoc]](r, "rounds.list", "/api/rounds").Items
	if len(rounds) != 1 || rounds[0].Dropped != 4 || rounds[0].Asked != 4 || rounds[0].Runs {
		t.Errorf("the round: %+v, want four dropped; the first left it when a person asked", rounds)
	}
	if r.moved.Load() != 5 {
		t.Errorf("the line was said to have changed %d times, want once for each of the five calls", r.moved.Load())
	}
	if status, e := r.call("rounds.drop", http.MethodPost, "/api/rounds/9/drop", "", nil); status != http.StatusNotFound || e.Code != "round_unknown" {
		t.Errorf("a round there is not: %d %s", status, e.Code)
	}
}

// TestDayStart: a day begins with the first moment of its date, also where the clock skips
// midnight or has it twice.
func TestDayStart(t *testing.T) {
	for _, c := range []struct {
		zone       string
		y, m, d    int
		want, last string // the first moment and the one before it
	}{
		{"Europe/Paris", 2027, 3, 28, "2027-03-28T00:00:00+01:00", "2027-03-27"},
		{"America/Havana", 2024, 3, 10, "2024-03-10T01:00:00-04:00", "2024-03-09"},
		{"America/Havana", 2024, 11, 3, "2024-11-03T00:00:00-04:00", "2024-11-02"},
		{"UTC", 2027, 1, 0, "2026-12-31T00:00:00Z", "2026-12-30"},
	} {
		zone, err := time.LoadLocation(c.zone)
		if err != nil {
			t.Fatal(err)
		}
		at := server.DayStart(c.y, time.Month(c.m), c.d, zone)
		if got, before := at.Format(time.RFC3339), at.Add(-time.Second).Format(time.DateOnly); got != c.want || before != c.last {
			t.Errorf("%s, %d-%d-%d begins at %s after %s, want %s after %s", c.zone, c.y, c.m, c.d, got, before, c.want, c.last)
		}
	}
}

// TestHistoryDays: each of the last days stands there, those without a try too, and today
// is the last; the conditions are those of the list.
func TestHistoryDays(t *testing.T) {
	r := newRig(t)
	r.report(sonarr, series("7", "Ex", 1), episode(1, "/tv/1.mkv"))
	now := time.Now().UTC()
	r.must(r.db.RecordAttempts(t.Context(), []statedb.Download{
		{At: now, Target: english(t), Variant: language.Standard, Items: []media.Key{keyOf(t, "tvdb-1-s01e01")}, Provenance: statedb.Provenance{Provider: "hdbits"}, Refusal: "different_cut"},
		{At: now.AddDate(0, 0, -2), Target: english(t), Variant: language.Standard, Items: []media.Key{keyOf(t, "tvdb-1-s01e01")}, Refusal: "different_cut"},
		{At: now.AddDate(0, 0, -3), Target: english(t), Variant: language.Standard, Items: []media.Key{keyOf(t, "tvdb-1-s01e01")}, Refusal: "different_cut"},
	}))
	day := func(back int, refused wirespec.Count) wirespec.DayTallyDoc {
		return wirespec.DayTallyDoc{Day: now.AddDate(0, 0, -back).Format(time.DateOnly), Refused: refused}
	}
	one := wirespec.TallyDoc{Refused: 1}
	got := get[wirespec.HistoryDaysDoc](r, "history.days", "/api/history/days?days=3&result=refused&result=added")
	if want := (wirespec.HistoryDaysDoc{Days: []wirespec.DayTallyDoc{day(2, 1), day(1, 0), day(0, 1)}, Sites: []wirespec.SiteTallyDoc{{TallyDoc: one}, {Site: "hdbits", TallyDoc: one}}}); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v, want %+v", got, want)
	}
	for target, last := range map[string]wirespec.Count{"/api/history/days": 1, "/api/history/days?result=added": 0, "/api/history/days?root=tvdb-2&item=tvdb-1-s01e01": 0, "/api/history/days?site=hdbits": 1} {
		if got := get[wirespec.HistoryDaysDoc](r, "history.days", target); len(got.Days) != 30 || got.Days[29] != day(0, last) {
			t.Errorf("%s: %d days, the last %+v, want 30 and %+v", target, len(got.Days), got.Days[len(got.Days)-1], day(0, last))
		}
	}
}
