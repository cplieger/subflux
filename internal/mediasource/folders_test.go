package mediasource_test

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/core/slogx/capture"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
)

// A source declaring no Folders is never asked for them, by a call or by
// a probe's refresh.
func TestFoldersBehindCapability(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &script{caps: mediasource.Capabilities{Kinds: allCaps.Kinds}, folders: folders("/tv")}
		set, _ := oneSet(t, s, mediasource.Config{PathMappings: []mediasource.PathMapping{{From: "/tv", To: "/media/tv"}}})
		_, err := set.Folders(t.Context(), "src")
		if err == nil || causeOf(t, err) != mediasource.Unsupported {
			t.Errorf("Folders on a source declaring none = %v, want Unsupported", err)
		}
		if _, err := set.Probe(t.Context(), "src"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if n := s.calls.Load(); n != 0 {
			t.Errorf("%d adapter calls, want none: the source declares no Folders", n)
		}
	})
}

// A good probe refreshes an unmapped source's folders read at least five
// minutes ago, so MediaRoots follows the source with no scan asking for
// them; a mapped source's folders are never read.
func TestGoodProbeRefreshesFolders(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		current := []string{"/tv"}
		unmapped := &script{caps: allCaps, folders: func(context.Context) ([]string, error) {
			mu.Lock()
			defer mu.Unlock()
			return slices.Clone(current), nil
		}}
		mapped := &script{caps: allCaps, folders: folders("/ignored")}
		kinds := []mediasource.AdapterKind{scriptKind("unmapped", unmapped), scriptKind("mapped", mapped)}
		cfgs := []mediasource.Config{
			{ID: "src", Type: "unmapped"},
			{ID: "m", Type: "mapped", PathMappings: []mediasource.PathMapping{{From: "/x", To: "/media"}}},
		}
		set, err := mediasource.NewSet(kinds, cfgs, mediasource.Deps{}, sourcetest.TVDBPlaces())
		if err != nil {
			t.Fatal(err)
		}
		defer set.Close()
		if got := rootsOnly(set.MediaRoots(t.Context())); !slices.Equal(got, []string{"/media", "/tv"}) {
			t.Fatalf("MediaRoots = %q, want [/media /tv]", got)
		}
		mu.Lock()
		current = []string{"/tv2"}
		mu.Unlock()
		time.Sleep(5 * time.Minute)
		for _, id := range set.Sources() {
			if _, err := set.Probe(t.Context(), id); err != nil {
				t.Fatal(err)
			}
		}
		synctest.Wait()
		if got := rootsOnly(set.MediaRoots(t.Context())); !slices.Equal(got, []string{"/media", "/tv2"}) {
			t.Errorf("MediaRoots after a good probe = %q, want [/media /tv2]", got)
		}
		if n := mapped.calls.Load(); n != 0 {
			t.Errorf("%d calls to the mapped source, want none: its folders are its mappings", n)
		}
	})
}

// A good probe's refresh reaching a source whose folders were already read
// under that probe reads nothing more: MediaRoots' read can finish between
// the probe publishing and its refresh, and a second read would only
// repeat the first, WARNs included.
func TestRefreshAfterReadUnderSameProbeReadsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var reads atomic.Int64
		s := &script{caps: allCaps, folders: func(context.Context) ([]string, error) {
			reads.Add(1)
			return []string{"/tv", "tv/"}, nil
		}}
		set, rec := oneSet(t, s, mediasource.Config{})
		synctest.Wait()
		if got := rootsOnly(set.MediaRoots(t.Context())); !slices.Equal(got, []string{"/tv"}) {
			t.Fatalf("MediaRoots = %q, want [/tv]", got)
		}
		mediasource.RefreshFolders(set, "src")
		synctest.Wait()
		if n := reads.Load(); n != 1 {
			t.Errorf("%d folder reads, want 1: the refresh came under the probe the read ran under", n)
		}
		if n := rec.Count("source folders dropped"); n != 1 {
			t.Errorf("%d dropped-folders WARNs, want 1", n)
		}
	})
}

