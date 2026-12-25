package mediasource_test

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
)

func TestBeforeFirstGoodProbeCallsAnswerItsClass(t *testing.T) {
	for _, c := range []mediasource.Cause{mediasource.Unauthorized, mediasource.NotFound, mediasource.Protocol, mediasource.Unreachable, mediasource.Expired} {
		t.Run(c.String(), func(t *testing.T) {
			s := &script{caps: allCaps, probe: func(context.Context) error {
				return &mediasource.SourceError{Cause: c, Err: errors.New("refused")}
			}}
			set, _ := oneSet(t, s, mediasource.Config{})
			want := c
			if c == mediasource.Expired {
				want = mediasource.Unreachable
			}
			_, _, _, err := set.Root(t.Context(), "src", series("1"))
			if got := causeOf(t, err); got != want {
				t.Errorf("Root before a good probe: %v, want %v", got, want)
			}
			err = set.Watch(t.Context(), "src", func() {}, func(mediasource.Hint) {})
			if got := causeOf(t, err); got != want {
				t.Errorf("Watch before a good probe: %v, want %v", got, want)
			}
			snap, err := set.Snapshot("src")
			if err != nil || snap.Probed || snap.Err == nil {
				t.Errorf("Snapshot = %+v %v, want unprobed with the probe's error", snap, err)
			}
			if n := s.calls.Load(); n != 0 {
				t.Errorf("adapter called %d times before a good probe, want none", n)
			}
		})
	}
}

func TestSnapshotOfUnknownSource(t *testing.T) {
	set, _ := oneSet(t, &script{caps: allCaps}, mediasource.Config{})
	if _, err := set.Snapshot("other"); causeOf(t, err) != mediasource.UnknownSource {
		t.Errorf("Snapshot of an unknown id = %v, want unknown_source", err)
	}
}

func TestFirstProbeRetriesOnBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var at []time.Duration
		start := time.Now()
		s := &script{caps: allCaps, probe: func(context.Context) error {
			mu.Lock()
			defer mu.Unlock()
			at = append(at, time.Since(start))
			if len(at) < 5 {
				return &mediasource.SourceError{Cause: mediasource.Unreachable}
			}
			return nil
		}}
		set, _ := oneSet(t, s, mediasource.Config{})
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		want := []time.Duration{0, 30 * time.Second, 90 * time.Second, 210 * time.Second, 450 * time.Second}
		mu.Lock()
		got := append([]time.Duration(nil), at...)
		mu.Unlock()
		if len(got) != len(want) {
			t.Fatalf("probes at %v, want %v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("probe %d at %v, want %v", i, got[i], want[i])
			}
		}
		snap, _ := set.Snapshot("src")
		if !snap.Probed || !snap.ProbedAt.Equal(start.Add(450*time.Second)) || snap.Generation != 5 {
			t.Errorf("snapshot %+v, want probed at 450s, generation 5", snap)
		}
	})
}

