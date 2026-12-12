package scan_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/arr/arrtest"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
	"github.com/cplieger/subflux/internal/scan"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

const (
	sourceAlert  = status.CodeSource
	overlapAlert = status.CodeSourceOverlap
)

func TestHungSourceRaisesAlert(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, movieCaps, daily, 1)
		r.ad.setProbe(func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		})
		advance(daily.Change)
		advance(10 * time.Second)
		a, ok := r.alert(sourceAlert)
		if !ok || a.Cause != status.CauseFailed {
			t.Fatalf("after a probe that never answered the alert is %+v, %v; want raised as unreachable", a, ok)
		}
		r.ad.setProbe(nil)
		advance(time.Minute)
		if a, ok := r.alert(sourceAlert); ok {
			t.Errorf("a tick whose probe answered kept %+v", a)
		}
	})
}

func TestWholePassFailureKeepsAlertBetweenAttempts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, movieCaps, daily, 1)
		r.ad.Fail("Items", unreachable("down"))
		if _, err := r.scanner.Start(t.Context(), scan.Request{Owner: 1, Source: src}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		for range 6 {
			if _, ok := r.alert(sourceAlert); !ok {
				t.Fatalf("at %v between attempts the alert cleared", time.Now())
			}
			advance(daily.Change)
		}
		r.ad.Fail("Items", nil)
		advance(4 * time.Minute)
		if a, ok := r.alert(sourceAlert); ok {
			t.Errorf("a complete whole pass kept %+v", a)
		}
	})
}

func TestCancelledPassRaisesNoSourceAlert(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, movieCaps, daily, 1)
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
		if a, ok := r.alert(sourceAlert); ok {
			t.Errorf("a cancelled pass raised %+v", a)
		}
	})
}

func TestStorageFaultRaisesNoSourceAlert(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, movieCaps, daily, 2)
		r.db.fault(nil, errors.New("bolt: commit failed"))
		r.put(1, 2)
		advance(daily.Change)
		if a, ok := r.alert(sourceAlert); ok {
			t.Errorf("a batch failed by a commit fault raised %+v", a)
		}
		r.db.fault(nil, nil)
		r.ad.Fail("Probe", unreachable("down"))
		advance(daily.Change)
		if _, ok := r.alert(sourceAlert); !ok {
			t.Fatal("a failed probe raised nothing")
		}
		r.ad.Fail("Probe", nil)
		r.db.fault(nil, errors.New("bolt: commit failed"))
		r.put(1, 1)
		advance(daily.Change)
		if _, ok := r.alert(sourceAlert); !ok {
			t.Error("a tick ending on a commit fault cleared the alert")
		}
		r.db.fault(nil, nil)
		advance(daily.Change)
		if a, ok := r.alert(sourceAlert); ok {
			t.Errorf("a clean tick kept %+v", a)
		}
	})
}

func TestExcludedTagsWithoutTagsReadsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, movieCaps, daily, excluding("kids"))
		r.put(1, 2)
		r.start(t)
		advance(30 * time.Second)
		if got := r.listed(t); len(got) != 0 {
			t.Errorf("a source that cannot apply its exclude list listed %v, want nothing", got)
		}
		a, ok := r.alert(sourceAlert)
		if want := status.CauseUnserved; !ok || a.Cause != want {
			t.Errorf("alert %+v %v, want raised with %q", a, ok, want)
		}
	})
}

func TestLostFoldersRaisesSourceAlert(t *testing.T) {
	bare := mediasource.Capabilities{Kinds: movieCaps.Kinds}
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, bare, daily)
		r.put(1, 2)
		r.start(t)
		advance(30 * time.Second)
		if got := r.listed(t); len(got) != 2 {
			t.Errorf("listed %v, want both films: a source listing no folders is still read", got)
		}
		a, ok := r.alert(sourceAlert)
		if want := status.CauseUnserved; !ok || a.Cause != want {
			t.Errorf("alert %+v %v, want raised with %q", a, ok, want)
		}
	})
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, bare, daily, mappedTo("/media/movies"))
		r.put(1, 1)
		r.start(t)
		advance(30 * time.Second)
		if a, ok := r.alert(sourceAlert); ok {
			t.Errorf("alert %+v on a mapped source, want none", a)
		}
	})
}