// A refused answer stands for the probe it was read under too: the refresh
// does not read and refuse it again.
func TestRefreshAfterRefusalUnderSameProbeReadsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var reads atomic.Int64
		many := make([]string, 65)
		for i := range many {
			many[i] = fmt.Sprintf("/m%d", i)
		}
		s := &script{caps: allCaps, folders: func(context.Context) ([]string, error) {
			reads.Add(1)
			return many, nil
		}}
		set, rec := oneSet(t, s, mediasource.Config{})
		synctest.Wait()
		set.MediaRoots(t.Context())
		mediasource.RefreshFolders(set, "src")
		synctest.Wait()
		if n := reads.Load(); n != 1 {
			t.Errorf("%d folder reads, want 1: the refusal came under the probe the refresh names", n)
		}
		if n := rec.Count("source folders refused: too many"); n != 1 {
			t.Errorf("%d too-many WARNs, want 1", n)
		}
	})
}

// A good probe answering what the last good one did reads no folders
// within five minutes of the last read and wakes no subscriber; a probe
// that changed something, or the first good one after a failure, does both
// at once.
func TestEqualProbeReadsNoFolders(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var reads atomic.Int64
		var mu sync.Mutex
		var fail bool
		version := "1"
		s := &script{caps: allCaps, folders: func(context.Context) ([]string, error) {
			reads.Add(1)
			return []string{"/tv"}, nil
		}}
		s.answer = func(context.Context) (mediasource.Probe, error) {
			mu.Lock()
			defer mu.Unlock()
			if fail {
				return mediasource.Probe{}, &mediasource.SourceError{Cause: mediasource.Unreachable, Err: errDown}
			}
			return mediasource.Probe{Version: version, Capabilities: allCaps}, nil
		}
		set, _ := oneSet(t, s, mediasource.Config{})
		synctest.Wait()
		set.MediaRoots(t.Context())
		changed, cancel := set.Subscribe()
		defer cancel()
		before, _ := set.Snapshot("src")
		probe := func() {
			t.Helper()
			time.Sleep(time.Second)
			_, _ = set.Probe(t.Context(), "src")
			synctest.Wait()
		}
		woken := func() bool {
			select {
			case <-changed:
				return true
			default:
				return false
			}
		}
		for range 3 {
			probe()
		}
		after, _ := set.Snapshot("src")
		if n := reads.Load(); n != 1 {
			t.Errorf("%d folder reads after three equal probes, want only MediaRoots' one", n)
		}
		if woken() {
			t.Error("an equal probe woke a subscriber")
		}
		if after.Generation != before.Generation || !after.ProbedAt.After(before.ProbedAt) {
			t.Errorf("equal probes moved generation %d to %d and ProbedAt %v to %v; want the generation kept and ProbedAt moved",
				before.Generation, after.Generation, before.ProbedAt, after.ProbedAt)
		}
		time.Sleep(5 * time.Minute)
		probe()
		if n := reads.Load(); n != 2 {
			t.Errorf("%d folder reads after an equal probe past five minutes, want 2", n)
		}
		mu.Lock()
		version = "2"
		mu.Unlock()
		probe()
		if n, w := reads.Load(), woken(); n != 3 || !w {
			t.Errorf("a probe answering another version read folders %d times in all and woke %v; want 3 and a wake", n, w)
		}
		mu.Lock()
		fail = true
		mu.Unlock()
		probe()
		if !woken() {
			t.Error("a failed probe woke no subscriber")
		}
		mu.Lock()
		fail = false
		mu.Unlock()
		probe()
		if n, w := reads.Load(), woken(); n != 4 || !w {
			t.Errorf("the good probe after a failure read folders %d times in all and woke %v; want 4 and a wake", n, w)
		}
	})
}

// A fill that learns the source lists no folders logs nothing: the
// source:<id> alert says so, and the save check asks for mappings.
func TestFillOfSourceWithoutFoldersQuiet(t *testing.T) {
	s := &script{caps: mediasource.Capabilities{Kinds: allCaps.Kinds}, folders: folders("/tv")}
	set, rec := oneSet(t, s, mediasource.Config{})
	if got := rootsOnly(set.MediaRoots(t.Context())); len(got) != 0 {
		t.Errorf("MediaRoots = %q, want none", got)
	}
	if rec.Len() != 0 || s.calls.Load() != 0 {
		t.Errorf("logged %q after %d adapter calls, want nothing", rec.Messages(), s.calls.Load())
	}
}

