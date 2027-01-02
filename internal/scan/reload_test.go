package scan_test

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
	"github.com/cplieger/subflux/internal/scan"
	"github.com/cplieger/subflux/internal/status"
)

// over replaces the rig's scanner, before start, with one over set.
func (r *rig) over(set *mediasource.Set) {
	r.set.Close()
	r.set = set
	r.scanner = scan.New(r.deps(), set)
}

// gated makes a's walk wait on release before it reads, and answers a
// channel that receives once per walk started.
func gated(a *adapter, release <-chan struct{}) <-chan struct{} {
	walking := make(chan struct{}, 4)
	a.setItems(func(ctx context.Context, y yieldFunc, u mediasource.Unread) error {
		walking <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
			return &mediasource.SourceError{Cause: mediasource.Unreachable, Err: ctx.Err()}
		}
		return a.Fake.Items(ctx, bothKinds, y, u)
	})
	return walking
}

func TestReloadKeepsUnchangedLoop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, movieCaps, daily)
		r.put(1, 1)
		var otherLib sourcetest.Library
		otherLib.Put(movieRoot(2))
		a, b := r.ad, newAdapter(&otherLib, movieCaps)
		r.over(setOf(t, map[media.SourceID]*adapter{src: a, other: b}))
		r.start(t)
		advance(30 * time.Second)
		advance(time.Hour)
		a.took("Items")
		b.took("Items")

		release := make(chan struct{})
		walking := gated(b, release)
		running, err := r.scanner.Start(t.Context(), scan.Request{Owner: 1, Source: other})
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		<-walking
		a2, b2 := newAdapter(r.lib, movieCaps), newAdapter(&otherLib, movieCaps)
		r.scanner.Reload(setOf(t, map[media.SourceID]*adapter{src: a2, other: b2}), []media.SourceID{src}, nil, nil)
		synctest.Wait()
		if n := len(a2.took("Items")); n != 1 {
			t.Errorf("the changed source's new Set walked %d times after the Reload, want one pass at once", n)
		}
		if got := r.job(t, running.ID); got.State != status.Running {
			t.Errorf("the unchanged source's running pass is %v %v after the Reload, want untouched", got.State, got.Outcome)
		}
		close(release)
		synctest.Wait()
		ended := time.Now()
		if got := r.job(t, running.ID); got.Outcome != status.Succeeded {
			t.Errorf("the unchanged source's pass ended %v, want Succeeded on its Set", got.Outcome)
		}
		advance(daily.Whole - time.Second)
		if n := len(b2.took("Items")); n != 0 {
			t.Errorf("the unchanged source walked %d times before its kept schedule", n)
		}
		advance(time.Second)
		if got := gaps(ended, b2.took("Items")); len(got) != 1 || got[0] != daily.Whole {
			t.Errorf("the unchanged source's next pass came at %v on the new Set, want one a whole interval after its pass", got)
		}
		if n := len(b.took("Items")); n != 1 {
			t.Errorf("the old Set walked the unchanged source %d times, want only the pass in flight", n)
		}
	})
}

func TestRemovedSourceLoopEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, movieCaps, daily)
		r.put(1, 1)
		var otherLib sourcetest.Library
		otherLib.Put(movieRoot(2))
		b := newAdapter(&otherLib, movieCaps)
		r.over(setOf(t, map[media.SourceID]*adapter{src: r.ad, other: b}))
		r.start(t)
		advance(30 * time.Second)
		two := movieRef(2)
		queued, err := r.scanner.Start(t.Context(), scan.Request{Owner: 1, Source: other, Root: &two})
		if err != nil {
			t.Fatal(err)
		}
		b.took("Probe")
		r.scanner.Reload(setOf(t, map[media.SourceID]*adapter{src: r.ad}), nil, nil, nil)
		if got := r.job(t, queued.ID); got.State != status.Done || got.Outcome != status.Interrupted {
			t.Errorf("the removed source's queued request is %v %v, want Done Interrupted", got.State, got.Outcome)
		}
		if _, err := r.scanner.Start(t.Context(), scan.Request{Owner: 1, Source: other}); causeOf(err) != mediasource.UnknownSource {
			t.Errorf("Start for the removed source = %v, want UnknownSource", err)
		}
		advance(daily.Whole)
		if n := len(b.took("Probe")); n != 0 {
			t.Errorf("the removed source was probed %d times after the Reload", n)
		}
		if n := len(r.ad.took("Items")); n != 2 {
			t.Errorf("the kept source walked %d times, want its boot pass and its daily one", n)
		}
	})
}

func TestScheduleHotChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, movieCaps, daily, 2)
		passed := time.Now()
		head := r.stored(t)
		one := movieRef(1)
		if _, err := r.scanner.Start(t.Context(), scan.Request{Owner: 1, Source: src, Root: &one}); err != nil {
			t.Fatal(err)
		}
		advance(5 * time.Second)
		r.scanner.SetSchedule(mediasource.Schedule{Change: 10 * time.Second, Whole: time.Hour})
		advance(5 * time.Second)
		ch := r.ad.took("Changes")
		if len(ch) != 1 || !sameBytes(ch[0].cursor, head) {
			t.Errorf("10 s after the boot tick the checks were %+v, want one from the kept cursor %x", ch, head)
		}
		if got := reads(r.ad.took("Root"), one); len(got) != 1 {
			t.Errorf("the queued refetch was read %d times at the re-armed tick, want once", len(got))
		}
		advance(time.Hour - 10*time.Second)
		if got := gaps(passed, r.ad.took("Items")); len(got) != 1 || got[0] != time.Hour {
			t.Errorf("the next whole pass came after %v, want one an hour after the boot pass", got)
		}
		r.ad.took("Changes")
		r.scanner.SetSchedule(mediasource.Schedule{})
		advance(10 * time.Second)
		if n := len(r.ad.took("Changes")); n != 1 {
			t.Errorf("after a refused zero schedule %d checks ran in 10 s, want the kept 10 s interval's one", n)
		}
	})
}

// TestAtAnHour: with an hour the next full scan begins then, and a new download is searched
// from then on, but at once when a person has its title read again.
func TestAtAnHour(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, movieCaps, mediasource.Schedule{Change: time.Minute, Whole: 24 * time.Hour, Hour: 3, Zone: time.UTC, NewAtHour: true}, 2)
		due := func() int {
			t.Helper()
			works, err := r.db.NextWork(t.Context(), 100)
			if err == nil {
				err = r.db.AckWork(t.Context(), works)
			}
			if err != nil {
				t.Fatal(err)
			}
			return len(works)
		}
		due()
		r.ad.took("Items")
		r.put(3, 4)
		advance(time.Minute)
		if n := due(); n != 0 {
			t.Errorf("%d new films are due at once, want them to wait for 3 o'clock", n)
		}
		three := movieRef(3)
		if _, err := r.scanner.Start(t.Context(), scan.Request{Owner: 1, Source: src, Root: &three}); err != nil {
			t.Fatal(err)
		}
		advance(time.Minute)
		if n := due(); n != 1 {
			t.Errorf("%d are due after a person asked for one, want it alone", n)
		}
		y, m, d := time.Now().UTC().Date()
		hour := time.Date(y, m, d, 3, 0, 0, 0, time.UTC)
		advance(time.Until(hour) - time.Minute)
		if n := due(); n != 0 {
			t.Errorf("%d are due a minute before, want none", n)
		}
		advance(time.Minute)
		if n := due(); n != 4 {
			t.Errorf("%d are due at 3 o'clock, want the other one and the three of the full scan", n)
		}
		advance(24 * time.Hour)
		if got := gaps(hour, r.ad.took("Items")); len(got) != 2 || got[0] != 0 || got[1] != 24*time.Hour {
			t.Errorf("full scans %v after that hour, want one then and one a day later", got)
		}
	})
}