func TestExpiredRaisesNoSourceAlert(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, movieCaps, daily, 1)
		r.ad.Fail("Changes", &mediasource.SourceError{Cause: mediasource.Expired, Err: errors.New("history pruned")})
		advance(daily.Change)
		if a, ok := r.alert(sourceAlert); ok {
			t.Errorf("an expired cursor raised %+v", a)
		}
		r.ad.Fail("Changes", nil)
		r.ad.took("Items")
		advance(daily.Change)
		if n := len(r.ad.took("Items")); n != 1 {
			t.Errorf("%d whole passes followed the expired cursor, want 1", n)
		}
	})
}

func TestRetrySetKeepsAlert(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, movieCaps, daily, 2)
		r.ad.FailRoot(movieRef(1), unreachable("episode read failed"))
		r.put(1, 1)
		advance(daily.Change)
		advance(daily.Change)
		a, ok := r.alert(sourceAlert)
		if !ok || a.Cause != status.CauseFailed {
			t.Fatalf("with a root in the retry set the alert is %+v, %v; want it raised as failed", a, ok)
		}
		r.ad.FailRoot(movieRef(1), nil)
		advance(daily.Change)
		if a, ok := r.alert(sourceAlert); ok {
			t.Errorf("the root's completed retry kept %+v", a)
		}
	})
}

func TestConditionCause(t *testing.T) {
	for _, tc := range []struct {
		cause mediasource.Cause
		words string
	}{
		{mediasource.Unauthorized, status.CauseCredentials},
		{mediasource.Unreachable, status.CauseFailed},
		{mediasource.NotFound, status.CauseFailed},
		{mediasource.Protocol, status.CauseFailed},
	} {
		t.Run(tc.cause.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := booted(t, movieCaps, daily, 1)
				se := arrtest.Status(401, "Unauthorized")
				se.Cause = tc.cause
				r.ad.Fail("Probe", se)
				advance(daily.Change)
				if a, ok := r.alert(sourceAlert); !ok || a.Cause != tc.words {
					t.Errorf("alert %+v, %v; want cause %q", a, ok, tc.words)
				}
			})
		})
	}
	t.Run("a path under a mapping's to", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			mapped := func(c *rigConfig) { c.cfg.PathMappings = []mediasource.PathMapping{{From: "/arr", To: "/movies"}} }
			r := booted(t, movieCaps, daily, 0, mapped)
			r.put(1, 1)
			advance(daily.Change)
			if a, ok := r.alert(sourceAlert); !ok || a.Cause != status.CauseFailed {
				t.Errorf("alert %+v, %v; want cause %q", a, ok, status.CauseFailed)
			}
		})
	})
	for _, reason := range []string{"TVDB's episode list did not answer", "2 episodes are listed otherwise"} {
		t.Run(reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				j := &failJoin{fail: map[mediasource.NativeID]bool{"1": true}, reason: reason}
				caps := mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Episode: {Changes: true, Orders: true}}, Folders: true}
				r := booted(t, caps, daily, 0, joinedBy(j))
				r.lib.Put(dvdShow(1))
				advance(daily.Change)
				if a, ok := r.alert(sourceAlert); !ok || a.Cause != status.CausePreserved {
					t.Errorf("alert %+v, %v; want cause %q", a, ok, status.CausePreserved)
				}
			})
		})
	}
}

func TestFinishPassFaultKeepsOverlapAlert(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, movieCaps, daily)
		r.observeOther(t, movieRoot(1))
		r.put(1, 1)
		r.start(t)
		advance(30 * time.Second)
		a, ok := r.alert(overlapAlert)
		if want := (condView{Owner: "other", Owners: 1}); !ok || a != want {
			t.Fatalf("overlap alert %+v, %v; want %+v", a, ok, want)
		}
		r.db.failFinish(errors.New("bolt: commit failed"))
		r.put(1, 1)
		advance(daily.Change)
		if _, ok := r.alert(overlapAlert); !ok {
			t.Error("a FinishPass fault cleared the overlap alert")
		}
	})
}

func TestOverlapAlertSurvivesCleanBatchElsewhere(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, movieCaps, daily)
		r.observeOther(t, movieRoot(1))
		r.put(1, 2)
		r.start(t)
		advance(30 * time.Second)
		if _, ok := r.alert(overlapAlert); !ok {
			t.Fatal("no overlap alert after the boot pass")
		}
		r.put(2, 2)
		advance(daily.Change)
		if _, ok := r.alert(overlapAlert); !ok {
			t.Error("a clean batch on movie 2 cleared the overlap on movie 1")
		}
	})
}