// Folders a rebuilt Set inherited are refreshed by its probes as its own
// would be, and a failed refresh keeps them without a WARN.
func TestInheritedFoldersRefreshed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		answer := failingFolders
		s := &script{caps: allCaps, folders: func(ctx context.Context) ([]string, error) {
			mu.Lock()
			defer mu.Unlock()
			return answer(ctx)
		}}
		prev, _ := oneSet(t, &script{caps: allCaps, folders: folders("/tv")}, mediasource.Config{})
		if got := rootsOnly(prev.MediaRoots(t.Context())); !slices.Equal(got, []string{"/tv"}) {
			t.Fatalf("first Set roots %q, want [/tv]", got)
		}
		log, rec := capture.New()
		kinds := []mediasource.AdapterKind{scriptKind("script", s)}
		next, err := mediasource.NewSet(kinds, []mediasource.Config{{ID: "src", Type: "script"}}, mediasource.Deps{Logger: log}, sourcetest.TVDBPlaces())
		if err != nil {
			t.Fatal(err)
		}
		defer next.Close()
		next.Inherit(prev, nil)
		synctest.Wait()
		if _, err := next.Probe(t.Context(), "src"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if got := rootsOnly(next.MediaRoots(t.Context())); !slices.Equal(got, []string{"/tv"}) || rec.Len() != 0 {
			t.Errorf("after a failed refresh roots %q, logged %q; want the inherited [/tv] and nothing", got, rec.Messages())
		}
		mu.Lock()
		answer = folders("/tv2")
		mu.Unlock()
		time.Sleep(5 * time.Minute)
		if _, err := next.Probe(t.Context(), "src"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if got := rootsOnly(next.MediaRoots(t.Context())); !slices.Equal(got, []string{"/tv2"}) {
			t.Errorf("after a good refresh roots %q, want [/tv2]", got)
		}
	})
}

// A folder refresh answering Unsupported starts no re-probe, since it
// follows the probe that declared Folders; a re-probe there would refresh
// again, looping with no wait.
func TestUnsupportedRefreshStartsNoProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var probes atomic.Int64
		s := &script{caps: allCaps, folders: func(context.Context) ([]string, error) {
			return nil, &mediasource.SourceError{Cause: mediasource.Unsupported}
		}}
		s.answer = func(context.Context) (mediasource.Probe, error) {
			probes.Add(1)
			return mediasource.Probe{Version: "1", Capabilities: allCaps}, nil
		}
		set, _ := oneSet(t, s, mediasource.Config{})
		set.MediaRoots(t.Context())
		synctest.Wait()
		before := probes.Load()
		if _, err := set.Probe(t.Context(), "src"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if n := probes.Load() - before; n != 1 {
			t.Errorf("%d probes after one Probe, want 1: the refresh's Unsupported answer re-probed", n)
		}
	})
}

// versioned makes each probe of s answer a new Version, so every probe
// changes the snapshot.
func versioned(s *script) *script {
	var n atomic.Int64
	s.answer = func(context.Context) (mediasource.Probe, error) {
		return mediasource.Probe{Version: strconv.FormatInt(n.Add(1), 10), Capabilities: s.caps}, nil
	}
	return s
}

// switchable is a script whose probe declares Folders while folders is
// set, so a test can take the capability away and give it back.
type switchable struct {
	*script
	mu  sync.Mutex
	off bool
}

func newSwitchable(f func(context.Context) ([]string, error)) *switchable {
	sw := &switchable{script: &script{caps: allCaps, folders: f}}
	sw.answer = func(context.Context) (mediasource.Probe, error) {
		sw.mu.Lock()
		defer sw.mu.Unlock()
		caps := allCaps
		caps.Folders = !sw.off
		return mediasource.Probe{Version: "1", Capabilities: caps}, nil
	}
	return sw
}

func (sw *switchable) setFolders(on bool) {
	sw.mu.Lock()
	defer sw.mu.Unlock()
	sw.off = !on
}

