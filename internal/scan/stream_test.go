package scan_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
	"github.com/cplieger/subflux/internal/scan"
)

// The capabilities of a source that pushes its changes: films polled
// (streamCaps), both kinds polled (bothStreamCaps), or series polled and
// films walked only (mixedCaps).
var (
	streamCaps = mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Movie: {Changes: true}}, Events: true, Folders: true}

	bothStreamCaps = mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{
		media.Episode: {Changes: true}, media.Movie: {Changes: true},
	}, Events: true, Folders: true}

	mixedCaps = mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{
		media.Episode: {Changes: true}, media.Movie: {},
	}, Events: true, Folders: true}
)

// mixedBooted is a rig over caps holding show 1 and movie 1 whose boot
// whole pass has completed, its calls forgotten.
func mixedBooted(t *testing.T, caps mediasource.Capabilities) *rig {
	t.Helper()
	r := newRig(t, caps, daily)
	r.lib.Put(showRoot(1))
	r.put(1, 1)
	r.start(t)
	advance(30 * time.Second)
	r.scanWork(t)
	r.db.tookFinishes()
	for _, op := range []string{"Items", "Root", "Changes", "Probe", "Watch"} {
		r.ad.took(op)
	}
	return r
}

func showRef(id string) mediasource.NativeRef {
	return mediasource.NativeRef{ID: mediasource.NativeID(id), Kind: media.Episode}
}

func rootHint(ref mediasource.NativeRef) mediasource.Hint { return mediasource.Hint{Root: &ref} }

// readRoots lists the roots calls read with Root, in call order.
func readRoots(calls []call) []mediasource.NativeRef {
	out := make([]mediasource.NativeRef, len(calls))
	for i, c := range calls {
		out[i] = c.root
	}
	return out
}

// holdRoot makes the loop's Root read of ref wait until the returned
// function is called.
func (a *adapter) holdRoot(ref mediasource.NativeRef) func() {
	gate := make(chan struct{})
	a.setOnRoot(func(r mediasource.NativeRef) {
		if r == ref {
			<-gate
		}
	})
	return func() { close(gate) }
}

// A pushed change is read at once as its root alone, a deletion
// retiring the root, with no poll and no cursor write.
func TestStreamHintReadsRoot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, streamCaps, daily, 1)
		held := r.stored(t)
		r.put(2, 2)
		synctest.Wait()
		if got := readRoots(r.ad.took("Root")); !slices.Equal(got, []mediasource.NativeRef{movieRef(2)}) {
			t.Errorf("a pushed put read %v at once, want movie 2", got)
		}
		if got := r.listed(t); !slices.Equal(got, []string{"Movie 1", "Movie 2"}) {
			t.Errorf("listed %v, want both movies", got)
		}
		r.lib.Remove(movieRef(1))
		synctest.Wait()
		if got := readRoots(r.ad.took("Root")); !slices.Equal(got, []mediasource.NativeRef{movieRef(1)}) {
			t.Errorf("a pushed deletion read %v at once, want movie 1", got)
		}
		if got := r.listed(t); !slices.Equal(got, []string{"Movie 2"}) {
			t.Errorf("listed %v after the deletion, want movie 2 alone", got)
		}
		if ch := r.ad.took("Changes"); len(ch) != 0 {
			t.Errorf("hints made %d polls, want none", len(ch))
		}
		if c := r.stored(t); !sameBytes(c, held) {
			t.Errorf("stored cursor %x after hints, want the boot pass's %x", c, held)
		}
	})
}

// Hints naming one root while the loop is busy read it once, however many
// there are; the same id under the other kind is another root.
func TestStreamCoalescesDuplicates(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, bothStreamCaps, daily, 1)
		release := r.ad.holdRoot(movieRef(9))
		r.ad.Send(rootHint(movieRef(9)))
		synctest.Wait()
		r.ad.took("Root")
		r.ad.took("Changes")
		for range 1000 {
			r.ad.Send(rootHint(movieRef(2)))
		}
		synctest.Wait()
		r.ad.Send(rootHint(showRef("2")))
		synctest.Wait()
		release()
		synctest.Wait()
		got := readRoots(r.ad.took("Root"))
		slices.SortFunc(got, func(a, b mediasource.NativeRef) int { return int(a.Kind) - int(b.Kind) })
		if want := []mediasource.NativeRef{showRef("2"), movieRef(2)}; !slices.Equal(got, want) {
			t.Errorf("read %v after the busy spell, want %v once each", got, want)
		}
		if n := len(r.ad.took("Changes")); n != 0 {
			t.Errorf("%d polls, want none: repeats of one root are not an overflow", n)
		}
	})
}