func TestReprobeTriggers(t *testing.T) {
	t.Run("the first success after an outage", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var probes atomic.Int64
			var down atomic.Bool
			s := &script{caps: allCaps, probe: func(context.Context) error { probes.Add(1); return nil }}
			s.root = func(context.Context, mediasource.NativeRef) (mediasource.Root, []mediasource.Item, bool, error) {
				if down.Load() {
					return mediasource.Root{}, nil, false, &mediasource.SourceError{Cause: mediasource.Unreachable}
				}
				return mediasource.Root{}, nil, false, nil
			}
			set, _ := oneSet(t, s, mediasource.Config{})
			synctest.Wait()
			down.Store(true)
			_, _, _, _ = set.Root(t.Context(), "src", series("1"))
			synctest.Wait()
			if n := probes.Load(); n != 1 {
				t.Fatalf("%d probes after a failed call, want only the first", n)
			}
			down.Store(false)
			_, _, _, _ = set.Root(t.Context(), "src", series("1"))
			_, _, _, _ = set.Root(t.Context(), "src", series("1"))
			synctest.Wait()
			if n := probes.Load(); n != 2 {
				t.Errorf("%d probes after recovery, want one re-probe", n)
			}
		})
	})
	t.Run("an unsupported answer for a declared capability", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var probes atomic.Int64
			s := &script{caps: allCaps, probe: func(context.Context) error { probes.Add(1); return nil }}
			s.rescan = func(context.Context, mediasource.NativeRef) error {
				return &mediasource.SourceError{Cause: mediasource.Unsupported}
			}
			set, _ := oneSet(t, s, mediasource.Config{})
			_ = set.Rescan(t.Context(), "src", series("1"))
			synctest.Wait()
			if n := probes.Load(); n != 2 {
				t.Errorf("%d probes after a capability mismatch, want 2", n)
			}
		})
	})
	t.Run("a series in another order from a source probed with none", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var probes atomic.Int64
			noOrders := mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Episode: allKind, media.Movie: allKind}}
			s := &script{answer: func(context.Context) (mediasource.Probe, error) {
				if probes.Add(1) == 1 {
					return mediasource.Probe{Capabilities: noOrders}, nil
				}
				return mediasource.Probe{Capabilities: allCaps}, nil
			}}
			var l lib
			for _, id := range []string{"A", "B"} {
				l = append(l, struct {
					root  mediasource.Root
					items []mediasource.Item
				}{mediasource.Root{Native: series(id), Scheme: media.TVDB, External: media.ExternalIDs{TVDB: 7}, Order: dvd}, []mediasource.Item{episode(id, 1, 1)}})
			}
			s.items = l.walk
			set, _ := oneSet(t, s, mediasource.Config{})
			var w walkLog
			if err := set.Items(t.Context(), "src", allKinds, w.yield, w.reports()); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			if n := probes.Load(); joined(w.unread) != "A,B" || n != 2 {
				t.Fatalf("unread %s after %d probes, want A,B refused and one re-probe", joined(w.unread), n)
			}
			var again walkLog
			if err := set.Items(t.Context(), "src", allKinds, again.yield, again.reports()); err != nil || joined(again.yielded) != "A,B" {
				t.Errorf("walk after the re-probe yielded %s (%v), want A,B", joined(again.yielded), err)
			}
		})
	})
	t.Run("a probe older than an hour", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var probes atomic.Int64
			s := &script{caps: allCaps, probe: func(context.Context) error { probes.Add(1); return nil }}
			set, _ := oneSet(t, s, mediasource.Config{})
			_, _, _, _ = set.Root(t.Context(), "src", series("1"))
			time.Sleep(59 * time.Minute)
			_, _, _, _ = set.Root(t.Context(), "src", series("1"))
			synctest.Wait()
			if n := probes.Load(); n != 1 {
				t.Fatalf("%d probes before an hour, want 1", n)
			}
			time.Sleep(time.Minute)
			_, _, _, _ = set.Root(t.Context(), "src", series("1"))
			synctest.Wait()
			if n := probes.Load(); n != 2 {
				t.Errorf("%d probes after an hour, want 2", n)
			}
		})
	})
}

func TestLastGoodProbeKeptThroughOutage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var down atomic.Bool
		s := &script{caps: allCaps, probe: func(context.Context) error {
			if down.Load() {
				return &mediasource.SourceError{Cause: mediasource.Unreachable}
			}
			return nil
		}}
		set, _ := oneSet(t, s, mediasource.Config{})
		synctest.Wait()
		down.Store(true)
		snap, err := set.Probe(t.Context(), "src")
		if causeOf(t, err) != mediasource.Unreachable || !snap.Probed || !snap.Probe.Capabilities.Serves(media.Movie) || snap.Err == nil {
			t.Errorf("snapshot through an outage = %+v, want the last good probe and the error", snap)
		}
	})
}