// MediaRoots lists in unknown each unmapped source whose folders it does
// not know; a mapped source and one whose read answered, even empty, are
// known.
func TestMediaRootsUnknown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		answer := failingFolders
		s := &script{caps: allCaps, folders: func(ctx context.Context) ([]string, error) {
			mu.Lock()
			defer mu.Unlock()
			return answer(ctx)
		}}
		set, _ := oneSet(t, s, mediasource.Config{})
		if _, unknown := set.MediaRoots(t.Context()); !slices.Equal(unknown, []media.SourceID{"src"}) {
			t.Errorf("unknown %q after a failed fill, want [src]", unknown)
		}
		mu.Lock()
		answer = folders()
		mu.Unlock()
		if _, err := set.Probe(t.Context(), "src"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if got, unknown := set.MediaRoots(t.Context()); len(got) != 0 || len(unknown) != 0 {
			t.Errorf("roots %q, unknown %q after a good empty answer, want none and none", got, unknown)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		hold := make(chan struct{})
		cold, _ := oneSet(t, &script{caps: allCaps, folders: func(context.Context) ([]string, error) {
			<-hold
			return []string{"/tv"}, nil
		}}, mediasource.Config{})
		synctest.Wait()
		if _, unknown := cold.MediaRoots(ctx); !slices.Equal(unknown, []media.SourceID{"src"}) {
			t.Errorf("unknown %q for a caller that stopped waiting, want [src]", unknown)
		}
		close(hold)
		closedSet, _ := oneSet(t, &script{caps: allCaps, folders: folders("/tv")}, mediasource.Config{})
		synctest.Wait()
		closedSet.Close()
		if _, unknown := closedSet.MediaRoots(t.Context()); !slices.Equal(unknown, []media.SourceID{"src"}) {
			t.Errorf("unknown %q for a closed Set that never read its folders, want [src]", unknown)
		}
		mapped, _ := oneSet(t, &script{caps: allCaps}, mediasource.Config{PathMappings: []mediasource.PathMapping{{From: "/tv", To: "/media"}}})
		if _, unknown := mapped.MediaRoots(t.Context()); len(unknown) != 0 {
			t.Errorf("unknown %q for a mapped source, want none", unknown)
		}
	})
}

// unknown is sorted and names only the sources whose read failed or was
// still running when the caller stopped waiting, beside the roots the
// others answered. Each case runs many times: after the caller's deadline
// a finished fill and the ended deadline are both ready, and a wrong pick
// between them shows only on some runs.
func TestMediaRootsUnknownAmongSources(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hung := func(ctx context.Context) ([]string, error) {
			<-ctx.Done()
			return nil, &mediasource.SourceError{Cause: mediasource.Unreachable, Err: ctx.Err()}
		}
		kinds := []mediasource.AdapterKind{
			scriptKind("down", &script{caps: allCaps, folders: failingFolders}),
			scriptKind("hung", &script{caps: allCaps, folders: hung}),
			scriptKind("ok", &script{caps: allCaps, folders: folders("/a/Movies")}),
		}
		for _, tc := range []struct {
			name    string
			cfgs    []mediasource.Config
			wait    time.Duration // the caller's deadline; zero waits for every fill
			roots   []string
			unknown []media.SourceID
		}{
			{"two failing", []mediasource.Config{{ID: "b", Type: "down"}, {ID: "a", Type: "down"}}, 0, nil, []media.SourceID{"a", "b"}},
			{"one failing", []mediasource.Config{{ID: "ok", Type: "ok"}, {ID: "down", Type: "down"}}, 0, []string{"/a/Movies"}, []media.SourceID{"down"}},
			{"hung before answered", []mediasource.Config{{ID: "a", Type: "hung"}, {ID: "b", Type: "ok"}}, time.Second, []string{"/a/Movies"}, []media.SourceID{"a"}},
			{"two hung", []mediasource.Config{{ID: "b", Type: "hung"}, {ID: "a", Type: "hung"}}, time.Second, nil, []media.SourceID{"a", "b"}},
		} {
			for range 32 {
				log, _ := capture.New()
				set, err := mediasource.NewSet(kinds, tc.cfgs, mediasource.Deps{Logger: log}, sourcetest.TVDBPlaces())
				if err != nil {
					t.Fatal(err)
				}
				ctx, cancel := t.Context(), context.CancelFunc(func() {})
				if tc.wait > 0 {
					ctx, cancel = context.WithTimeout(ctx, tc.wait)
				}
				roots, unknown := set.MediaRoots(ctx)
				cancel()
				set.Close()
				if !slices.Equal(roots, tc.roots) || !slices.Equal(unknown, tc.unknown) {
					t.Errorf("%s: roots %q, unknown %q, want %q and %q", tc.name, roots, unknown, tc.roots, tc.unknown)
					break
				}
			}
		}
	})
}

