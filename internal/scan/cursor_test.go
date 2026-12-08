package scan_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// bothCaps serves both kinds, each under the change cursor.
var bothCaps = mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Episode: {Changes: true}, media.Movie: {Changes: true}}, Folders: true}

// showRoot is series n with one episode at /tv/n/S01E01.mkv.
func showRoot(n int) sourcetest.LibRoot {
	ref := mediasource.NativeRef{ID: mediasource.NativeID(fmt.Sprint(n)), Kind: media.Episode}
	ids := media.ExternalIDs{TVDB: uint64(80000 + n)}
	return sourcetest.LibRoot{
		Root: mediasource.Root{Native: ref, Title: fmt.Sprintf("Show %d", n), External: ids, Scheme: media.TVDB, Order: mediasource.Order{ID: "official", KeyOrder: true}},
		Items: []mediasource.Item{{
			Native: mediasource.NativeID(fmt.Sprint(2000 + n)), External: ids, VideoPath: fmt.Sprintf("/tv/%d/S01E01.mkv", n),
			SeriesNumbering: media.Numbering{Scheme: media.TVDB, Season: 1, Episode: 1},
		}},
	}
}

// storedCursor is the store's cursor row; false when none.
func (r *rig) storedCursor(t *testing.T) (statedb.StoredCursor, bool) {
	t.Helper()
	c, ok, err := r.db.Store.SourceCursor(t.Context(), src)
	if err != nil {
		t.Fatal(err)
	}
	return c, ok
}

// storeCursorOf completes one empty batch pass storing the Fake's head as
// read from instance over kinds.
func (r *rig) storeCursorOf(t *testing.T, instance string, kinds ...media.Kind) {
	t.Helper()
	_, c, err := r.ad.Fake.Changes(t.Context(), mediasource.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	p, err := r.db.BeginPass(t.Context(), src, statedb.PassScope{Roots: []mediasource.NativeRef{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.Store.FinishPass(t.Context(), src, p, true, statedb.PassEnd{Cursor: statedb.ReplaceCursor(c, instance, kinds)}); err != nil {
		t.Fatal(err)
	}
}

// reprobe makes the Set's next probe answer caps from instance, and lets the
// age rule renew the probe.
func (r *rig) reprobe(instance string, caps mediasource.Capabilities) {
	r.ad.SetProbe(mediasource.Probe{Version: "fake", Instance: instance, Capabilities: caps})
	advance(time.Hour + daily.Change)
}

// A walk whose film enumeration fails finishes TV: the gone show retires,
// no film retires across a restart, the cursor stays where it was, and the
// pass counts as failed for the alert and the backoff.
func TestUnfinishedKindFailsWalkAndKeepsCursor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, bothCaps, daily)
		r.lib.Put(showRoot(1))
		r.lib.Put(showRoot(2))
		r.put(1, 33)
		r.start(t)
		advance(30 * time.Second)
		if n := len(r.listed(t)); n != 35 {
			t.Fatalf("the boot walk listed %d roots, want 35", n)
		}
		held := r.stored(t)
		r.lib.Remove(showRoot(2).Root.Native)
		r.ad.FailKind(media.Movie, unreachable("film page 2 failed"))
		r.ad.took("Items")
		r.ad.took("Probe")
		r.scanner.PassNow()
		synctest.Wait()
		if n := len(r.ad.took("Items")); n != 1 {
			t.Fatalf("%d walks after PassNow, want 1", n)
		}
		if n := len(r.ad.took("Probe")); n != 2 {
			t.Errorf("%d probes for the pass, want the tick's and one after the unfinished kind", n)
		}
		got := r.listed(t)
		if slices.Contains(got, "Show 2") {
			t.Errorf("the finished TV kind kept the gone Show 2: %v", got)
		}
		if len(got) != 34 {
			t.Errorf("listed %d roots after the walk, want Show 1 and the 33 films", len(got))
		}
		if c := r.stored(t); !sameBytes(c, held) {
			t.Errorf("stored cursor %x after an unfinished kind, want the held %x", c, held)
		}
		if _, ok := r.alert(sourceAlert); !ok {
			t.Error("a walk with an unfinished kind raised no source alert")
		}
		if jobs := r.liveJobs(status.Scan); len(jobs) != 0 {
			t.Errorf("live scan jobs %+v after the walk", jobs)
		}
		r.restart(t)
		if n := len(r.listed(t)); n != 34 {
			t.Errorf("listed %d roots after the restart, want 34", n)
		}
		if c := r.stored(t); !sameBytes(c, held) {
			t.Errorf("stored cursor %x after the restart, want the held %x", c, held)
		}
	})
}

