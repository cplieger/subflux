package scan_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/measure/v3"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/scan"
	"github.com/cplieger/subflux/internal/status"
)

// scanSeries is what one gather reads from a Scanner's families.
type scanSeries struct {
	lastComplete map[media.SourceID]float64
	reachable    map[media.SourceID]float64
	scans        map[media.SourceID]float64
	deadline     map[media.SourceID]float64
	families     int
}

// gatherer registers s's collectors in a registry prefixed as obs's is and
// answers a reader of its four families.
func gatherer(t *testing.T, s *scan.Scanner) func() scanSeries {
	t.Helper()
	reg := measure.NewRegistry("subflux")
	reg.MustRegister(s.Collectors()...)
	return func() scanSeries {
		t.Helper()
		fams, err := reg.Gather(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		out := scanSeries{lastComplete: map[media.SourceID]float64{}, deadline: map[media.SourceID]float64{}, reachable: map[media.SourceID]float64{}, scans: map[media.SourceID]float64{}}
		for _, f := range fams {
			switch f.Name {
			case "subflux_scan_last_success_timestamp_seconds":
				out.families++
				for _, s := range f.Samples {
					if s.Labels[0].Name != "source" {
						t.Fatalf("%s has the label %s, and the alerts read source", f.Name, s.Labels[0].Name)
					}
					out.lastComplete[media.SourceID(s.Labels[0].Value)] = s.Value
				}
			case "subflux_scan_deadline_timestamp_seconds":
				out.families++
				for _, s := range f.Samples {
					if s.Labels[0].Name != "source" {
						t.Fatalf("%s has the label %s, and the alerts read source", f.Name, s.Labels[0].Name)
					}
					out.deadline[media.SourceID(s.Labels[0].Value)] = s.Value
				}
			case "subflux_scans_total":
				out.families++
				for _, s := range f.Samples {
					if s.Labels[0].Name != "source" {
						t.Fatalf("%s has the label %s, and the alerts read source", f.Name, s.Labels[0].Name)
					}
					out.scans[media.SourceID(s.Labels[0].Value)] = s.Value
				}
			case "subflux_source_reachable":
				out.families++
				for _, s := range f.Samples {
					if s.Labels[0].Name != "source" {
						t.Fatalf("%s has the label %s, and the alerts read source", f.Name, s.Labels[0].Name)
					}
					out.reachable[media.SourceID(s.Labels[0].Value)] = s.Value
				}
			}
		}
		if out.families != 4 {
			t.Fatalf("gathered %d of the four scan families", out.families)
		}
		return out
	}
}

func unix(at time.Time) float64 { return float64(at.UnixMilli()) / 1e3 }

func TestLastCompleteMovesOnCompletePassOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, movieCaps, daily)
		r.put(1, 1)
		read := gatherer(t, r.scanner)
		r.start(t)
		advance(30 * time.Second)
		booted := unix(time.Now())
		if got := read(); got.lastComplete[src] != booted || got.scans[src] != 1 {
			t.Fatalf("after the boot pass the series reads %v and counts %v, want its end %v and 1", got.lastComplete[src], got.scans[src], booted)
		}
		advance(time.Hour)

		started := r.ad.blockWalk()
		j, err := r.scanner.Start(t.Context(), scan.Request{Owner: 1, Source: src})
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		walkStarted(t, started)
		if err := r.jobs.Cancel(j.ID, status.Caller{Owner: 1}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if got := r.job(t, j.ID); got.Outcome != status.Cancelled {
			t.Fatalf("the blocked pass ended %v, want Cancelled", got.Outcome)
		}
		if got := read().lastComplete[src]; got != booted {
			t.Errorf("a cancelled pass moved the series to %v, want %v", got, booted)
		}

		r.ad.setItems(func(context.Context, func(mediasource.Root, []mediasource.Item) error, mediasource.Unread) error {
			return unreachable("connection reset")
		})
		if _, err := r.scanner.Start(t.Context(), scan.Request{Owner: 1, Source: src}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if got := read(); got.lastComplete[src] != booted || got.scans[src] != 1 {
			t.Errorf("a cancelled and a failed pass moved the series to %v and the count to %v, want %v and 1", got.lastComplete[src], got.scans[src], booted)
		}

		r.ad.setItems(nil)
		advance(time.Minute)
		if got, want := read(), unix(time.Now()); got.lastComplete[src] != want || got.scans[src] != 2 {
			t.Errorf("after the retry completed the series reads %v and counts %v, want its end %v and 2", got.lastComplete[src], got.scans[src], want)
		}
	})
}