// MediaRoots answers every source as it stands once the waits end, so a
// source that changed while the call waited for another is never paired
// with its older answer.
func TestMediaRootsOneInstant(t *testing.T) {
	type answer struct {
		roots   []string
		unknown []media.SourceID
	}
	ask := func(ctx context.Context, set *mediasource.Set) <-chan answer {
		got := make(chan answer, 1)
		go func() {
			roots, unknown := set.MediaRoots(ctx)
			got <- answer{roots, unknown}
		}()
		return got
	}
	newSet := func(t *testing.T, kinds []mediasource.AdapterKind, cfgs ...mediasource.Config) *mediasource.Set {
		t.Helper()
		log, _ := capture.New()
		set, err := mediasource.NewSet(kinds, cfgs, mediasource.Deps{Logger: log}, sourcetest.TVDBPlaces())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(set.Close)
		return set
	}
	held := func(release <-chan struct{}) *script {
		return &script{caps: allCaps, folders: func(context.Context) ([]string, error) {
			<-release
			return []string{"/b"}, nil
		}}
	}
	t.Run("inherited roots grow during the wait", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var mu sync.Mutex
			current := []string{"/a1"}
			a := versioned(&script{caps: allCaps, folders: func(context.Context) ([]string, error) {
				mu.Lock()
				defer mu.Unlock()
				return slices.Clone(current), nil
			}})
			release := make(chan struct{})
			kinds := []mediasource.AdapterKind{scriptKind("a", a), scriptKind("b", held(release))}
			prev := newSet(t, kinds, mediasource.Config{ID: "a", Type: "a"})
			if got := rootsOnly(prev.MediaRoots(t.Context())); !slices.Equal(got, []string{"/a1"}) {
				t.Fatalf("first Set roots %q, want [/a1]", got)
			}
			next := newSet(t, kinds, mediasource.Config{ID: "a", Type: "a"}, mediasource.Config{ID: "b", Type: "b"})
			synctest.Wait()
			next.Inherit(prev, nil)
			synctest.Wait()
			got := ask(t.Context(), next)
			synctest.Wait()
			mu.Lock()
			current = []string{"/a1", "/a2"}
			mu.Unlock()
			if _, err := next.Probe(t.Context(), "a"); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			close(release)
			if r := <-got; !slices.Equal(r.roots, []string{"/a1", "/a2", "/b"}) || len(r.unknown) != 0 {
				t.Errorf("roots %q, unknown %q, want [/a1 /a2 /b] and none: a's refresh during the wait was lost", r.roots, r.unknown)
			}
		})
	})
	t.Run("folders regained during the wait", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			sw := newSwitchable(failingFolders)
			sw.setFolders(false)
			release := make(chan struct{})
			set := newSet(t, []mediasource.AdapterKind{scriptKind("a", sw.script), scriptKind("b", held(release))},
				mediasource.Config{ID: "a", Type: "a"}, mediasource.Config{ID: "b", Type: "b"})
			synctest.Wait()
			got := ask(t.Context(), set)
			synctest.Wait()
			sw.setFolders(true)
			if _, err := set.Probe(t.Context(), "a"); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			close(release)
			if r := <-got; !slices.Equal(r.roots, []string{"/b"}) || !slices.Equal(r.unknown, []media.SourceID{"a"}) {
				t.Errorf("roots %q, unknown %q, want [/b] and [a]: a regained Folders with no answer", r.roots, r.unknown)
			}
		})
	})
	t.Run("folders lost during the wait", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			sw := newSwitchable(func(ctx context.Context) ([]string, error) {
				<-ctx.Done()
				return nil, &mediasource.SourceError{Cause: mediasource.Unreachable, Err: ctx.Err()}
			})
			set := newSet(t, []mediasource.AdapterKind{scriptKind("b", sw.script)}, mediasource.Config{ID: "b", Type: "b"})
			synctest.Wait()
			ctx, cancel := context.WithCancel(t.Context())
			got := ask(ctx, set)
			synctest.Wait()
			sw.setFolders(false)
			if _, err := set.Probe(t.Context(), "b"); err != nil {
				t.Fatal(err)
			}
			cancel()
			if r := <-got; len(r.roots) != 0 || len(r.unknown) != 0 {
				t.Errorf("roots %q, unknown %q, want none and none: b lists no folders now", r.roots, r.unknown)
			}
		})
	})
}