// TestRestartAtAnHour: with an hour a restart by day begins no full scan, and one that was
// missed comes at once. Without an hour each start begins one.
func TestRestartAtAnHour(t *testing.T) {
	walkOnly := mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Movie: {}}, Folders: true}
	for what, c := range map[string]struct {
		sched mediasource.Schedule
		caps  mediasource.Capabilities
		down  time.Duration
		scans int
	}{
		"by day":              {mediasource.Schedule{Change: time.Minute, Whole: 24 * time.Hour, Hour: 3, Zone: time.UTC}, movieCaps, time.Hour, 0},
		"by day, listed only": {mediasource.Schedule{Change: time.Minute, Whole: 24 * time.Hour, Hour: 3, Zone: time.UTC}, walkOnly, time.Hour, 0},
		"after the night":     {mediasource.Schedule{Change: time.Minute, Whole: 24 * time.Hour, Hour: 3, Zone: time.UTC}, movieCaps, 25 * time.Hour, 1},
		"without an hour":     {mediasource.Schedule{Change: time.Minute, Whole: 24 * time.Hour}, movieCaps, time.Hour, 1},
	} {
		t.Run(what, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := booted(t, c.caps, c.sched, 2)
				advance(5 * time.Hour) // past the hour
				r.ad.took("Items")
				r.stop()
				time.Sleep(c.down)
				r.restart(t)
				advance(10 * time.Minute)
				if got := r.ad.took("Items"); len(got) != c.scans {
					t.Errorf("%d full scans after the start, want %d", len(got), c.scans)
				}
			})
		})
	}
}

// TestRestartWithATitleUnread: a title whose read has failed is read after the next start,
// though with an hour that one begins no full scan otherwise.
func TestRestartWithATitleUnread(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, movieCaps, mediasource.Schedule{Change: time.Minute, Whole: 7 * 24 * time.Hour, Hour: 3, Zone: time.UTC}, 2)
		two := movieRef(2)
		r.ad.FailRoot(two, &mediasource.SourceError{Cause: mediasource.Protocol, Err: errtext.New("made up")})
		r.put(2, 2)
		advance(2 * time.Minute)
		r.ad.took("Items")
		r.ad.FailRoot(two, nil)
		r.restart(t)
		advance(10 * time.Minute)
		if got := r.ad.took("Items"); len(got) != 1 {
			t.Errorf("%d full scans after the start, want one for the title that could not be read", len(got))
		}
	})
}

// TestNewHourCountsFromItsSave: an hour that is set when that of today is over begins a full
// scan tomorrow and none now.
func TestNewHourCountsFromItsSave(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, movieCaps, daily, 2)
		advance(20 * time.Hour)
		r.ad.took("Items")
		now := time.Now().UTC()
		r.scanner.SetSchedule(mediasource.Schedule{Change: time.Minute, Whole: 24 * time.Hour, Hour: mediasource.Hour(now.Hour() - 1), Zone: time.UTC, From: now})
		advance(20 * time.Hour)
		if got := r.ad.took("Items"); len(got) != 0 {
			t.Errorf("%d full scans before the hour of tomorrow", len(got))
		}
		advance(4 * time.Hour)
		if got := r.ad.took("Items"); len(got) != 1 {
			t.Errorf("%d full scans at the hour of tomorrow, want one", len(got))
		}
	})
}

func TestSecretOnlyEditKeepsSchedule(t *testing.T) {
	t.Run("a rekeyed source keeps its loop and reads through the new Set", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := booted(t, movieCaps, daily, 2)
			passed := time.Now()
			head := r.stored(t)
			advance(time.Hour)
			one := movieRef(1)
			if _, err := r.scanner.Start(t.Context(), scan.Request{Owner: 1, Source: src, Root: &one}); err != nil {
				t.Fatal(err)
			}
			rekeyed := newAdapter(r.lib, movieCaps)
			r.scanner.Reload(setOf(t, map[media.SourceID]*adapter{src: rekeyed}), nil, []media.SourceID{src}, nil)
			synctest.Wait()
			if n := len(rekeyed.took("Items")); n != 0 {
				t.Errorf("a key-only edit ran %d whole passes at once", n)
			}
			advance(daily.Change)
			ch := rekeyed.took("Changes")
			if len(ch) != 1 || !sameBytes(ch[0].cursor, head) {
				t.Errorf("the next tick checked %+v through the new Set, want one from the kept cursor %x", ch, head)
			}
			if got := reads(rekeyed.took("Root"), one); len(got) != 1 {
				t.Errorf("the kept queue's refetch was read %d times through the new Set, want once", len(got))
			}
			advance(daily.Whole - time.Hour - daily.Change)
			if got := gaps(passed, rekeyed.took("Items")); len(got) != 1 || got[0] != daily.Whole {
				t.Errorf("the next whole pass came at %v, want the kept schedule's one", got)
			}
		})
	})
	t.Run("a changed source runs a whole pass at once", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := booted(t, movieCaps, daily, 2)
			advance(time.Hour)
			moved := newAdapter(r.lib, movieCaps)
			r.scanner.Reload(setOf(t, map[media.SourceID]*adapter{src: moved}), []media.SourceID{src}, nil, nil)
			synctest.Wait()
			if n := len(moved.took("Items")); n != 1 {
				t.Errorf("a url edit ran %d whole passes at once, want 1", n)
			}
		})
	})
}

func TestSecretOnlyEditRetriesFailedPassAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, movieCaps, daily, 1)
		r.ad.Fail("Items", &mediasource.SourceError{Cause: mediasource.Unauthorized})
		if _, err := r.scanner.Start(t.Context(), scan.Request{Owner: 1, Source: src}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		for _, d := range backoffs[:4] {
			advance(d)
		}
		if a, ok := r.alert(sourceAlert); !ok || a.Cause != status.CauseCredentials {
			t.Fatalf("after the refused passes the alert is %+v, %v", a, ok)
		}
		fixed := newAdapter(r.lib, movieCaps)
		r.scanner.Reload(setOf(t, map[media.SourceID]*adapter{src: fixed}), nil, []media.SourceID{src}, nil)
		advance(daily.Change)
		if n := len(fixed.took("Items")); n != 1 {
			t.Errorf("the 16-minute backoff held the rekeyed source's retry: %d passes at the next wake, want 1", n)
		}
		if a, ok := r.alert(sourceAlert); ok {
			t.Errorf("the complete pass on the new key kept %+v", a)
		}
	})
}

// Reload's prepare runs once the walk in flight on a rekeyed source has
// been cancelled and has returned, so no call of the old entry lands after
// the replacement is published.
func TestReloadPreparesAfterLoopsStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, movieCaps, daily, 1)
		var returned atomic.Bool
		started := make(chan struct{})
		r.ad.setItems(func(ctx context.Context, _ yieldFunc, _ mediasource.Unread) error {
			close(started)
			<-ctx.Done()
			returned.Store(true)
			return &mediasource.SourceError{Cause: mediasource.Unreachable, Err: ctx.Err()}
		})
		r.scanner.Rewalk([]media.SourceID{src})
		synctest.Wait()
		walkStarted(t, started)
		inFlight := true
		r.scanner.Reload(setOf(t, map[media.SourceID]*adapter{src: newAdapter(r.lib, movieCaps)}), nil, []media.SourceID{src}, func() []media.SourceID {
			inFlight = !returned.Load()
			return nil
		})
		if inFlight {
			t.Error("prepare ran while the rekeyed source's walk was in flight")
		}
	})
}

// A rekeyed source prepare answers as bumped gets a fresh loop: its queued
// request ends Interrupted and the new Set walks at once.
func TestReloadReplacesBumpedLoop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, movieCaps, daily, 1)
		one := movieRef(1)
		queued, err := r.scanner.Start(t.Context(), scan.Request{Owner: 1, Source: src, Root: &one})
		if err != nil {
			t.Fatal(err)
		}
		fresh := newAdapter(r.lib, movieCaps)
		r.scanner.Reload(setOf(t, map[media.SourceID]*adapter{src: fresh}), nil, []media.SourceID{src}, func() []media.SourceID {
			return []media.SourceID{src}
		})
		synctest.Wait()
		if got := r.job(t, queued.ID); got.State != status.Done || got.Outcome != status.Interrupted {
			t.Errorf("the bumped source's queued request is %v %v, want Done Interrupted", got.State, got.Outcome)
		}
		if n := len(fresh.took("Items")); n != 1 {
			t.Errorf("the bumped source walked %d times at once, want 1", n)
		}
	})
}