// A stream that stays open and sends nothing leaves the change to the
// next poll.
func TestStreamSilentPollsStillRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, streamCaps, daily)
		r.put(1, 1)
		r.start(t)
		advance(30 * time.Second)
		r.ad.SetSilent(true)
		r.ad.took("Root")
		r.put(2, 2)
		synctest.Wait()
		if got := r.ad.took("Root"); len(got) != 0 {
			t.Errorf("a silent stream read %v, want nothing before the poll", readRoots(got))
		}
		advance(daily.Change)
		if got := readRoots(r.ad.took("Root")); !slices.Equal(got, []mediasource.NativeRef{movieRef(2)}) {
			t.Errorf("the poll read %v, want movie 2", got)
		}
		if n := len(r.ad.took("Watch")); n != 1 {
			t.Errorf("%d connects, want the one stream held open from boot", n)
		}
	})
}

// A source removed while its stream reconnects connects no more, and the
// Reload does not wait on a connect in flight.
func TestStreamSourceRemovedDuringReconnect(t *testing.T) {
	without := func(t *testing.T) *mediasource.Set {
		return setOf(t, map[media.SourceID]*adapter{other: newAdapter(&sourcetest.Library{}, movieCaps)})
	}
	t.Run("in its backoff", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newRig(t, streamCaps, daily)
			r.ad.Fail("Watch", unreachable("the stream refused"))
			r.start(t)
			advance(30 * time.Second)
			if n := len(r.ad.took("Watch")); n == 0 {
				t.Fatal("no connect before the Reload")
			}
			r.scanner.Reload(without(t), nil, nil, nil)
			advance(time.Hour)
			if n := len(r.ad.took("Watch")); n != 0 {
				t.Errorf("%d connects after the source was removed, want none", n)
			}
		})
	})
	t.Run("while connecting", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newRig(t, streamCaps, daily)
			cut, hold := make(chan struct{}), make(chan struct{})
			r.ad.SetConnect(func(ctx context.Context) error {
				<-ctx.Done()
				<-hold
				close(cut)
				return &mediasource.SourceError{Cause: mediasource.Unreachable, Err: ctx.Err()}
			})
			r.start(t)
			set := without(t)
			reloaded := make(chan struct{})
			go func() {
				r.scanner.Reload(set, nil, nil, nil)
				close(reloaded)
			}()
			synctest.Wait()
			select {
			case <-reloaded:
				t.Fatal("the Reload returned with the removed source's connect still open")
			default:
			}
			close(hold)
			<-reloaded
			select {
			case <-cut:
			default:
				t.Error("the Reload returned before the removed source's connect ended")
			}
		})
	})
}

// A burst of hints one past the queue's bound reads none of them alone:
// the loop polls the series at once and walks only the films.
func TestStreamOverflowReconciles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := mixedBooted(t, mixedCaps)
		release := r.ad.holdRoot(showRef("9"))
		r.ad.Send(rootHint(showRef("9")))
		synctest.Wait()
		r.ad.took("Root")
		for n := range scan.MaxHints + 1 {
			r.ad.Send(rootHint(showRef(fmt.Sprint(1000 + n))))
		}
		synctest.Wait()
		release()
		synctest.Wait()
		if got := r.ad.took("Root"); len(got) != 0 {
			t.Errorf("read %d hinted roots after the overflow, want none", len(got))
		}
		if n := len(r.ad.took("Changes")); n != 1 {
			t.Errorf("%d polls after the overflow, want one at once", n)
		}
		walks := r.ad.took("Items")
		if len(walks) != 1 || !slices.Equal(walks[0].kinds, []media.Kind{media.Movie}) {
			t.Errorf("walks %+v after the overflow, want one of the films alone", walks)
		}
	})
}

