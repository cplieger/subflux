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

var (
	sourceAlert  = status.SourceAlert(string(src))
	overlapAlert = status.SourceOverlapAlert(string(src))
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
		if !ok || !strings.Contains(a.Text, "src cannot be reached") {
			t.Fatalf("after a probe that never answered the alert is %+v, %v; want raised as unreachable", a, ok)
		}
		r.ad.setProbe(nil)
		advance(daily.Change)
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
		if want := "src, Fake no longer lists tags, so the excluded tags cannot be applied"; !ok || a.Text != want {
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
		if want := "src, Fake lists no folders now: add path mappings in its settings"; !ok || a.Text != want {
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
		if !ok || !strings.Contains(a.Text, "episode read failed") {
			t.Fatalf("with a root in the retry set the alert is %+v, %v; want it raised naming the read", a, ok)
		}
		r.ad.FailRoot(movieRef(1), nil)
		advance(daily.Change)
		if a, ok := r.alert(sourceAlert); ok {
			t.Errorf("the root's completed retry kept %+v", a)
		}
	})
}

func TestAlertWords(t *testing.T) {
	for _, tc := range []struct {
		cause mediasource.Cause
		words string
	}{
		{mediasource.Unauthorized, "src refused subflux's credentials; failing request: Probe: HTTP 401"},
		{mediasource.Unreachable, "src cannot be reached; failing request: Probe: HTTP 401"},
		{mediasource.NotFound, "src does not answer at this address (a 404, or a web page): check the address in its settings; failing request: Probe: HTTP 401"},
		{mediasource.Protocol, "src answered something subflux cannot read; failing request: Probe: HTTP 401"},
	} {
		t.Run(tc.cause.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := booted(t, movieCaps, daily, 1)
				se := arrtest.Status(401, "Unauthorized")
				se.Cause = tc.cause
				r.ad.Fail("Probe", se)
				advance(daily.Change)
				if a, ok := r.alert(sourceAlert); !ok || a.Text != tc.words {
					t.Errorf("alert %q, %v; want %q", a.Text, ok, tc.words)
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
			want := "src reports a file under path_mappings[0]'s to, which no from matches, so it would alias a mapped path: map that folder too or remove the overlap"
			if a, ok := r.alert(sourceAlert); !ok || a.Text != want {
				t.Errorf("alert %q, %v; want %q", a.Text, ok, want)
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
				want := "src lists a root in another episode order, and the episode list that places it cannot be read now: " + reason
				if a, ok := r.alert(sourceAlert); !ok || a.Text != want {
					t.Errorf("alert %q, %v; want %q", a.Text, ok, want)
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
		want := "src reports videos or episodes that other already owns; nothing is attached for them. Map the two sources to different folders, or remove one."
		if !ok || a.Text != want {
			t.Fatalf("overlap alert %q, %v; want %q", a.Text, ok, want)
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
		if snap, _ := r.jobs.Snapshot(); len(snap.Alerts) != 0 {
			t.Errorf("a pass ended by the removal raised %+v", snap.Alerts)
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
		if a, ok := r.alert(sourceAlert); !ok || !strings.Contains(a.Text, "refused subflux's credentials") {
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
		a, ok := r.alert(sourceAlert)
		if want := "src cannot be reached; failing request: Items"; !ok || a.Text != want {
			t.Errorf("alert %q, %v; want %q", a.Text, ok, want)
		}
		if got := r.job(t, j.ID); got.Outcome != status.Failed || got.Cause.String() != "src cannot be reached; failing request: Items" {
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
		a, ok := r.alert(sourceAlert)
		if want := "src cannot be reached; failing request: Items: HTTP 500"; !ok || a.Text != want {
			t.Errorf("alert %q, %v; want %q", a.Text, ok, want)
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
		a, ok := r.alert(sourceAlert)
		if !ok || !strings.Contains(a.Text, want) {
			t.Errorf("alert %q, %v; want it naming %q", a.Text, ok, want)
		}
		snap, _ := r.jobs.Snapshot()
		r.stop()
		for what, got := range map[string]string{"alert": a.Text, "jobs": fmt.Sprint(snap.Jobs), "logs": l.String()} {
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
			check(t, r, &l, "path_mappings[0]")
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
			check(t, r, &l, "another episode order")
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
			check(t, r, &l, "under TVDB id 80001")
		})
	})
}