// A walk leaving TV unfinished keeps the TV checkpoint, so a TV change made
// before that walk is read by the next poll.
func TestUnfinishedKindChangeReadByNextPoll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, bothCaps, daily)
		r.lib.Put(showRoot(1))
		r.put(1, 1)
		r.start(t)
		advance(30 * time.Second)
		r.lib.Put(showRoot(3))
		r.ad.FailKind(media.Episode, unreachable("series list failed"))
		r.scanner.PassNow()
		synctest.Wait()
		r.ad.FailKind(media.Episode, nil)
		r.ad.took("Root")
		advance(daily.Change)
		if roots := r.ad.took("Root"); len(roots) != 1 || roots[0].root != showRoot(3).Root.Native {
			t.Errorf("the poll after the walk read %+v, want Show 3", roots)
		}
	})
}

// An Expired cursor is deleted even when the walk replacing it fails, so a
// restart does not read it again.
func TestExpiredCursorInvalidated(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, movieCaps, daily, 1)
		if r.stored(t) == nil {
			t.Fatal("the boot walk stored no cursor")
		}
		r.ad.Fail("Changes", &mediasource.SourceError{Cause: mediasource.Expired, Err: errors.New("history pruned")})
		r.ad.Fail("Items", unreachable("down"))
		advance(daily.Change)
		r.ad.Fail("Changes", nil)
		advance(daily.Change)
		if n := len(r.ad.took("Items")); n != 1 {
			t.Fatalf("%d walks after the expiry, want 1", n)
		}
		if c := r.stored(t); c != nil {
			t.Errorf("stored cursor %x after an expiry and a failed walk, want none", c)
		}
	})
}

// A stored cursor read from another instance, or covering other kinds than
// the probe's, is not polled from: the loop walks at once and the walk
// stores the probe's instance and kinds.
func TestStoredCursorOfOtherCoverageWalks(t *testing.T) {
	for _, tc := range []struct {
		name     string
		instance string
		kinds    []media.Kind
	}{
		{"another instance", "a", []media.Kind{media.Movie}},
		{"other kinds", "b", []media.Kind{media.Episode, media.Movie}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t, movieCaps, daily)
				r.ad.SetProbe(mediasource.Probe{Version: "fake", Instance: "b", Capabilities: movieCaps})
				if _, err := r.set.Probe(t.Context(), src); err != nil {
					t.Fatal(err)
				}
				r.put(1, 2)
				r.storeCursorOf(t, tc.instance, tc.kinds...)
				r.start(t)
				if ch := r.ad.took("Changes"); len(ch) != 1 || len(ch[0].cursor) != 0 {
					t.Errorf("Changes calls %+v, want only the walk's head read", ch)
				}
				if n := len(r.ad.took("Items")); n != 1 {
					t.Fatalf("%d walks at boot, want 1", n)
				}
				c, ok := r.storedCursor(t)
				if !ok || c.Instance != "b" || !slices.Equal(c.Kinds, []media.Kind{media.Movie}) {
					t.Errorf("stored %+v, %v; want instance b over films", c, ok)
				}
			})
		})
	}
}

// A replacement instance answering under the same source id invalidates
// the cursor the loop holds: one walk, then polling from its head.
func TestReplacedInstanceWalksOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, movieCaps, daily, 1)
		r.reprobe("b", movieCaps)
		if n := len(r.ad.took("Items")); n != 1 {
			t.Fatalf("%d walks after the instance changed, want 1", n)
		}
		if c, _ := r.storedCursor(t); c.Instance != "b" {
			t.Errorf("stored instance %q, want b", c.Instance)
		}
		advance(daily.Change)
		if n := len(r.ad.took("Items")); n != 0 {
			t.Errorf("%d more walks, want polling only", n)
		}
	})
}

// A kind gaining Changes costs one walk, which sets the baseline, then the
// loop polls.
func TestKindGainingChangesWalksOnceThenPolls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		walkOnly := mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Movie: {}}, Folders: true}
		r := booted(t, walkOnly, daily, 1)
		r.reprobe("", movieCaps)
		if n := len(r.ad.took("Items")); n != 1 {
			t.Fatalf("%d walks after films gained Changes, want 1", n)
		}
		head := r.head(t)
		if c := r.stored(t); !sameBytes(c, head) {
			t.Errorf("stored %x after the walk, want its head %x", c, head)
		}
		r.put(2, 2)
		r.ad.took("Changes")
		advance(daily.Change)
		if ch := r.ad.took("Changes"); len(ch) != 1 || !sameBytes(ch[0].cursor, head) {
			t.Errorf("the next tick read %+v, want one poll from the head", ch)
		}
		if roots := r.ad.took("Root"); len(roots) != 1 || roots[0].root != movieRef(2) {
			t.Errorf("the poll read %+v, want movie 2", roots)
		}
	})
}