// A gap drops the queued roots, polls the series at once and walks only
// the films, keeping the series' cursor and rows.
func TestStreamGapReconciles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := mixedBooted(t, mixedCaps)
		held := r.stored(t)
		release := r.ad.holdRoot(showRef("9"))
		r.ad.Send(rootHint(showRef("9")))
		synctest.Wait()
		r.ad.took("Root")
		r.ad.Send(rootHint(movieRef(5)))
		r.ad.Send(mediasource.Hint{Gap: true})
		synctest.Wait()
		release()
		synctest.Wait()
		if got := r.ad.took("Root"); len(got) != 0 {
			t.Errorf("read %v after the gap, want the queued root left to the walk", readRoots(got))
		}
		if n := len(r.ad.took("Changes")); n != 1 {
			t.Errorf("%d polls after a gap, want one at once", n)
		}
		walks := r.ad.took("Items")
		if len(walks) != 1 || !slices.Equal(walks[0].kinds, []media.Kind{media.Movie}) {
			t.Errorf("walks %+v after a gap, want one of the films alone", walks)
		}
		if c := r.stored(t); !sameBytes(c, held) {
			t.Errorf("stored cursor %x after the films' walk, want the series' %x", c, held)
		}
		if got := r.listed(t); !slices.Equal(got, []string{"Movie 1", "Show 1"}) {
			t.Errorf("listed %v after the films' walk, want the show kept", got)
		}
	})
}

// A change made while the stream connects, before ready, is read by the
// catch-up poll at ready.
func TestStreamChangeBeforeReadyCaughtUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, streamCaps, daily, 1)
		advance(time.Minute)
		r.ad.took("Changes")
		connecting := make(chan struct{})
		r.ad.SetConnect(func(ctx context.Context) error {
			select {
			case <-connecting:
				return nil
			case <-ctx.Done():
				return &mediasource.SourceError{Cause: mediasource.Unreachable, Err: ctx.Err()}
			}
		})
		r.ad.EndStream()
		synctest.Wait()
		r.put(5, 5)
		synctest.Wait()
		if n := len(r.ad.took("Changes")); n != 0 {
			t.Fatalf("%d polls before ready, want none", n)
		}
		close(connecting)
		synctest.Wait()
		if n := len(r.ad.took("Changes")); n != 1 {
			t.Errorf("%d polls at ready, want the catch-up", n)
		}
		if got := readRoots(r.ad.took("Root")); !slices.Equal(got, []mediasource.NativeRef{movieRef(5)}) {
			t.Errorf("the catch-up read %v, want movie 5", got)
		}
	})
}

// A reconnected stream that sends nothing still runs the catch-up at
// ready, without waiting for an event or the next poll.
func TestStreamReadyRunsCatchUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, streamCaps, daily, 1)
		advance(time.Minute + daily.Change/2)
		r.ad.took("Changes")
		r.ad.took("Watch")
		r.ad.EndStream()
		synctest.Wait()
		if n := len(r.ad.took("Watch")); n != 1 {
			t.Fatalf("%d connects after the stream ended, want one at once", n)
		}
		if n := len(r.ad.took("Changes")); n != 1 {
			t.Errorf("%d polls at ready, want the catch-up", n)
		}
	})
}

// One source's slow read never holds another's pushed change.
func TestStreamSlowSourceBesideHealthy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var slowLib, fastLib sourcetest.Library
		slow, fast := newAdapter(&slowLib, streamCaps), newAdapter(&fastLib, streamCaps)
		r := newRig(t, streamCaps, daily)
		r.over(setOf(t, map[media.SourceID]*adapter{src: slow, other: fast}))
		r.start(t)
		advance(30 * time.Second)
		release := slow.holdRoot(movieRef(7))
		defer release()
		slowLib.Put(movieRoot(7))
		synctest.Wait()
		if got := readRoots(slow.took("Root")); !slices.Contains(got, movieRef(7)) {
			t.Fatalf("the slow source read %v, want its read of movie 7 under way", got)
		}
		fastLib.Put(movieRoot(8))
		synctest.Wait()
		if got := readRoots(fast.took("Root")); !slices.Equal(got, []mediasource.NativeRef{movieRef(8)}) {
			t.Errorf("the healthy source read %v while the other's read hung, want movie 8 at once", got)
		}
	})
}