func TestOverlappingProbesPublishTheLaterStarted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gates := []chan struct{}{make(chan struct{}), make(chan struct{})}
		var n atomic.Int64
		s := &script{answer: func(context.Context) (mediasource.Probe, error) {
			i := n.Add(1) - 1
			if i == 0 {
				return mediasource.Probe{Capabilities: allCaps}, nil
			}
			<-gates[i-1]
			return mediasource.Probe{Version: []string{"early", "late"}[i-1], Capabilities: allCaps}, nil
		}}
		set, _ := oneSet(t, s, mediasource.Config{})
		synctest.Wait()
		var wg sync.WaitGroup
		wg.Go(func() { _, _ = set.Probe(t.Context(), "src") })
		synctest.Wait()
		wg.Go(func() { _, _ = set.Probe(t.Context(), "src") })
		synctest.Wait()
		close(gates[1])
		synctest.Wait()
		close(gates[0])
		wg.Wait()
		snap, _ := set.Snapshot("src")
		if snap.Probe.Version != "late" {
			t.Errorf("version %q, want the later-started probe's", snap.Probe.Version)
		}
	})
}

func TestAnswerAfterCloseDiscarded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		s := &script{answer: func(context.Context) (mediasource.Probe, error) {
			<-gate
			return mediasource.Probe{Capabilities: allCaps}, nil
		}}
		set, _ := oneSet(t, s, mediasource.Config{})
		synctest.Wait()
		closed := make(chan struct{})
		go func() { set.Close(); close(closed) }()
		synctest.Wait()
		close(gate)
		<-closed
		if snap, _ := set.Snapshot("src"); snap.Probed || snap.Generation != 0 {
			t.Errorf("snapshot %+v after a late answer to a closed Set, want none published", snap)
		}
	})
}

func TestEverySubscriberWakes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var rescan atomic.Bool
		s := &script{answer: func(context.Context) (mediasource.Probe, error) {
			caps := allCaps
			caps.Kinds = map[media.Kind]mediasource.KindCapabilities{media.Episode: {Rescan: rescan.Load()}}
			return mediasource.Probe{Capabilities: caps}, nil
		}}
		set, _ := oneSet(t, s, mediasource.Config{})
		var chans []<-chan media.SourceID
		for range 3 {
			ch, cancel := set.Subscribe()
			t.Cleanup(cancel)
			chans = append(chans, ch)
		}
		synctest.Wait()
		// The first probe may publish before or after the subscriptions, so
		// its wake is drained, not asserted.
		for _, ch := range chans {
			select {
			case <-ch:
			default:
			}
		}
		rescan.Store(true)
		if _, err := set.Probe(t.Context(), "src"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		for i, ch := range chans {
			select {
			case <-ch:
			default:
				t.Errorf("subscriber %d did not wake on the capability change", i)
			}
		}
	})
}

func TestSubscribeBeforeReadMissesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		s := &script{answer: func(context.Context) (mediasource.Probe, error) {
			<-gate
			return mediasource.Probe{Capabilities: allCaps}, nil
		}}
		set, _ := oneSet(t, s, mediasource.Config{})
		ch, cancel := set.Subscribe()
		defer cancel()
		if snap, _ := set.Snapshot("src"); snap.Probed {
			t.Fatal("probed before the gate opened")
		}
		close(gate)
		synctest.Wait()
		select {
		case <-ch:
		default:
			t.Fatal("a change published between Subscribe and the first read was missed")
		}
		if snap, _ := set.Snapshot("src"); !snap.Probed {
			t.Error("the snapshot read after the wake is not probed")
		}
	})
}