// A folder that is or holds the state directory never becomes a root.
func TestFoldersRefuseStateDir(t *testing.T) {
	s := &script{caps: allCaps, folders: folders("/", "/config", "/config/media", "/configx", "/tv")}
	log, rec := capture.New()
	set, err := mediasource.NewSet([]mediasource.AdapterKind{scriptKind("script", s)}, []mediasource.Config{{ID: "src", Type: "script"}},
		mediasource.Deps{Logger: log, StateDir: "/config"}, sourcetest.TVDBPlaces())
	if err != nil {
		t.Fatal(err)
	}
	defer set.Close()
	if got := rootsOnly(set.MediaRoots(t.Context())); !slices.Equal(got, []string{"/config/media", "/configx", "/tv"}) {
		t.Errorf("MediaRoots = %q, want [/config/media /configx /tv]", got)
	}
	if rec.Count("source folders dropped") != 1 {
		t.Errorf("WARNs %q, want one for the dropped folders", rec.Messages())
	}
}

// An answer listing more than the bound is refused and keeps the last.
func TestFoldersOverLimitKeepsLast(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		answer := folders("/tv")
		s := &script{caps: allCaps, folders: func(ctx context.Context) ([]string, error) {
			mu.Lock()
			defer mu.Unlock()
			return answer(ctx)
		}}
		set, _ := oneSet(t, s, mediasource.Config{})
		if got := rootsOnly(set.MediaRoots(t.Context())); !slices.Equal(got, []string{"/tv"}) {
			t.Fatalf("MediaRoots = %q, want [/tv]", got)
		}
		many := make([]string, 65)
		for i := range many {
			many[i] = fmt.Sprintf("/m%d", i)
		}
		mu.Lock()
		answer = folders(many...)
		mu.Unlock()
		if _, err := set.Folders(t.Context(), "src"); err == nil || causeOf(t, err) != mediasource.Protocol {
			t.Errorf("Folders over the bound = %v, want Protocol", err)
		}
		if got := rootsOnly(set.MediaRoots(t.Context())); !slices.Equal(got, []string{"/tv"}) {
			t.Errorf("MediaRoots after an over-limit answer = %q, want the last [/tv]", got)
		}
	})
}

// An answer with a folder holding the entry's secret is refused whole and
// keeps the last, and the secret reaches no root, error or log line.
func TestFoldersHoldingSecretKeepLast(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const key = "k3y-0f-the-arr"
		var mu sync.Mutex
		answer := folders("/tv")
		s := &script{caps: allCaps, folders: func(ctx context.Context) ([]string, error) {
			mu.Lock()
			defer mu.Unlock()
			return answer(ctx)
		}}
		set, rec := oneSet(t, s, mediasource.Config{URL: "http://sonarr:8989", APIKey: masked.NewSecret(key)})
		if got := rootsOnly(set.MediaRoots(t.Context())); !slices.Equal(got, []string{"/tv"}) {
			t.Fatalf("MediaRoots = %q, want [/tv]", got)
		}
		mu.Lock()
		answer = folders("/tv", "/media/"+key+"/shows")
		mu.Unlock()
		_, err := set.Folders(t.Context(), "src")
		if err == nil || causeOf(t, err) != mediasource.Protocol {
			t.Errorf("Folders holding the secret = %v, want Protocol", err)
		} else if strings.Contains(err.Error(), key) {
			t.Errorf("Folders error %q carries the secret", err)
		}
		if got := rootsOnly(set.MediaRoots(t.Context())); !slices.Equal(got, []string{"/tv"}) {
			t.Errorf("MediaRoots after an answer holding the secret = %q, want the last [/tv]", got)
		}
		warned := false
		for _, r := range rec.Records() {
			line := r.Message
			r.Attrs(func(a slog.Attr) bool {
				line += " " + a.String()
				return true
			})
			if strings.Contains(line, key) {
				t.Errorf("log line %q carries the secret", line)
			}
			warned = warned || r.Level == slog.LevelWarn && strings.Contains(r.Message, "credential")
		}
		if !warned {
			t.Errorf("WARNs %q, want one naming the refused credential", rec.Messages())
		}
	})
}