func TestOverlapClearsOnOwnerRemoval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, movieCaps, daily)
		r.observeOther(t, movieRoot(1))
		r.put(1, 1)
		r.start(t)
		advance(30 * time.Second)
		if _, ok := r.alert(overlapAlert); !ok {
			t.Fatal("no overlap alert after the boot pass")
		}
		if err := r.db.Activate(t.Context(), statedb.Activation{Sources: []media.SourceID{src}, Languages: r.policy}); err != nil {
			t.Fatal(err)
		}
		r.put(1, 1)
		advance(daily.Change)
		if a, ok := r.alert(overlapAlert); ok {
			t.Errorf("with the owner removed the overlap alert is %+v", a)
		}
	})
}

func TestRemovedSourceRaisesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, movieCaps, daily, 1)
		if err := r.db.Activate(t.Context(), statedb.Activation{Sources: []media.SourceID{other}, Languages: r.policy}); err != nil {
			t.Fatal(err)
		}
		r.put(1, 1)
		advance(daily.Change)
		if ch := r.ad.took("Changes"); len(ch) != 1 {
			t.Fatalf("%d change checks ran after the removal, want the batch's one", len(ch))
		}
		if snap, _ := r.jobs.Snapshot(); len(snap.Conditions) != 0 {
			t.Errorf("a pass ended by the removal raised %+v", snap.Conditions)
		}
	})
}

// A first probe that fails is the source's health: its class raises
// source:<id> while a manual scan waits queued, and the first good probe
// runs that scan and clears the alert.
func TestFailedFirstProbeRaisesAlert(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, movieCaps, daily)
		r.put(1, 1)
		r.ad.Fail("Probe", &mediasource.SourceError{Cause: mediasource.Unauthorized, Err: errors.New("bad key")})
		r.over(setOf(t, map[media.SourceID]*adapter{src: r.ad}))
		r.start(t)
		j, err := r.scanner.Start(t.Context(), scan.Request{Owner: 1, Source: src})
		if err != nil {
			t.Fatal(err)
		}
		advance(time.Minute)
		if a, ok := r.alert(sourceAlert); !ok || a.Cause != status.CauseCredentials {
			t.Errorf("alert %+v %v after a refused first probe, want the refused key", a, ok)
		}
		if got := r.job(t, j.ID); got.State != status.Queued {
			t.Errorf("the manual scan is %v, want queued until the source answers", got.State)
		}
		r.ad.Fail("Probe", nil)
		advance(time.Minute)
		if got := r.job(t, j.ID); got.State != status.Done || got.Outcome != status.Succeeded {
			t.Errorf("the manual scan after recovery: %v %v, want succeeded", got.State, got.Outcome)
		}
		if a, ok := r.alert(sourceAlert); ok {
			t.Errorf("alert %+v after the source answered, want cleared", a)
		}
	})
}

// TestPrivateDiagnosticReachesNoPublicText pins that an adapter's own
// sentence naming an application and an API route stays in the log: the
// alert and the failed job show the cause and Op alone.
func TestPrivateDiagnosticReachesNoPublicText(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l logs
		r := booted(t, movieCaps, daily, 1, loggedTo(&l))
		r.ad.Fail("Items", &mediasource.SourceError{Op: "Items", Cause: mediasource.Unreachable, Err: errtext.New("Sonarr GET /api/v3/series timed out")})
		j, err := r.scanner.Start(t.Context(), scan.Request{Owner: 1, Source: src})
		if err != nil {
			t.Fatal(err)
		}
		advance(daily.Change)
		if a, ok := r.alert(sourceAlert); !ok || a.Cause != status.CauseFailed {
			t.Errorf("alert %+v, %v; want cause %q", a, ok, status.CauseFailed)
		}
		if got := r.job(t, j.ID); got.Outcome != status.Failed || got.Cause.String() != "src cannot be reached" {
			t.Errorf("the pass ended %v with cause %q, want Failed with the cause and Op alone", got.Outcome, got.Cause)
		}
		r.stop()
		if !strings.Contains(l.String(), "/api/v3/series") {
			t.Errorf("logs %q, want the diagnostic kept for the log", l.String())
		}
	})
}