// A connect that never reaches ready fails at the connect bound and
// retries on a doubling wait with up to a quarter of it added, while
// polling goes on.
func TestStreamConnectTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, streamCaps, daily)
		r.put(1, 1)
		r.ad.SetConnect(func(ctx context.Context) error {
			<-ctx.Done()
			return &mediasource.SourceError{Cause: mediasource.Unreachable, Err: ctx.Err()}
		})
		boot := time.Now()
		r.start(t)
		advance(5 * time.Minute)
		backoffs := []time.Duration{0, time.Minute, 2 * time.Minute}
		got := gaps(boot, r.ad.took("Watch"))
		if len(got) != len(backoffs) {
			t.Fatalf("connects came at gaps %v, want %d", got, len(backoffs))
		}
		for i, b := range backoffs {
			from := mediasource.StreamConnect + b
			if i == 0 {
				from = 0
			}
			if got[i] < from || got[i] > from+b/4 {
				t.Errorf("connect %d came %v after the one before, want %v plus at most a quarter of %v", i, got[i], from, b)
			}
		}
		r.ad.took("Root")
		r.put(2, 2)
		advance(daily.Change)
		if got := readRoots(r.ad.took("Root")); !slices.Equal(got, []mediasource.NativeRef{movieRef(2)}) {
			t.Errorf("the poll read %v with the stream down, want movie 2", got)
		}
	})
}

// The stream opens when the probe gains Events and closes when it loses
// them.
func TestStreamFollowsEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, movieCaps, daily, 1)
		if n := len(r.ad.took("Watch")); n != 0 {
			t.Fatalf("%d connects without Events, want none", n)
		}
		r.reprobe("", streamCaps)
		if n := len(r.ad.took("Watch")); n != 1 {
			t.Fatalf("%d connects once Events appeared, want one", n)
		}
		r.reprobe("", movieCaps)
		r.ad.took("Root")
		r.put(2, 2)
		synctest.Wait()
		if got := r.ad.took("Root"); len(got) != 0 {
			t.Errorf("read %v once Events were gone, want the stream closed", readRoots(got))
		}
	})
}

// Gaps walk the films at most once per whole interval: the boot's catch-up
// is the boot pass's, a gap within the interval of the last gap walk waits
// for the scheduled pass, and one after it walks at once.
func TestStreamGapWalkOncePerInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, mixedCaps, daily)
		r.lib.Put(showRoot(1))
		r.put(1, 1)
		r.start(t)
		advance(30 * time.Second)
		if walks := r.ad.took("Items"); len(walks) != 1 || len(walks[0].kinds) != 2 {
			t.Fatalf("walks %+v by the boot pass, want the boot pass alone", walks)
		}
		booted := time.Now()
		r.ad.Send(mediasource.Hint{Gap: true})
		synctest.Wait()
		if walks := r.ad.took("Items"); len(walks) != 1 || !slices.Equal(walks[0].kinds, []media.Kind{media.Movie}) {
			t.Fatalf("walks %+v after the first gap, want one of the films", walks)
		}
		advance(time.Hour)
		r.ad.Send(mediasource.Hint{Gap: true})
		advance(daily.Whole - time.Hour - time.Second)
		if walks := r.ad.took("Items"); len(walks) != 0 {
			t.Errorf("walks %+v within the interval of the last gap walk, want none", walks)
		}
		advance(time.Second)
		walks := r.ad.took("Items")
		if len(walks) != 1 || len(walks[0].kinds) != 2 || walks[0].at.Sub(booted) != daily.Whole {
			t.Errorf("walks %+v at the interval, want the scheduled whole pass alone, covering the gap", walks)
		}
		advance(time.Hour)
		r.ad.Send(mediasource.Hint{Gap: true})
		synctest.Wait()
		if walks := r.ad.took("Items"); len(walks) != 1 || !slices.Equal(walks[0].kinds, []media.Kind{media.Movie}) {
			t.Errorf("walks %+v after a gap past the interval, want one of the films at once", walks)
		}
	})
}

