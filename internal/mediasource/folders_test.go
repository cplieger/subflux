package mediasource_test

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/cplieger/go/slogx/capture"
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

// A good probe refreshes an unmapped source's folders, so MediaRoots
// follows the source with no scan asking for them; a mapped source's
// folders are never read.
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
		set, err := mediasource.NewSet(kinds, cfgs, mediasource.Deps{}, sourcetest.OwnPlaces{})
		if err != nil {
			t.Fatal(err)
		}
		defer set.Close()
		if got := set.MediaRoots(t.Context()); !slices.Equal(got, []string{"/media", "/tv"}) {
			t.Fatalf("MediaRoots = %q, want [/media /tv]", got)
		}
		mu.Lock()
		current = []string{"/tv2"}
		mu.Unlock()
		for _, id := range set.Sources() {
			if _, err := set.Probe(t.Context(), id); err != nil {
				t.Fatal(err)
			}
		}
		synctest.Wait()
		if got := set.MediaRoots(t.Context()); !slices.Equal(got, []string{"/media", "/tv2"}) {
			t.Errorf("MediaRoots after a good probe = %q, want [/media /tv2]", got)
		}
		if n := mapped.calls.Load(); n != 0 {
			t.Errorf("%d calls to the mapped source, want none: its folders are its mappings", n)
		}
	})
}

// A fill that learns the source lists no folders logs nothing: the
// source:<id> alert says so, and the save check asks for mappings.
func TestFillOfSourceWithoutFoldersQuiet(t *testing.T) {
	s := &script{caps: mediasource.Capabilities{Kinds: allCaps.Kinds}, folders: folders("/tv")}
	set, rec := oneSet(t, s, mediasource.Config{})
	if got := set.MediaRoots(t.Context()); len(got) != 0 {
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
		if got := prev.MediaRoots(t.Context()); !slices.Equal(got, []string{"/tv"}) {
			t.Fatalf("first Set roots %q, want [/tv]", got)
		}
		log, rec := capture.New()
		kinds := []mediasource.AdapterKind{scriptKind("script", s)}
		next, err := mediasource.NewSet(kinds, []mediasource.Config{{ID: "src", Type: "script"}}, mediasource.Deps{Logger: log}, sourcetest.OwnPlaces{})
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
		if got := next.MediaRoots(t.Context()); !slices.Equal(got, []string{"/tv"}) || rec.Len() != 0 {
			t.Errorf("after a failed refresh roots %q, logged %q; want the inherited [/tv] and nothing", got, rec.Messages())
		}
		mu.Lock()
		answer = folders("/tv2")
		mu.Unlock()
		if _, err := next.Probe(t.Context(), "src"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if got := next.MediaRoots(t.Context()); !slices.Equal(got, []string{"/tv2"}) {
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