func TestSubscriberNeverBlocksTheSet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var version atomic.Int64
		set, _ := oneSet(t, &script{answer: func(context.Context) (mediasource.Probe, error) {
			return mediasource.Probe{Version: strconv.FormatInt(version.Add(1), 10), Capabilities: allCaps}, nil
		}}, mediasource.Config{})
		synctest.Wait()
		ch, cancel := set.Subscribe()
		defer cancel()
		before, _ := set.Snapshot("src")
		for range 10 {
			if _, err := set.Probe(t.Context(), "src"); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
		}
		after, _ := set.Snapshot("src")
		if changes := after.Generation - before.Generation; changes != 10 {
			t.Fatalf("%d changes from 10 distinct probes, want 10", changes)
		}
		n := 0
		for {
			synctest.Wait()
			select {
			case <-ch:
				n++
				continue
			default:
			}
			break
		}
		if n < 1 || n > 2 {
			t.Errorf("%d wakes from 10 unread changes, want them coalesced to at most 2", n)
		}
	})
}

func TestLabelNamesIDAndDisplay(t *testing.T) {
	k := scriptKind("script", &script{caps: allCaps})
	k.Display = "Script"
	set, err := mediasource.NewSet([]mediasource.AdapterKind{k}, []mediasource.Config{{ID: "tv-4k", Type: "script"}}, mediasource.Deps{}, sourcetest.TVDBPlaces())
	if err != nil {
		t.Fatal(err)
	}
	defer set.Close()
	if got := set.Label("tv-4k").String(); got != "tv-4k, Script" {
		t.Errorf("Label = %q, want tv-4k, Script", got)
	}
	if got := set.Label("other").String(); got != "other" {
		t.Errorf("Label of an unknown id = %q, want the id alone", got)
	}
}

func TestProbeRefusesOrdersOnMovies(t *testing.T) {
	s := &script{answer: func(context.Context) (mediasource.Probe, error) {
		return mediasource.Probe{Capabilities: mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Movie: {Orders: true}}}}, nil
	}}
	set, _ := oneSet(t, s, mediasource.Config{})
	snap, err := set.Probe(t.Context(), "src")
	if causeOf(t, err) != mediasource.Protocol || snap.Probed {
		t.Errorf("Probe declaring orders on movies = %+v %v, want protocol and unprobed", snap, err)
	}
}

// A good first answer that a later-started failed probe outdated leaves the
// source unprobed, so the first probe goes on retrying.
func TestFirstProbeOutlivesAnOutdatedSuccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		var n atomic.Int64
		s := &script{answer: func(context.Context) (mediasource.Probe, error) {
			switch n.Add(1) {
			case 1:
				<-release
			case 2:
				return mediasource.Probe{}, &mediasource.SourceError{Cause: mediasource.Unreachable}
			}
			return mediasource.Probe{Capabilities: allCaps}, nil
		}}
		set, _ := oneSet(t, s, mediasource.Config{})
		synctest.Wait()
		_, _ = set.Probe(t.Context(), "src")
		close(release)
		synctest.Wait()
		if snap, _ := set.Snapshot("src"); snap.Probed {
			t.Fatalf("snapshot %+v, want unprobed: the later failure was published", snap)
		}
		time.Sleep(30 * time.Second)
		synctest.Wait()
		if snap, _ := set.Snapshot("src"); !snap.Probed || n.Load() != 3 {
			t.Errorf("after the retry wait: snapshot %+v after %d probes, want probed by a third", snap, n.Load())
		}
	})
}