// Changes turning off stops polling without an alert, the walk keeps the
// stored cursor, and once Changes returns after a restart the loop polls
// from that cursor again.
func TestChangesOffWalkRestartOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		walkOnly := mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Movie: {}}, Folders: true}
		r := booted(t, movieCaps, daily, 1)
		held := r.stored(t)
		r.reprobe("", walkOnly)
		r.ad.took("Changes")
		advance(2 * daily.Change)
		if ch := r.ad.took("Changes"); len(ch) != 0 {
			t.Errorf("%d Changes calls while the source declares none", len(ch))
		}
		if a, ok := r.alert(sourceAlert); ok {
			t.Errorf("Changes turning off raised %+v", a)
		}
		r.scanner.PassNow()
		synctest.Wait()
		if n := len(r.ad.took("Items")); n != 1 {
			t.Fatalf("%d walks after PassNow, want 1", n)
		}
		if c := r.stored(t); !sameBytes(c, held) {
			t.Errorf("stored %x after a walk without Changes, want the held %x", c, held)
		}
		r.put(2, 2)
		r.ad.SetProbe(mediasource.Probe{Version: "fake", Capabilities: movieCaps})
		if _, err := r.set.Probe(t.Context(), src); err != nil {
			t.Fatal(err)
		}
		r.ad.took("Changes")
		r.restart(t)
		if ch := r.ad.took("Changes"); len(ch) != 1 || !sameBytes(ch[0].cursor, held) {
			t.Errorf("the restart's first tick read %+v, want one poll from the held %x", ch, held)
		}
		if roots := r.ad.took("Root"); len(roots) != 1 || roots[0].root != movieRef(2) {
			t.Errorf("the poll read %+v, want movie 2", roots)
		}
	})
}

// An expired cursor is deleted from the store at once, so a walk failing
// before it opens its pass leaves no cursor a restart would poll from.
func TestExpiryDropsStoredCursor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, movieCaps, daily, 1)
		if r.stored(t) == nil {
			t.Fatal("the boot walk stored no cursor")
		}
		r.ad.Fail("Changes", &mediasource.SourceError{Cause: mediasource.Expired, Err: errors.New("history pruned")})
		advance(daily.Change)
		advance(daily.Change)
		if n := len(r.ad.took("Items")); n != 0 {
			t.Fatalf("%d walks, want none: the head read fails", n)
		}
		if c := r.stored(t); c != nil {
			t.Errorf("stored cursor %x after an expiry, want none", c)
		}
	})
}

// A failed first walk's head serves the polls during its backoff, but no
// batch stores it: no complete walk backs it.
func TestFailedWalkHeadIsNotStored(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, movieCaps, daily)
		r.put(1, 2)
		r.ad.Fail("Items", unreachable("down"))
		r.start(t)
		advance(30 * time.Second)
		j, err := r.scanner.Start(t.Context(), refetch(1, 1))
		if err != nil {
			t.Fatal(err)
		}
		advance(daily.Change)
		if got := r.job(t, j.ID); got.State != status.Done || got.Outcome != status.Succeeded {
			t.Fatalf("the refetch during the backoff: %v %v, want succeeded", got.State, got.Outcome)
		}
		if c := r.stored(t); c != nil {
			t.Errorf("stored cursor %x after a batch over a failed walk's head, want none", c)
		}
	})
}

// A walk over the kinds a mixed source serves now retires no root of a
// kind it stopped serving: it never enumerated them.
func TestWalkRetiresOnlyServedKinds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, bothCaps, daily)
		r.lib.Put(showRoot(1))
		r.put(1, 1)
		r.start(t)
		advance(30 * time.Second)
		if got := r.listed(t); len(got) != 2 {
			t.Fatalf("listed %v after the boot walk, want the show and the film", got)
		}
		r.reprobe("", movieCaps)
		r.scanner.PassNow()
		synctest.Wait()
		if got := r.listed(t); !slices.Equal(got, []string{"Movie 1", "Show 1"}) {
			t.Errorf("listed %v after a films-only walk, want the show kept", got)
		}
	})
}