// A pushed root a failed batch left unread walks the films when it is a
// film, and only then: the next poll reads a lost series root.
func TestStreamLostHintWalksWalkOnlyKind(t *testing.T) {
	for _, tc := range []struct {
		name string
		ref  mediasource.NativeRef
		walk bool
	}{
		{"series root", showRef("1"), false},
		{"film root", movieRef(1), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := mixedBooted(t, mixedCaps)
				r.ad.FailRoot(tc.ref, unreachable("down"))
				r.ad.setOnRoot(func(ref mediasource.NativeRef) {
					if ref == tc.ref {
						r.ad.Fail("Probe", unreachable("down"))
					}
				})
				r.ad.Send(rootHint(tc.ref))
				synctest.Wait()
				if got := readRoots(r.ad.took("Root")); !slices.Equal(got, []mediasource.NativeRef{tc.ref}) {
					t.Fatalf("the pushed root read %v, want %v alone", got, tc.ref)
				}
				r.ad.setOnRoot(nil)
				r.ad.FailRoot(tc.ref, nil)
				r.ad.Fail("Probe", nil)
				advance(daily.Change)
				walks := r.ad.took("Items")
				switch {
				case tc.walk && (len(walks) != 1 || !slices.Equal(walks[0].kinds, []media.Kind{media.Movie})):
					t.Errorf("walks %+v after a lost film, want one of the films", walks)
				case !tc.walk && len(walks) != 0:
					t.Errorf("walks %+v after a lost series root, want none", walks)
				}
			})
		})
	}
}

// Roots pushed while a catch-up waits on a busy loop are still read one by
// one: the catch-up's poll covers only the cursor-covered kinds.
func TestStreamCatchUpKeepsQueuedRoots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := mixedBooted(t, mixedCaps)
		r.ad.Send(mediasource.Hint{Gap: true})
		synctest.Wait()
		r.ad.took("Items")
		advance(time.Minute)
		release := r.ad.holdRoot(showRef("9"))
		r.ad.Send(rootHint(showRef("9")))
		synctest.Wait()
		r.ad.EndStream()
		synctest.Wait()
		r.put(3, 3)
		synctest.Wait()
		r.ad.took("Root")
		release()
		synctest.Wait()
		if got := readRoots(r.ad.took("Root")); !slices.Equal(got, []mediasource.NativeRef{movieRef(3)}) {
			t.Errorf("read %v after the busy spell, want the film pushed after the reconnect", got)
		}
		if walks := r.ad.took("Items"); len(walks) != 0 {
			t.Errorf("walks %+v, want none within the interval of the gap walk", walks)
		}
	})
}

// A source whose reads of ever new pushed roots fail keeps at most
// MaxHints of them to retry; the poll covers the rest.
func TestStreamPushedRetriesBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, streamCaps, daily, 1)
		r.ad.Fail("Root", unreachable("down"))
		for chunk := range 4 {
			for n := range 100 {
				r.ad.Send(rootHint(movieRef(1000 + 100*chunk + n)))
			}
			synctest.Wait()
		}
		r.ad.Fail("Root", nil)
		r.ad.took("Root")
		advance(time.Minute + daily.Change)
		if n := len(r.ad.took("Root")); n != scan.MaxHints {
			t.Errorf("%d pushed roots retried, want %d", n, scan.MaxHints)
		}
	})
}

// A failing series change feed neither holds back a gap's walk of the
// films nor makes it walk the series.
func TestStreamGapWalkBesideCursorFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := mixedBooted(t, mixedCaps)
		r.ad.SetSilent(true)
		r.lib.Remove(movieRef(1))
		r.ad.Fail("Changes", unreachable("the series feed timed out"))
		r.ad.Send(mediasource.Hint{Gap: true})
		synctest.Wait()
		if walks := r.ad.took("Items"); len(walks) != 1 || !slices.Equal(walks[0].kinds, []media.Kind{media.Movie}) {
			t.Errorf("walks %+v after a gap with the series feed failing, want one of the films", walks)
		}
		if got := r.listed(t); !slices.Equal(got, []string{"Show 1"}) {
			t.Errorf("listed %v, want the removed film retired", got)
		}
	})
}