func TestSourceAlertHoldsNoServerText(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l logs
		r := booted(t, movieCaps, daily, 1, loggedTo(&l))
		se := arrtest.Status(500, "MARKER")
		se.Op = "Items"
		r.ad.Fail("Items", se)
		if _, err := r.scanner.Start(t.Context(), scan.Request{Owner: 1, Source: src}); err != nil {
			t.Fatal(err)
		}
		advance(daily.Change)
		if a, ok := r.alert(sourceAlert); !ok || a.Cause != status.CauseFailed {
			t.Errorf("alert %+v, %v; want cause %q", a, ok, status.CauseFailed)
		}
		r.stop()
		if got := l.String(); strings.Contains(got, "MARKER") || !strings.Contains(got, "HTTP 500") {
			t.Errorf("logs %q, want the failed pass naming HTTP 500 and no server text", got)
		}
	})
}

// TestSourceFailuresNameNoTitleOrPath pins that an aliased media path, an
// unreadable aired order and an id conflict name the mapping's position,
// the order or the id: no title, file name, folder or root id reaches the
// alert, a job or a log.
func TestSourceFailuresNameNoTitleOrPath(t *testing.T) {
	const title, dir, base = "MARKERtitle", "MARKERdir", "MARKERbase"
	check := func(t *testing.T, r *rig, l *logs, want string) {
		t.Helper()
		if a, ok := r.alert(sourceAlert); !ok || a.Cause != want {
			t.Errorf("alert %+v, %v; want cause %q", a, ok, want)
		}
		snap, _ := r.jobs.Snapshot()
		r.stop()
		for what, got := range map[string]string{"jobs": fmt.Sprint(snap.Jobs), "logs": l.String()} {
			for _, m := range []string{title, dir, base} {
				if strings.Contains(got, m) {
					t.Errorf("%s %q hold %s", what, got, m)
				}
			}
		}
	}
	t.Run("an aliased path", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l logs
			mapped := func(c *rigConfig) { c.cfg.PathMappings = []mediasource.PathMapping{{From: "/arr", To: "/movies"}} }
			r := booted(t, movieCaps, daily, 0, mapped, loggedTo(&l))
			m := movieRoot(1)
			m.Root.Title, m.Items[0].VideoPath = title, "/movies/"+dir+"/"+base+".mkv"
			r.lib.Put(m)
			advance(daily.Change)
			check(t, r, &l, status.CauseFailed)
		})
	})
	t.Run("an unreadable aired order", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l logs
			j := &failJoin{fail: map[mediasource.NativeID]bool{"1": true}}
			caps := mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Episode: {Changes: true, Orders: true}}, Folders: true}
			r := booted(t, caps, daily, 0, joinedBy(j), loggedTo(&l))
			s := dvdShow(1)
			s.Root.Title, s.Items[0].VideoPath = title, "/tv/"+dir+"/"+base+".mkv"
			r.lib.Put(s)
			advance(daily.Change)
			check(t, r, &l, status.CausePreserved)
		})
	})
	t.Run("an id conflict", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var l logs
			r := booted(t, showCaps, daily, 0, loggedTo(&l))
			for _, s := range []sourcetest.LibRoot{showRoot(1), claiming(2)} {
				s.Root.Title, s.Items[0].VideoPath = title, "/tv/"+dir+string(s.Root.Native.ID)+"/"+base+".mkv"
				r.lib.Put(s)
			}
			advance(daily.Change)
			check(t, r, &l, status.CauseConflict)
		})
	})
}

