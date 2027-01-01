package scan_test

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/statedb"
)

// rekey saves src with another key, as a rotation does.
func (r *rig) rekey(t *testing.T) {
	t.Helper()
	if err := r.db.Change(t.Context(), "rekey", func(ctx context.Context, tx *sqlitestore.Tx) error {
		c := r.row(t)
		c.APIKey = masked.NewSecret("another key")
		_, _, err := r.db.SaveSource(ctx, tx, statedb.Seen{Tag: c.Tag}, &c.Config, nil)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// row is src as it is stored.
func (r *rig) row(t *testing.T) statedb.SourceRow {
	t.Helper()
	all, err := r.db.Sources(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return all[slices.IndexFunc(all, func(s statedb.SourceRow) bool { return s.ID == src })]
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
// cursor naming i1, then stops it and saves another key, which waits for the
// next probe.
func pendingAfterBoot(t *testing.T) (*rig, []byte) {
	t.Helper()
	r := newRig(t, movieCaps, daily)
	r.answerAs(t, "i1")
	r.put(1, 1)
	r.start(t)
	advance(30 * time.Second)
	held := r.stored(t)
	if held == nil {
		t.Fatal("the boot walk stored no cursor")
	}
	r.stop()
	if r.rekey(t); !r.row(t).Pending {
		t.Fatal("another key over a cursor from i1 does not wait for the next answer")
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
		if r.row(t).Pending {
			t.Error("after the probe answered i1 the edit still waits")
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
				if r.row(t).Pending {
					t.Errorf("after the probe answered %q the edit still waits", instance)
				}
				if _, ok := r.storedCursor(t); ok {
					t.Error("the bump kept the cursor read from i1")
				}
			})
		})
	}
}