// A source down past probeMaxAge is renewed on a doubling wait, not at
// every call, and readers expiring together start one probe.
func TestAgeRenewalBacksOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var probes atomic.Int64
		var down atomic.Bool
		hold := make(chan struct{})
		s := &script{caps: allCaps, probe: func(context.Context) error {
			if probes.Add(1) == 2 {
				<-hold
			}
			if down.Load() {
				return &mediasource.SourceError{Cause: mediasource.Unreachable}
			}
			return nil
		}}
		s.rescan = func(context.Context, mediasource.NativeRef) error {
			return &mediasource.SourceError{Cause: mediasource.Unreachable}
		}
		set, _ := oneSet(t, s, mediasource.Config{})
		synctest.Wait()
		down.Store(true)
		time.Sleep(time.Hour)
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() { _ = set.Rescan(t.Context(), "src", series("1")) })
		}
		wg.Wait()
		close(hold)
		synctest.Wait()
		if n := probes.Load(); n != 2 {
			t.Fatalf("%d probes after eight expired readers, want one renewal", n)
		}
		calls := func(over time.Duration) {
			for end := time.Now().Add(over); time.Now().Before(end); time.Sleep(10 * time.Second) {
				_ = set.Rescan(t.Context(), "src", series("1"))
			}
			synctest.Wait()
		}
		calls(29 * time.Second)
		if n := probes.Load(); n != 2 {
			t.Errorf("%d probes 29 s into the outage, want no renewal before 30 s", n)
		}
		calls(91 * time.Second)
		if n := probes.Load(); n != 4 {
			t.Errorf("%d probes two minutes into the outage, want renewals at 30 s and 90 s", n)
		}
	})
}

// Every answer the Set reads counts toward the recovery re-probe: a root
// the walk reported unread for an outage, and a tag read that succeeded.
// The walk's own success proves no recovery, since its caller probes after
// an unread root; the next call's success does.
func TestEveryAnswerCountsTowardRecovery(t *testing.T) {
	t.Run("an unread root's outage then the next call's success", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var probes atomic.Int64
			s := &script{caps: allCaps, probe: func(context.Context) error { probes.Add(1); return nil }}
			s.items = func(_ context.Context, yield func(mediasource.Root, []mediasource.Item) error, unread mediasource.Unread) error {
				if err := unread.Root(series("1"), &mediasource.SourceError{Cause: mediasource.Unauthorized}); err != nil {
					return err
				}
				return yield(mediasource.Root{Native: series("2"), Title: "T 2", Unidentified: mediasource.ReasonNoID}, nil)
			}
			set, _ := oneSet(t, s, mediasource.Config{})
			synctest.Wait()
			var w walkLog
			if err := set.Items(t.Context(), "src", allKinds, w.yield, w.reports()); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			if n := probes.Load(); n != 1 {
				t.Errorf("%d probes after a walk with an unauthorized root and a good one, want none past the first", n)
			}
			if _, _, _, err := set.Root(t.Context(), "src", series("2")); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			if n := probes.Load(); n != 2 {
				t.Errorf("%d probes after the next call's success, want one renewal", n)
			}
		})
	})
	t.Run("a good tag read after an outage", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var probes atomic.Int64
			s := &script{caps: allCaps, probe: func(context.Context) error { probes.Add(1); return nil }}
			s.rescan = func(context.Context, mediasource.NativeRef) error {
				return &mediasource.SourceError{Cause: mediasource.Unreachable}
			}
			s.tags = func(context.Context) (map[mediasource.TagRef]string, error) { return nil, nil }
			s.root = func(context.Context, mediasource.NativeRef) (mediasource.Root, []mediasource.Item, bool, error) {
				return mediasource.Root{}, nil, false, &mediasource.SourceError{Cause: mediasource.Unreachable}
			}
			set, _ := oneSet(t, s, mediasource.Config{})
			synctest.Wait()
			_ = set.Rescan(t.Context(), "src", series("1"))
			_, _, _, _ = set.Root(t.Context(), "src", series("1"))
			synctest.Wait()
			if n := probes.Load(); n != 2 {
				t.Errorf("%d probes after a good tag read ended an outage, want one renewal", n)
			}
		})
	})
}

func TestRenewProbesEverySource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var probes atomic.Int64
		s := &script{caps: allCaps, probe: func(context.Context) error { probes.Add(1); return nil }}
		set, _ := oneSet(t, s, mediasource.Config{})
		synctest.Wait()
		set.Renew()
		synctest.Wait()
		if n := probes.Load(); n != 2 {
			t.Errorf("%d probes after Renew, want the first and one renewal", n)
		}
	})
}
