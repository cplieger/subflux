package scan_test

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/statedb"
)

var (
	entryBefore = mediasource.Fingerprints{Connection: [32]byte{1}, Entry: [32]byte{2}}
	// rekeyedEntry differs from entryBefore in its connection only, as a key
	// rotation or an address edit does.
	rekeyedEntry = mediasource.Fingerprints{Connection: [32]byte{3}, Entry: [32]byte{2}}
)

// reconcile is ReconcileScope of src under fp.
func (r *rig) reconcile(t *testing.T, fp mediasource.Fingerprints) statedb.ScopeChange {
	t.Helper()
	change, err := r.db.ReconcileScope(t.Context(), src, fp)
	if err != nil {
		t.Fatal(err)
	}
	return change
}

// answerAs makes the Set's probe answer instance now.
func (r *rig) answerAs(t *testing.T, instance string) {
	t.Helper()
	r.ad.SetProbe(mediasource.Probe{Version: "fake", Instance: instance, Capabilities: movieCaps})
	if _, err := r.set.Probe(t.Context(), src); err != nil {
		t.Fatal(err)
	}
}

// pendingAfterBoot boots the rig answering from i1, so its walk stores a
// cursor naming i1, then stops it and reconciles a connection-only edit,
// which waits for the next probe.
func pendingAfterBoot(t *testing.T) (*rig, []byte) {
	t.Helper()
	r := newRig(t, movieCaps, daily)
	r.answerAs(t, "i1")
	if change := r.reconcile(t, entryBefore); change != statedb.ScopeKept {
		t.Fatalf("the first reconcile: %v, want kept", change)
	}
	r.put(1, 1)
	r.start(t)
	advance(30 * time.Second)
	held := r.stored(t)
	if held == nil {
		t.Fatal("the boot walk stored no cursor")
	}
	r.stop()
	if change := r.reconcile(t, rekeyedEntry); change != statedb.ScopePending {
		t.Fatalf("a connection edit over a cursor from i1: %v, want pending", change)
	}
	r.ad.took("Items")
	return r, held
}

// The loop's first tick on a pending connection edit confirms it when the
// probe answers the cursor's instance: the scope, the cursor and the rows
// are kept and no walk runs before the startup one.
func TestPendingEditConfirmedBySameInstance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, held := pendingAfterBoot(t)
		r.restart(t)
		if change := r.reconcile(t, rekeyedEntry); change != statedb.ScopeKept {
			t.Errorf("after the probe answered i1 the edit is %v, want confirmed", change)
		}
		if n := len(r.ad.took("Items")); n != 0 {
			t.Errorf("%d walks at once after a confirmed edit, want none", n)
		}
		if c := r.stored(t); !sameBytes(c, held) {
			t.Errorf("stored cursor %x, want the held %x", c, held)
		}
		if got := r.listed(t); len(got) != 1 {
			t.Errorf("listed %v after a confirmed edit, want movie 1 kept", got)
		}
	})
}

// A pending connection edit answered by another instance, or by none, bumps
// the scope before any pass: the titles of before stay listed until the walk
// ends, and the walk stores the new instance's head.
func TestPendingEditOfOtherInstanceBumps(t *testing.T) {
	for _, instance := range []string{"i2", ""} {
		t.Run("instance "+instance, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r, _ := pendingAfterBoot(t)
				r.answerAs(t, instance)
				var bumped []media.SourceID
				r.bumped = func(_ context.Context, id media.SourceID) { bumped = append(bumped, id) }
				started := r.ad.blockWalk()
				r.restart(t)
				walkStarted(t, started)
				if !slices.Equal(bumped, []media.SourceID{src}) {
					t.Errorf("Bumped called with %v, want the source once", bumped)
				}
				if got := r.listed(t); !slices.Equal(got, []string{"Movie 1"}) {
					t.Errorf("listed %v during the walk, want the titles of before", got)
				}
				if change := r.reconcile(t, rekeyedEntry); change != statedb.ScopeKept {
					t.Errorf("after the probe answered %q the edit is %v, want settled", instance, change)
				}
				if _, ok := r.storedCursor(t); ok {
					t.Error("the bump kept the cursor read from i1")
				}
			})
		})
	}
}