// TestExcludedSeriesEndsItsPreservedState: a preserved series whose every
// episode is then tagged excluded, its order still unreadable, raises no
// source alert once read and is not retried, and the store keeps its
// episodes, excluded; one with an episode left untagged stays preserved.
func TestExcludedSeriesEndsItsPreservedState(t *testing.T) {
	for _, tc := range []struct {
		name   string
		tagged int
		held   bool
	}{
		{"every episode", 2, false},
		{"one of two episodes", 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				j := &failJoin{fail: map[mediasource.NativeID]bool{}}
				caps := mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Episode: {Changes: true, Orders: true}}, Folders: true, Tags: true}
				r := newRig(t, caps, daily, joinedBy(j), excluding("no-subflux"))
				r.lib.SetTags(map[mediasource.TagRef]string{"7": "no-subflux"})
				r.start(t)
				advance(30 * time.Second)
				s := dvdShow(1)
				second := s.Items[0]
				second.Native, second.VideoPath, second.SeriesNumbering.Episode = "1002", "/tv/1/S01E02.mkv", 2
				s.Items = append(s.Items, second)
				r.lib.Put(s)
				advance(daily.Change)
				j.mu.Lock()
				j.fail["1"] = true
				j.mu.Unlock()
				r.lib.Put(s)
				advance(daily.Change)
				if a, ok := r.alert(sourceAlert); !ok || a.Cause != status.CausePreserved {
					t.Fatalf("alert %+v, %v; want the series preserved", a, ok)
				}
				for i := range tc.tagged {
					s.Items[i].Tags = []mediasource.TagRef{"7"}
				}
				r.lib.Put(s)
				advance(time.Minute) // the series' first retry reads it
				if a, ok := r.alert(sourceAlert); ok != tc.held {
					t.Errorf("alert %+v, %v; want raised %v", a, ok, tc.held)
				}
				r.ad.took("Root")
				advance(10 * time.Minute)
				if got := reads(r.ad.took("Root"), s.Root.Native); (len(got) > 0) != tc.held {
					t.Errorf("the series was read again at %v; want retried %v", got, tc.held)
				}
				rows, _, err := r.db.Roots(t.Context(), "", 10)
				if err != nil || len(rows) != 1 {
					t.Fatalf("Roots = %d rows, %v; want the series", len(rows), err)
				}
				items, _, err := r.db.Items(t.Context(), rows[0].Key, "", 10)
				if err != nil || len(items) != 2 {
					t.Fatalf("Items = %d, %v; want both episodes kept", len(items), err)
				}
				for i, it := range items {
					key, want := fmt.Sprintf("tvdb-70001-s01e%02d", i+1), i < tc.tagged
					if it.Item.Excluded != want || it.Key.String() != key {
						t.Errorf("episode %d stored excluded %v under %s, want excluded %v under %s", i+1, it.Item.Excluded, it.Key, want, key)
					}
				}
			})
		})
	}
}

// TestExcludedSeriesListsNewEpisodesAtWholePass: an episode added to a
// wholly excluded series while its order cannot be read is not stored by
// the change that names it, and the next whole pass, the order read again,
// stores it excluded.
func TestExcludedSeriesListsNewEpisodesAtWholePass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := &failJoin{fail: map[mediasource.NativeID]bool{}}
		caps := mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Episode: {Changes: true, Orders: true}}, Folders: true, Tags: true}
		r := newRig(t, caps, daily, joinedBy(j), excluding("no-subflux"))
		r.lib.SetTags(map[mediasource.TagRef]string{"7": "no-subflux"})
		r.start(t)
		advance(30 * time.Second)
		s := dvdShow(1)
		s.Items[0].Tags = []mediasource.TagRef{"7"}
		r.lib.Put(s)
		advance(daily.Change)
		j.mu.Lock()
		j.fail["1"] = true
		j.mu.Unlock()
		second := s.Items[0]
		second.Native, second.VideoPath, second.SeriesNumbering.Episode = "1002", "/tv/1/S01E02.mkv", 2
		s.Items = append(s.Items, second)
		r.lib.Put(s)
		advance(daily.Change)
		episodes := func() int {
			t.Helper()
			rows, _, err := r.db.Roots(t.Context(), "", 10)
			if err != nil || len(rows) != 1 {
				t.Fatalf("Roots = %d rows, %v; want the series", len(rows), err)
			}
			items, _, err := r.db.Items(t.Context(), rows[0].Key, "", 10)
			if err != nil {
				t.Fatalf("Items: %v", err)
			}
			for _, it := range items {
				if !it.Item.Excluded {
					t.Errorf("episode %s stored included, want excluded", it.Key)
				}
			}
			return len(items)
		}
		if a, ok := r.alert(sourceAlert); ok {
			t.Errorf("alert %+v; want none for a wholly excluded series", a)
		}
		if n := episodes(); n != 1 {
			t.Fatalf("%d episodes stored while the order cannot be read, want the first alone", n)
		}
		j.mu.Lock()
		j.fail["1"] = false
		j.mu.Unlock()
		advance(daily.Whole)
		if n := episodes(); n != 2 {
			t.Errorf("%d episodes stored after the whole pass, want 2", n)
		}
	})
}
