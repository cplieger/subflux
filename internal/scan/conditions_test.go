package scan_test

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
	"github.com/cplieger/subflux/internal/scan"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
)

var showCaps = mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Episode: {Changes: true, Orders: true}}, Folders: true}

// claiming is showRoot(n) under show 1's TVDB id.
func claiming(n int) sourcetest.LibRoot {
	s := showRoot(n)
	s.Root.External = showRoot(1).Root.External
	s.Items[0].External = s.Root.External
	return s
}

const conflictWords = "src lists 2 series under TVDB id 80001, so none of them is identified: correct the id in src so only one claims it"

// restartUnprobed restarts r over its store with a fresh status store and a
// probe that never answers, so the alert can come from the store alone.
func restartUnprobed(t *testing.T, r *rig) {
	t.Helper()
	r.stop()
	jobs, err := status.New(t.Context(), statustest.NewMemPersister())
	if err != nil {
		t.Fatal(err)
	}
	r.jobs, r.status = jobs, &statusHook{Store: jobs}
	r.ad.setProbe(func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	})
	r.ad.took("Items")
	r.ad.took("Root")
	r.scanner = scan.New(r.deps(), r.set)
	r.start(t)
	synctest.Wait()
}

// preserving reads dvdShow(3) once with its join answering, then again
// with the join failing, so the store holds it preserved.
func preserving(t *testing.T, r *rig, j *failJoin) {
	t.Helper()
	r.lib.Put(dvdShow(3))
	r.start(t)
	advance(30 * time.Second)
	j.mu.Lock()
	j.fail["3"] = true
	j.mu.Unlock()
	r.lib.Put(dvdShow(3))
	advance(daily.Change)
}

func TestRestartRaisesStoredConditionsBeforeAnyRead(t *testing.T) {
	t.Run("a conflict and a preserved root", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			j := &failJoin{fail: map[mediasource.NativeID]bool{}}
			r := newRig(t, showCaps, daily, joinedBy(j))
			r.lib.Put(showRoot(1))
			r.lib.Put(claiming(2))
			preserving(t, r, j)
			restartUnprobed(t, r)
			want := conflictWords + " (and 1 more condition)"
			if a, ok := r.alert(sourceAlert); !ok || a.Text != want {
				t.Errorf("before any read the alert is %q, %v; want %q", a.Text, ok, want)
			}
			if n := len(r.ad.took("Items")) + len(r.ad.took("Root")); n != 0 {
				t.Errorf("the restarted loop read %d times before its probe answered", n)
			}
		})
	})
	t.Run("a preserved root alone", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			j := &failJoin{fail: map[mediasource.NativeID]bool{}}
			r := newRig(t, showCaps, daily, joinedBy(j))
			preserving(t, r, j)
			restartUnprobed(t, r)
			want := "src lists a root in another episode order, and the episode list that places it cannot be read now"
			if a, ok := r.alert(sourceAlert); !ok || a.Text != want {
				t.Errorf("before any read the alert is %q, %v; want %q", a.Text, ok, want)
			}
		})
	})
}

// TestPreservedRootFailingAgainKeepsItsCondition pins that a stored
// preserved root whose next read fails for another reason still counts.
func TestPreservedRootFailingAgainKeepsItsCondition(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := &failJoin{fail: map[mediasource.NativeID]bool{}}
		r := newRig(t, showCaps, daily, joinedBy(j))
		preserving(t, r, j)
		r.ad.FailRoot(dvdShow(3).Root.Native, unreachable("timed out"))
		r.ad.took("Root")
		advance(time.Minute)
		if len(r.ad.took("Root")) == 0 {
			t.Fatal("the preserved root's retry read nothing once due")
		}
		a, ok := r.alert(sourceAlert)
		if !ok || !strings.Contains(a.Text, "timed out") || !strings.HasSuffix(a.Text, " (and 1 more condition)") {
			t.Errorf("with the preserved root's read failing the alert is %q, %v; want the read's failure and 1 more condition", a.Text, ok)
		}
	})
}

func TestSourceConditionRecoveringKeepsTheOther(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, showCaps, daily)
		r.lib.Put(showRoot(1))
		r.lib.Put(claiming(2))
		r.start(t)
		advance(30 * time.Second)
		if a, ok := r.alert(sourceAlert); !ok || a.Text != conflictWords {
			t.Fatalf("alert %q, %v; want %q", a.Text, ok, conflictWords)
		}
		r.ad.Fail("Probe", unreachable("down"))
		advance(daily.Change)
		want := "src cannot be reached; failing request: Probe: down (and 1 more condition)"
		if a, ok := r.alert(sourceAlert); !ok || a.Text != want {
			t.Errorf("with the source down the alert is %q, %v; want %q", a.Text, ok, want)
		}
		r.ad.Fail("Probe", nil)
		advance(daily.Change)
		if a, ok := r.alert(sourceAlert); !ok || a.Text != conflictWords {
			t.Errorf("once the source answers the alert is %q, %v; want the conflict's words %q", a.Text, ok, conflictWords)
		}
		r.lib.Put(showRoot(2))
		advance(daily.Change)
		if a, ok := r.alert(sourceAlert); ok {
			t.Errorf("a read ending the conflict kept %q", a.Text)
		}
	})
}
