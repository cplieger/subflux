package scan_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/status"
)

// A mapped source declaring no Folders, Changes, Events or Rescan scans
// through its boot walk, a later walk, a root failing in it and the
// retry that recovers it, and is never asked for its folders.
func TestMappedBareSourceScans(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bare := mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Movie: {Listing: mediasource.ListConsistent}}}
		sched := mediasource.Schedule{Change: 30 * time.Second, Whole: time.Hour}
		r := newRig(t, bare, sched, mappedTo("/media"))
		r.ad.setFolders(func(context.Context) ([]string, error) {
			return nil, &mediasource.SourceError{Cause: mediasource.Unsupported, Err: errors.New("lists no folders")}
		})
		r.put(1, 2)
		r.start(t)
		advance(30 * time.Second)
		if got := r.listed(t); !slices.Equal(got, []string{"Movie 1", "Movie 2"}) {
			t.Fatalf("after the boot walk the store lists %q, want movies 1 and 2", got)
		}
		r.put(3, 3)
		r.ad.FailRoot(movieRef(2), unreachable("timeout"))
		advance(sched.Whole)
		if got := r.listed(t); !slices.Equal(got, []string{"Movie 1", "Movie 2", "Movie 3"}) {
			t.Errorf("after a walk with movie 2 unread the store lists %q, want movie 3 added and movie 2 kept", got)
		}
		if _, ok := r.alert(sourceAlert); !ok {
			t.Error("a walk leaving movie 2 unread raised no source alert")
		}
		r.ad.FailRoot(movieRef(2), nil)
		advance(2 * time.Minute)
		if a, ok := r.alert(sourceAlert); ok {
			t.Errorf("the alert %+v stayed after movie 2's retry read it", a)
		}
		if reads := r.ad.took("Root"); !slices.ContainsFunc(reads, func(c call) bool { return c.root == movieRef(2) }) {
			t.Error("no retry read movie 2")
		}
		if f := r.ad.took("Folders"); len(f) != 0 {
			t.Errorf("the source was asked for its folders %d times, want never: it declares none", len(f))
		}
	})
}

// A refused credential at the liveness check fails the tick with its own
// class, on the source's backoff, and the snapshot health reads says so;
// the next good probe clears it and the change schedule resumes.
func TestRefusedCredentialKeepsClass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, movieCaps, tens, 2)
		r.ad.took("Probe")
		r.ad.Fail("Probe", &mediasource.SourceError{Cause: mediasource.Unauthorized, Err: errors.New("401")})
		start := time.Now()
		advance(tens.Change + 7*time.Minute)
		a, ok := r.alert(sourceAlert)
		if !ok || a.Cause != status.CauseCredentials {
			t.Errorf("alert %+v %v, want the refused key", a, ok)
		}
		snap, err := r.set.Snapshot(src)
		if err != nil || !snap.Probed || causeOf(snap.Err) != mediasource.Unauthorized {
			t.Errorf("snapshot = probed %v, err %v (%v), want the last good probe kept with an unauthorized error", snap.Probed, snap.Err, err)
		}
		if got := gaps(start, r.ad.took("Probe")); !slices.Equal(got, []time.Duration{tens.Change, time.Minute, 2 * time.Minute, 4 * time.Minute}) {
			t.Errorf("probes at gaps %v after the key was refused, want one change tick, then 1, 2 and 4 minutes", got)
		}
		if items := r.ad.took("Items"); len(items) != 0 {
			t.Errorf("%d walks while the key was refused, want none", len(items))
		}
		r.ad.Fail("Probe", nil)
		last := time.Now()
		advance(8*time.Minute + tens.Change)
		if a, ok := r.alert(sourceAlert); ok {
			t.Errorf("the alert %+v stayed after a good probe", a)
		}
		if got := gaps(last, r.ad.took("Probe")); !slices.Equal(got, []time.Duration{8 * time.Minute, tens.Change}) {
			t.Errorf("probes at gaps %v once the key was accepted, want the backoff's 8 minutes, then one change tick", got)
		}
	})
}

// A good probe answered elsewhere, such as a settings check, ends a
// failed tick's backoff: the next tick runs at once.
func TestGoodProbeElsewhereEndsTickBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, movieCaps, tens, 2)
		r.ad.Fail("Probe", unreachable("timeout"))
		advance(tens.Change + time.Minute + 35*time.Second)
		r.ad.took("Probe")
		r.ad.Fail("Probe", nil)
		at := time.Now()
		if _, err := r.set.Probe(t.Context(), src); err != nil {
			t.Fatalf("Probe: %v", err)
		}
		synctest.Wait()
		advance(tens.Change)
		if got := gaps(at, r.ad.took("Probe")); !slices.Equal(got, []time.Duration{0, 0, tens.Change}) {
			t.Errorf("probes at gaps %v after a good probe elsewhere, want it, the loop's at once and one change tick later", got)
		}
	})
}