// due is the deadline that counts from at, with the intervals of daily.
func due(at time.Time) float64 { return unix(at.Add(2 * daily.Whole)) }

func TestDeadlineFromLoopStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, movieCaps, daily)
		r.put(1, 1)
		read := gatherer(t, r.scanner)
		if got := read().deadline; len(got) != 0 {
			t.Errorf("before Run the series are %v, want none", got)
		}
		r.start(t)
		got := read()
		if last, there := got.lastComplete[src]; !there || last != 0 || got.deadline[src] != due(time.Now()) {
			t.Errorf("before any pass the last one is %v and the deadline %v, want 0 and %v", last, got.deadline[src], due(time.Now()))
		}
		if n, there := got.scans[src]; !there || n != 0 {
			t.Errorf("before any pass the count is there: %v, and %v; want 0", there, n)
		}
		advance(30 * time.Second)
		if got := read(); got.deadline[src] != due(time.Now()) {
			t.Errorf("after the boot pass the deadline reads %v, want %v", got.deadline[src], due(time.Now()))
		}
		advance(time.Hour)

		b := newAdapter(r.lib, movieCaps)
		started := b.blockWalk()
		r.scanner.Reload(setOf(t, map[media.SourceID]*adapter{src: r.ad, other: b}), []media.SourceID{other}, nil, nil)
		synctest.Wait()
		walkStarted(t, started)
		if got := read().deadline[other]; got != due(time.Now()) {
			t.Errorf("the added source's deadline reads %v before its first pass completes, want %v", got, due(time.Now()))
		}
	})
}

// TestDeadlineStandsWhileScansFail: a source whose every scan fails passes its deadline, so
// the alert rings for it too.
func TestDeadlineStandsWhileScansFail(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, movieCaps, daily)
		r.put(1, 1)
		read := gatherer(t, r.scanner)
		r.start(t)
		advance(30 * time.Second)
		want := due(time.Now())
		r.ad.setItems(func(context.Context, func(mediasource.Root, []mediasource.Item) error, mediasource.Unread) error {
			return unreachable("connection reset")
		})
		advance(3 * daily.Whole)
		if got := read().deadline[src]; got != want || got > unix(time.Now()) {
			t.Errorf("after three days of failed scans the deadline is %v, want the passed %v", got, want)
		}
	})
}

func TestRemovedSourceSeriesDeleted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, movieCaps, daily)
		r.put(1, 1)
		b := newAdapter(r.lib, movieCaps)
		r.over(setOf(t, map[media.SourceID]*adapter{src: r.ad, other: b}))
		read := gatherer(t, r.scanner)
		r.start(t)
		advance(30 * time.Second)
		booted := time.Now()
		advance(time.Hour)

		r.scanner.Reload(setOf(t, map[media.SourceID]*adapter{src: r.ad}), nil, nil, nil)
		got := read()
		_, counted := got.scans[other]
		_, last := got.lastComplete[other]
		if _, awaited := got.deadline[other]; counted || last || awaited {
			t.Errorf("the removed source still has a count: %v, a last scan: %v, and a deadline: %v", counted, last, awaited)
		}
		if got.lastComplete[src] != unix(booted) || got.deadline[src] != due(booted) {
			t.Errorf("the kept source's series read %v and %v after the removal, want %v and %v", got.lastComplete[src], got.deadline[src], unix(booted), due(booted))
		}

		advance(time.Hour)
		a2 := newAdapter(r.lib, movieCaps)
		started := a2.blockWalk()
		r.scanner.Reload(setOf(t, map[media.SourceID]*adapter{src: a2}), []media.SourceID{src}, nil, nil)
		synctest.Wait()
		walkStarted(t, started)
		if got := read(); got.lastComplete[src] != unix(booted) || got.deadline[src] != due(booted) {
			t.Errorf("the changed source's restarted loop reads %v and %v, want its last scan %v and %v kept", got.lastComplete[src], got.deadline[src], unix(booted), due(booted))
		}
	})
}