// OnRootsChanged fires when a refresh changes the roots and when a probe
// loses or regains Folders, never for an unchanged answer.
func TestRootsChangedSignal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		current := []string{"/tv"}
		sw := newSwitchable(func(context.Context) ([]string, error) {
			mu.Lock()
			defer mu.Unlock()
			return slices.Clone(current), nil
		})
		set, _ := oneSet(t, sw.script, mediasource.Config{})
		var signals atomic.Int64
		set.OnRootsChanged(func() { signals.Add(1) })
		set.MediaRoots(t.Context())
		synctest.Wait()
		probe := func() {
			t.Helper()
			time.Sleep(5 * time.Minute)
			if _, err := set.Probe(t.Context(), "src"); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
		}
		signals.Store(0)
		probe()
		if n := signals.Load(); n != 0 {
			t.Errorf("%d signals after an unchanged refresh, want none", n)
		}
		mu.Lock()
		current = []string{"/tv2"}
		mu.Unlock()
		probe()
		if n := signals.Load(); n != 1 {
			t.Errorf("%d signals after a refresh changed the roots, want 1", n)
		}
		sw.setFolders(false)
		probe()
		if n := signals.Load(); n != 2 {
			t.Errorf("%d signals after the probe lost Folders, want 2", n)
		}
		sw.setFolders(true)
		probe()
		if n := signals.Load(); n < 3 {
			t.Errorf("%d signals after the probe regained Folders, want at least 3", n)
		}
		if got := rootsOnly(set.MediaRoots(t.Context())); !slices.Equal(got, []string{"/tv2"}) {
			t.Errorf("MediaRoots after regaining Folders = %q, want [/tv2]", got)
		}
	})
}

// A rebuilt Set whose own probe answered before Inherit installed the
// folders refreshes them at Inherit, with no later probe.
func TestInheritAfterOwnProbeRefreshes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		prev, _ := oneSet(t, &script{caps: allCaps, folders: folders("/tv")}, mediasource.Config{})
		if got := rootsOnly(prev.MediaRoots(t.Context())); !slices.Equal(got, []string{"/tv"}) {
			t.Fatalf("first Set roots %q, want [/tv]", got)
		}
		s := &script{caps: allCaps, folders: folders("/tv2")}
		next, _ := oneSet(t, s, mediasource.Config{})
		synctest.Wait()
		if n := s.calls.Load(); n != 0 {
			t.Fatalf("%d calls before anyone asked for roots, want none", n)
		}
		next.Inherit(prev, nil)
		synctest.Wait()
		if got := rootsOnly(next.MediaRoots(t.Context())); !slices.Equal(got, []string{"/tv2"}) {
			t.Errorf("MediaRoots after Inherit = %q, want the refreshed [/tv2]", got)
		}
	})
}

// Roots asked for while the source lists no folders are read once a probe
// gives Folders back, before anyone asks again.
func TestDemandWhileFoldersOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sw := newSwitchable(folders("/tv"))
		sw.setFolders(false)
		set, _ := oneSet(t, sw.script, mediasource.Config{})
		synctest.Wait()
		if got := rootsOnly(set.MediaRoots(t.Context())); len(got) != 0 {
			t.Fatalf("MediaRoots = %q, want none", got)
		}
		sw.setFolders(true)
		if _, err := set.Probe(t.Context(), "src"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if n := sw.calls.Load(); n != 1 {
			t.Errorf("%d Folders calls after the probe gave Folders back, want 1", n)
		}
	})
}

// A read held across a probe losing Folders stores nothing, and its waiter
// answers the source's roots known to be none; regaining Folders with a
// failing refresh leaves the roots unknown, never the obsolete answer.
func TestHeldReadAcrossLoss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		var reads atomic.Int64
		sw := newSwitchable(func(ctx context.Context) ([]string, error) {
			if reads.Add(1) == 1 {
				<-release
				return []string{"/old"}, nil
			}
			return failingFolders(ctx)
		})
		set, _ := oneSet(t, sw.script, mediasource.Config{})
		synctest.Wait()
		type answer struct {
			roots   []string
			unknown []media.SourceID
		}
		got := make(chan answer)
		go func() {
			roots, unknown := set.MediaRoots(t.Context())
			got <- answer{roots, unknown}
		}()
		synctest.Wait()
		sw.setFolders(false)
		if _, err := set.Probe(t.Context(), "src"); err != nil {
			t.Fatal(err)
		}
		close(release)
		if r := <-got; len(r.roots) != 0 || len(r.unknown) != 0 {
			t.Errorf("held waiter got %q, unknown %q after the probe lost Folders, want none and none", r.roots, r.unknown)
		}
		synctest.Wait()
		sw.setFolders(true)
		if _, err := set.Probe(t.Context(), "src"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if r, unknown := set.MediaRoots(t.Context()); len(r) != 0 || !slices.Equal(unknown, []media.SourceID{"src"}) {
			t.Errorf("MediaRoots after regaining Folders with a failing refresh = %q, unknown %q, want none and [src]", r, unknown)
		}
	})
}