// A failed walk of the films retries the films alone on its own backoff,
// keeping the source's alert raised meanwhile.
func TestStreamFailedGapWalkRetriesAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := mixedBooted(t, mixedCaps)
		r.ad.FailKind(media.Movie, unreachable("film listing failed"))
		r.ad.Send(mediasource.Hint{Gap: true})
		synctest.Wait()
		if walks := r.ad.took("Items"); len(walks) != 1 {
			t.Fatalf("walks %+v after the gap, want one", walks)
		}
		advance(daily.Change)
		if _, ok := r.alert(sourceAlert); !ok {
			t.Error("no source alert a tick after the films' walk failed")
		}
		r.ad.FailKind(media.Movie, nil)
		advance(time.Minute)
		walks := r.ad.took("Items")
		if len(walks) != 1 || !slices.Equal(walks[0].kinds, []media.Kind{media.Movie}) {
			t.Errorf("walks %+v at the retry, want one of the films alone", walks)
		}
		advance(daily.Change)
		if _, ok := r.alert(sourceAlert); ok {
			t.Error("the source alert stayed after the films' walk completed")
		}
	})
}

// Ticks each lasting the change interval or more still read the pushed
// roots.
func TestStreamHintsReadBetweenDueTicks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, streamCaps, daily, 1)
		r.ad.setProbe(func(context.Context) error {
			time.Sleep(2 * time.Second)
			return nil
		})
		r.ad.setOnChanges(func() { time.Sleep(daily.Change - time.Second) })
		advance(daily.Change)
		r.ad.took("Root")
		r.ad.Send(rootHint(movieRef(7)))
		advance(5 * time.Minute)
		if got := readRoots(r.ad.took("Root")); !slices.Equal(got, []mediasource.NativeRef{movieRef(7)}) {
			t.Errorf("read %v during back-to-back ticks, want movie 7 once", got)
		}
		r.ad.setProbe(nil)
		r.ad.setOnChanges(nil)
	})
}

// A probe answering as another instance closes the stream and opens one
// to the new instance at once.
func TestStreamFollowsInstance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, streamCaps, daily, 1)
		r.ad.took("Watch")
		r.reprobe("b", streamCaps)
		if n := len(r.ad.took("Watch")); n != 1 {
			t.Errorf("%d connects after the instance changed, want one", n)
		}
	})
}

// A root the old instance pushed, still queued when the source answers as
// another, is never read: the whole pass the change asks reads it instead.
func TestStreamInstanceChangeDropsQueuedRoots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := booted(t, streamCaps, daily, 2)
		r.ad.took("Watch")
		release := r.ad.holdRoot(movieRef(1))
		r.ad.Send(rootHint(movieRef(1)))
		synctest.Wait()
		r.ad.Send(rootHint(movieRef(2)))
		r.reprobe("b", streamCaps)
		r.ad.took("Root")
		release()
		synctest.Wait()
		if got := readRoots(r.ad.took("Root")); slices.Contains(got, movieRef(2)) {
			t.Errorf("read %v after the instance changed, want no read of the old instance's queued movie 2", got)
		}
		if n := len(r.ad.took("Items")); n == 0 {
			t.Error("no whole pass read the new instance")
		}
	})
}

// A root only a hint named, read inside a tick whose cursor is ahead of the
// stored one, stores no cursor.
func TestStreamHintInTickKeepsCursor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := mixedBooted(t, mixedCaps)
		held := r.stored(t)
		r.ad.SetSilent(true)
		r.put(2, 2)
		advance(daily.Change)
		if n := len(r.ad.took("Changes")); n == 0 {
			t.Fatal("no poll moved the cursor in memory")
		}
		r.ad.SetSilent(false)
		release := r.ad.holdRoot(movieRef(9))
		r.ad.Send(rootHint(movieRef(9)))
		synctest.Wait()
		r.ad.Send(rootHint(movieRef(2)))
		advance(daily.Change)
		r.ad.took("Root")
		release()
		synctest.Wait()
		if got := readRoots(r.ad.took("Root")); !slices.Equal(got, []mediasource.NativeRef{movieRef(2)}) {
			t.Fatalf("read %v after the hold, want movie 2", got)
		}
		if n := len(r.ad.took("Changes")); n != 1 {
			t.Fatalf("%d polls with movie 2's read, want the tick's one", n)
		}
		if c := r.stored(t); !sameBytes(c, held) {
			t.Errorf("stored cursor %x after a pushed root's read, want the boot pass's %x", c, held)
		}
	})
}

