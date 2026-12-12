package scan_test

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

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

var conflictOnly = condView{Cause: status.CauseConflict}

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
			want := condView{Cause: status.CauseConflict, Others: 1}
			if a, ok := r.alert(sourceAlert); !ok || a != want {
				t.Errorf("before any read the alert is %+v, %v; want %+v", a, ok, want)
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
			want := condView{Cause: status.CausePreserved, Catalogue: status.CatalogueTVDB, Series: "Show 3"}
			if a, ok := r.alert(sourceAlert); !ok || a != want {
				t.Errorf("live the alert is %+v, %v; want %+v", a, ok, want)
			}
			restartUnprobed(t, r)
			if a, ok := r.alert(sourceAlert); !ok || a != want {
				t.Errorf("before any read the alert is %+v, %v; want %+v", a, ok, want)
			}
		})
	})
}

// TestPreservedConditionNamesTheSeries: the source condition of a root
// preserved for an unreadable order or a refused catalogue token names the
// series by its source's title, on one line within the Set's 512-byte
// title bound, live and from the store after a restart.
func TestPreservedConditionNamesTheSeries(t *testing.T) {
	long := "Show\nThree " + strings.Repeat("é", 300)
	for _, tc := range []struct {
		name    string
		cause   string
		refused bool
	}{
		{name: "an order its catalogue cannot place", cause: status.CausePreserved},
		{name: "a refused catalogue token", cause: status.CauseCatalogue, refused: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				j := &failJoin{fail: map[mediasource.NativeID]bool{}, refused: tc.refused}
				r := newRig(t, showCaps, daily, joinedBy(j))
				s := dvdShow(3)
				s.Root.Title = long
				r.lib.Put(s)
				r.start(t)
				advance(30 * time.Second)
				j.mu.Lock()
				j.fail["3"] = true
				j.mu.Unlock()
				r.lib.Put(s)
				advance(daily.Change)
				check := func(when string) {
					t.Helper()
					a, ok := r.alert(sourceAlert)
					if !ok || a.Cause != tc.cause {
						t.Fatalf("%s the alert is %+v, %v; want cause %q", when, a, ok, tc.cause)
					}
					if !strings.HasPrefix(a.Series, "Show Three é") || strings.ContainsAny(a.Series, "\r\n") || len(a.Series) > 512 || !strings.HasSuffix(a.Series, "…") || !utf8.ValidString(a.Series) {
						t.Errorf("%s the series fact is %q (%d bytes); want the title on one line, cut to 512 bytes ending in …", when, a.Series, len(a.Series))
					}
				}
				check("live")
				restartUnprobed(t, r)
				check("before any read")
			})
		})
	}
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
		if want := (condView{Cause: status.CauseFailed, Others: 1}); !ok || a != want {
			t.Errorf("with the preserved root's read failing the alert is %+v, %v; want %+v", a, ok, want)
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
		if a, ok := r.alert(sourceAlert); !ok || a != conflictOnly {
			t.Fatalf("alert %+v, %v; want %+v", a, ok, conflictOnly)
		}
		r.ad.Fail("Probe", unreachable("down"))
		advance(daily.Change)
		want := condView{Cause: status.CauseFailed, Others: 1}
		if a, ok := r.alert(sourceAlert); !ok || a != want {
			t.Errorf("with the source down the alert is %+v, %v; want %+v", a, ok, want)
		}
		r.ad.Fail("Probe", nil)
		advance(time.Minute)
		if a, ok := r.alert(sourceAlert); !ok || a != conflictOnly {
			t.Errorf("once the source answers the alert is %+v, %v; want the conflict alone %+v", a, ok, conflictOnly)
		}
		r.lib.Put(showRoot(2))
		advance(daily.Change)
		if a, ok := r.alert(sourceAlert); ok {
			t.Errorf("a read ending the conflict kept %+v", a)
		}
	})
}