func TestDeadlineFollowsSetSchedule(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, movieCaps, daily)
		read := gatherer(t, r.scanner)
		r.start(t)
		begun := read().deadline[src] - 2*daily.Whole.Seconds()
		r.scanner.SetSchedule(mediasource.Schedule{Change: time.Minute, Whole: 12 * time.Hour})
		if got, want := read().deadline[src], begun+(24*time.Hour).Seconds(); got != want {
			t.Errorf("after SetSchedule the deadline reads %v, want %v", got, want)
		}
		r.scanner.SetSchedule(mediasource.Schedule{Change: time.Minute, Whole: 36 * time.Hour, Hour: 3, Zone: time.UTC})
		y, m, d := time.Unix(int64(begun), 0).UTC().Date()
		if got, want := read().deadline[src], float64(time.Date(y, m, d+1, 3, 0, 0, 0, time.UTC).Unix()); got != want {
			t.Errorf("every night at 3 the deadline reads %v, want the second night's %v", got, want)
		}
		r.scanner.SetSchedule(mediasource.Schedule{Change: time.Minute, Whole: 12 * time.Hour})
		r.scanner.SetSchedule(mediasource.Schedule{Change: time.Minute})
		if got, want := read().deadline[src], begun+(24*time.Hour).Seconds(); got != want {
			t.Errorf("a refused schedule moved the deadline to %v, want %v kept", got, want)
		}
	})
}

func TestSourceReachableFollowsTickOutcomes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, movieCaps, daily)
		r.put(1, 1)
		b := newAdapter(r.lib, movieCaps)
		r.over(setOf(t, map[media.SourceID]*adapter{src: r.ad, other: b}))
		read := gatherer(t, r.scanner)
		failProbe := func(c mediasource.Cause) {
			r.ad.setProbe(func(context.Context) error {
				return &mediasource.SourceError{Cause: c, Err: errtext.New(c.String())}
			})
		}
		want := func(step string, v float64) {
			t.Helper()
			if got, ok := read().reachable[src]; !ok || got != v {
				t.Errorf("%s: the series reads %v (present %v), want %v", step, got, ok, v)
			}
		}
		failProbe(mediasource.Unauthorized)
		if got := read().reachable; len(got) != 0 {
			t.Errorf("before Run the series are %v, want none", got)
		}
		r.start(t)
		advance(10 * time.Second)
		want("after a refused first probe", 0)

		r.ad.setProbe(nil)
		advance(daily.Change)
		advance(30 * time.Second)
		want("after a good probe", 1)

		failProbe(mediasource.NotFound)
		advance(daily.Change)
		want("after a probe answered by a 404", 0)
		failProbe(mediasource.Protocol)
		advance(daily.Change)
		want("after a probe answered by something not its API", 0)
		r.ad.setProbe(nil)
		advance(daily.Change)
		want("after the probe answered again", 1)

		r.ad.Fail("Items", unreachable("down"))
		if _, err := r.scanner.Start(t.Context(), scan.Request{Owner: 1, Source: src}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		want("after a whole pass the source stopped answering", 0)
		r.ad.Fail("Items", nil)
		advance(4 * time.Minute)
		want("after the whole pass completed", 1)

		r.scanner.Reload(setOf(t, map[media.SourceID]*adapter{other: b}), nil, nil, nil)
		got := read().reachable
		if _, ok := got[src]; ok {
			t.Errorf("the removed source still has a series: %v", got)
		}
		if got[other] != 1 {
			t.Errorf("the kept source's series reads %v, want 1", got[other])
		}
	})
}