// A failed batch marks lost only the pushed roots it left unread: a film
// read before the failure walks no films.
func TestStreamReadHintNotLost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := mixedBooted(t, mixedCaps)
		gate := make(chan struct{})
		r.ad.FailRoot(showRef("1"), unreachable("down"))
		r.ad.setOnRoot(func(ref mediasource.NativeRef) {
			switch ref {
			case showRef("9"):
				<-gate
			case showRef("1"):
				r.ad.Fail("Probe", unreachable("down"))
			}
		})
		r.ad.Send(rootHint(showRef("9")))
		synctest.Wait()
		r.ad.Send(rootHint(movieRef(1)))
		r.ad.Send(rootHint(showRef("1")))
		synctest.Wait()
		r.ad.took("Root")
		close(gate)
		synctest.Wait()
		if got := readRoots(r.ad.took("Root")); !slices.Equal(got, []mediasource.NativeRef{movieRef(1), showRef("1")}) {
			t.Fatalf("read %v, want the film, then the failing series root", got)
		}
		r.ad.setOnRoot(nil)
		r.ad.FailRoot(showRef("1"), nil)
		r.ad.Fail("Probe", nil)
		advance(daily.Change)
		if walks := r.ad.took("Items"); len(walks) != 0 {
			t.Errorf("walks %+v, want none: the film was read", walks)
		}
	})
}

// A Set replacing the one in force ends a stream's reconnect wait.
func TestStreamBackoffEndsAtSetReplacement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, streamCaps, daily)
		r.ad.Fail("Watch", unreachable("the stream refused"))
		r.start(t)
		advance(30 * time.Second)
		if n := len(r.ad.took("Watch")); n == 0 {
			t.Fatal("no connect before the Reload")
		}
		r.ad.Fail("Watch", nil)
		r.scanner.Reload(setOf(t, map[media.SourceID]*adapter{src: r.ad, other: newAdapter(&sourcetest.Library{}, movieCaps)}), nil, nil, nil)
		synctest.Wait()
		if n := len(r.ad.took("Watch")); n != 1 {
			t.Errorf("%d connects at the Reload, want one at once", n)
		}
	})
}

// An instance change on the Set in force ends a stream's reconnect wait.
func TestStreamBackoffEndsAtInstanceChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, streamCaps, daily)
		r.ad.Fail("Watch", unreachable("the stream refused"))
		r.start(t)
		advance(30 * time.Second)
		if n := len(r.ad.took("Watch")); n == 0 {
			t.Fatal("no connect before the instance changed")
		}
		r.ad.Fail("Watch", nil)
		r.ad.SetProbe(mediasource.Probe{Version: "fake", Instance: "b", Capabilities: streamCaps})
		if _, err := r.set.Probe(t.Context(), src); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if n := len(r.ad.took("Watch")); n != 1 {
			t.Errorf("%d connects at the instance change, want one at once", n)
		}
	})
}

// A root only a hint named whose read failed stores no cursor when its
// retry reads it, so a restart polls from the boot pass's checkpoint.
func TestStreamRetriedHintKeepsCursor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := mixedBooted(t, mixedCaps)
		held := r.stored(t)
		r.ad.SetSilent(true)
		r.put(2, 2)
		advance(daily.Change)
		if n := len(r.ad.took("Changes")); n == 0 {
			t.Fatal("no poll moved the cursor in memory")
		}
		r.ad.SetSilent(false)
		r.ad.Fail("Root", unreachable("down"))
		r.ad.Send(rootHint(movieRef(9)))
		synctest.Wait()
		if len(r.ad.took("Root")) == 0 {
			t.Fatal("the pushed root was not read")
		}
		r.ad.Fail("Root", nil)
		var read []call
		for i := 0; i < 6 && len(read) == 0; i++ {
			advance(daily.Change)
			read = r.ad.took("Root")
		}
		if !slices.Contains(readRoots(read), movieRef(9)) {
			t.Fatalf("read %v, want the pushed root's retry", readRoots(read))
		}
		r.restart(t)
		if c := r.stored(t); !sameBytes(c, held) {
			t.Errorf("stored cursor %x across a restart after the pushed root's retry, want the boot pass's %x", c, held)
		}
	})
}