// A refresh arriving while a read under an older probe runs has one more
// read follow it.
func TestRefreshDuringReadTrails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		var reads atomic.Int64
		s := versioned(&script{caps: allCaps, folders: func(context.Context) ([]string, error) {
			if reads.Add(1) == 1 {
				<-release
				return []string{"/old"}, nil
			}
			return []string{"/new"}, nil
		}})
		set, _ := oneSet(t, s, mediasource.Config{})
		synctest.Wait()
		go set.MediaRoots(t.Context())
		synctest.Wait()
		if _, err := set.Probe(t.Context(), "src"); err != nil {
			t.Fatal(err)
		}
		close(release)
		synctest.Wait()
		if n := reads.Load(); n != 2 {
			t.Errorf("%d reads, want the held one and one trailing it", n)
		}
		if r := rootsOnly(set.MediaRoots(t.Context())); !slices.Equal(r, []string{"/new"}) {
			t.Errorf("MediaRoots = %q, want the trailing read's [/new]", r)
		}
	})
}

// A failing refresh marks no outage, so the next good call starts no
// recovery probe.
func TestFailedRefreshMarksNoOutage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var probes atomic.Int64
		s := &script{caps: allCaps, folders: failingFolders}
		s.probe = func(context.Context) error { probes.Add(1); return nil }
		set, _ := oneSet(t, s, mediasource.Config{})
		set.MediaRoots(t.Context())
		synctest.Wait()
		if _, err := set.Probe(t.Context(), "src"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		before := probes.Load()
		for range 3 {
			if _, _, _, err := set.Root(t.Context(), "src", series("1")); err != nil {
				t.Fatal(err)
			}
		}
		synctest.Wait()
		if n := probes.Load() - before; n != 0 {
			t.Errorf("%d probes after good calls following a failed refresh, want none", n)
		}
	})
}

// A probe a later-started one outdated answers the published verdict, not
// its own: a slow failure behind a newer success answers no error.
func TestOutdatedProbeAnswersPublished(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var n atomic.Int64
		release := make(chan struct{})
		s := &script{caps: allCaps}
		s.answer = func(context.Context) (mediasource.Probe, error) {
			if n.Add(1) == 2 {
				<-release
				return mediasource.Probe{}, &mediasource.SourceError{Cause: mediasource.Unreachable, Err: errDown}
			}
			return mediasource.Probe{Version: "1", Capabilities: allCaps}, nil
		}
		set, _ := oneSet(t, s, mediasource.Config{})
		synctest.Wait()
		type result struct {
			snap mediasource.Snapshot
			err  error
		}
		slow := make(chan result)
		go func() {
			snap, err := set.Probe(t.Context(), "src")
			slow <- result{snap, err}
		}()
		synctest.Wait()
		if _, err := set.Probe(t.Context(), "src"); err != nil {
			t.Fatal(err)
		}
		close(release)
		r := <-slow
		if r.err != nil || r.snap.Err != nil {
			t.Errorf("outdated probe answered %v with snapshot error %v, want the newer good verdict", r.err, r.snap.Err)
		}
	})
}

// RootOrigins names each source mapping a root by its path_mappings
// position, and an unmapped source whose folders hold it as a root folder.
func TestRootOrigins(t *testing.T) {
	unmapped := &script{caps: allCaps, folders: folders("/tv", "/media")}
	mapped := &script{caps: allCaps, folders: folders("/ignored")}
	kinds := []mediasource.AdapterKind{scriptKind("unmapped", unmapped), scriptKind("mapped", mapped)}
	cfgs := []mediasource.Config{
		{ID: "src", Type: "unmapped"},
		{ID: "m", Type: "mapped", PathMappings: []mediasource.PathMapping{{From: "/x", To: "/movies"}, {From: "/y", To: "/media"}}},
	}
	set, err := mediasource.NewSet(kinds, cfgs, mediasource.Deps{}, sourcetest.TVDBPlaces())
	if err != nil {
		t.Fatal(err)
	}
	defer set.Close()
	set.MediaRoots(t.Context())
	for path, want := range map[string][]string{
		"/media":   {"src root folder", "m path mapping 2"},
		"/movies/": {"m path mapping 1"},
		"/tv":      {"src root folder"},
		"/ignored": nil,
	} {
		if got := set.RootOrigins(path); !slices.Equal(got, want) {
			t.Errorf("RootOrigins(%s) = %q, want %q", path, got, want)
		}
	}
}
