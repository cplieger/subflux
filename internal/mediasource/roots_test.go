package mediasource_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/slogx/capture"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
	"go.yaml.in/yaml/v4"
)

var errDown = errors.New("connection refused")

func failingFolders(context.Context) ([]string, error) {
	return nil, &mediasource.SourceError{Cause: mediasource.Unreachable, Err: errDown}
}

func folders(f ...string) func(context.Context) ([]string, error) {
	return func(context.Context) ([]string, error) { return f, nil }
}

// arrValues decodes an entry's url and api_key by scriptKind's schema.
func arrValues(t *testing.T, url, key string) formschema.Values {
	t.Helper()
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte("url: "+url+"\napi_key: "+key+"\n"), &doc); err != nil {
		t.Fatal(err)
	}
	vals, errs := scriptKind("script", nil).Schema.Decode(doc.Content[0])
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	return vals
}

// rebuild builds a Set of src (script s) and other (a script with no
// capabilities beyond listing), as app does after a Save.
func rebuild(t *testing.T, s *script, src mediasource.Config) *mediasource.Set {
	t.Helper()
	src.ID, src.Type = "src", "script"
	other := mediasource.Config{ID: "other", Type: "other"}
	kinds := []mediasource.AdapterKind{scriptKind("script", s), scriptKind("other", &script{caps: allCaps})}
	log, _ := capture.New()
	set, err := mediasource.NewSet(kinds, []mediasource.Config{src, other}, mediasource.Deps{Logger: log}, sourcetest.TVDBPlaces())
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func TestMediaRootsInheritedAcrossRebuild(t *testing.T) {
	cfg := mediasource.Config{Values: arrValues(t, "http://sonarr:8989", "k1")}
	prev := rebuild(t, &script{caps: allCaps, folders: folders("/tv")}, cfg)
	if got := rootsOnly(prev.MediaRoots(t.Context())); !slices.Equal(got, []string{"/tv"}) {
		t.Fatalf("first Set roots %q, want [/tv]", got)
	}
	next := rebuild(t, &script{caps: allCaps, folders: failingFolders}, cfg)
	next.Inherit(prev, nil)
	if got := rootsOnly(next.MediaRoots(t.Context())); !slices.Equal(got, []string{"/tv"}) {
		t.Errorf("rebuilt Set roots %q with Folders failing, want the inherited [/tv]", got)
	}
	next.Inherit(nil, nil)
}

func TestMediaRootsCoalescedFill(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int64
		release := make(chan struct{})
		s := &script{caps: allCaps, folders: func(ctx context.Context) ([]string, error) {
			calls.Add(1)
			select {
			case <-release:
				return []string{"/tv"}, nil
			case <-ctx.Done():
				return nil, &mediasource.SourceError{Cause: mediasource.Unreachable, Err: ctx.Err()}
			}
		}}
		set, _ := oneSet(t, s, mediasource.Config{})
		first, cancel := context.WithCancel(t.Context())
		firstDone := make(chan []string)
		go func() { firstDone <- rootsOnly(set.MediaRoots(first)) }()
		synctest.Wait()
		var wg sync.WaitGroup
		got := make([][]string, 19)
		for i := range got {
			wg.Go(func() { got[i] = rootsOnly(set.MediaRoots(t.Context())) })
		}
		synctest.Wait()
		cancel()
		if r := <-firstDone; len(r) != 0 {
			t.Errorf("cancelled first caller got %q, want nothing", r)
		}
		close(release)
		wg.Wait()
		for i, r := range got {
			if !slices.Equal(r, []string{"/tv"}) {
				t.Errorf("caller %d got %q, want [/tv]", i+1, r)
			}
		}
		if n := calls.Load(); n != 1 {
			t.Errorf("%d Folders calls, want one fill for every caller", n)
		}
	})
}

// instanced answers a good probe of allCaps naming instance.
func instanced(instance string) func(context.Context) (mediasource.Probe, error) {
	return func(context.Context) (mediasource.Probe, error) {
		return mediasource.Probe{Version: "1", Instance: instance, Capabilities: allCaps}, nil
	}
}

// A held answer is the old connection's, so the first probe that settles it
// reads the folders once and serves the new answer.
func TestHeldRootsRereadOnSettle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := mediasource.Config{Values: arrValues(t, "http://sonarr:8989", "k1")}
		prev := rebuild(t, &script{caps: allCaps, answer: instanced("i1"), folders: folders("/tv")}, cfg)
		defer prev.Close()
		if got := rootsOnly(prev.MediaRoots(t.Context())); !slices.Equal(got, []string{"/tv"}) {
			t.Fatalf("old MediaRoots = %q, want [/tv]", got)
		}
		var reads atomic.Int64
		rekeyed := cfg
		rekeyed.Values = arrValues(t, "http://sonarr:8989", "k2")
		next := rebuild(t, &script{caps: allCaps, answer: instanced("i1"), folders: func(context.Context) ([]string, error) {
			reads.Add(1)
			return []string{"/tv2"}, nil
		}}, rekeyed)
		defer next.Close()
		next.Inherit(prev, nil)
		synctest.Wait()
		if got := rootsOnly(next.MediaRoots(t.Context())); !slices.Equal(got, []string{"/tv2"}) || reads.Load() != 1 {
			t.Errorf("MediaRoots = %q after %d reads, want [/tv2] after 1: the settling probe rereads a held answer", got, reads.Load())
		}
	})
}

func TestInheritAcrossKeyOnlyEdit(t *testing.T) {
	cfg := mediasource.Config{Values: arrValues(t, "http://sonarr:8989", "k1"), ExcludeTags: []string{"no-subflux"}}
	up := &script{caps: allCaps, answer: instanced("i1"), folders: folders("/tv"), tags: func(context.Context) (map[mediasource.TagRef]string, error) {
		return map[mediasource.TagRef]string{"1": "no-subflux"}, nil
	}}
	prev := rebuild(t, up, cfg)
	if err := prev.Items(t.Context(), "src", allKinds, (&walkLog{}).yield, (&walkLog{}).reports()); err != nil {
		t.Fatal(err)
	}
	if got := rootsOnly(prev.MediaRoots(t.Context())); !slices.Equal(got, []string{"/tv"}) {
		t.Fatalf("roots %q, want [/tv]", got)
	}
	down := func(instance string) *script {
		return &script{caps: allCaps, answer: instanced(instance), folders: failingFolders, tags: func(context.Context) (map[mediasource.TagRef]string, error) {
			return nil, &mediasource.SourceError{Cause: mediasource.Unreachable, Err: errDown}
		}, root: func(context.Context, mediasource.NativeRef) (mediasource.Root, []mediasource.Item, bool, error) {
			return mediasource.Root{Native: series("1"), Unidentified: mediasource.ReasonNoID}, nil, true, nil
		}}
	}
	rekeyed := cfg
	rekeyed.Values = arrValues(t, "http://sonarr:8989", "k2")
	t.Run("an api_key edit answering the same instance keeps both caches", func(t *testing.T) {
		next := rebuild(t, down("i1"), rekeyed)
		next.Inherit(prev, nil)
		if got := rootsOnly(next.MediaRoots(t.Context())); !slices.Equal(got, []string{"/tv"}) {
			t.Errorf("roots %q, want the inherited [/tv]", got)
		}
		if _, _, _, err := next.Root(t.Context(), "src", series("1")); err != nil {
			t.Errorf("Root = %v, want the inherited tag cache to answer", err)
		}
	})
	for name, instance := range map[string]string{"another instance": "i2", "no instance": ""} {
		t.Run("an api_key edit answering "+name+" drops both", func(t *testing.T) {
			next := rebuild(t, down(instance), rekeyed)
			next.Inherit(prev, nil)
			if got := rootsOnly(next.MediaRoots(t.Context())); len(got) != 0 {
				t.Errorf("roots %q, want none: the re-probe proved no continuity", got)
			}
			if _, _, _, err := next.Root(t.Context(), "src", series("1")); err == nil {
				t.Error("Root = nil, want the failed tag read: the caches were not proven the instance's")
			}
		})
	}
	t.Run("a rekeyed entry probed before Inherit is judged at once", func(t *testing.T) {
		next := rebuild(t, down("i1"), rekeyed)
		if _, err := next.Probe(t.Context(), "src"); err != nil {
			t.Fatal(err)
		}
		next.Inherit(prev, nil)
		if got := rootsOnly(next.MediaRoots(t.Context())); !slices.Equal(got, []string{"/tv"}) {
			t.Errorf("roots %q, want the inherited [/tv]", got)
		}
	})
	t.Run("a bumped key edit drops both", func(t *testing.T) {
		next := rebuild(t, down("i1"), rekeyed)
		next.Inherit(prev, []media.SourceID{"src"})
		if got := rootsOnly(next.MediaRoots(t.Context())); len(got) != 0 {
			t.Errorf("roots %q, want none: a bumped scope proves no continuity", got)
		}
		if _, _, _, err := next.Root(t.Context(), "src", series("1")); err == nil {
			t.Error("Root = nil, want the failed tag read: a bumped entry inherits no tag cache")
		}
	})
	t.Run("a scope field edit drops both", func(t *testing.T) {
		moved := cfg
		moved.ExcludeTags = []string{"no-subflux", "kids"}
		next := rebuild(t, down("i1"), moved)
		next.Inherit(prev, nil)
		if got := rootsOnly(next.MediaRoots(t.Context())); len(got) != 0 {
			t.Errorf("roots %q, want none: a scope field may select other data", got)
		}
		if _, _, _, err := next.Root(t.Context(), "src", series("1")); err == nil {
			t.Error("Root = nil, want the failed tag read: the tag cache is not inherited across a scope edit")
		}
	})
}

func TestMediaRootsFromMappingsAndFolders(t *testing.T) {
	kinds := []mediasource.AdapterKind{
		scriptKind("mapped", &script{caps: allCaps, folders: folders("/ignored")}),
		scriptKind("unmapped", &script{caps: allCaps, folders: folders("/tv", "/m1")}),
	}
	cfgs := []mediasource.Config{
		{ID: "a", Type: "mapped", PathMappings: []mediasource.PathMapping{{From: "/x", To: "/m2"}, {From: "/y", To: "/m1"}}},
		{ID: "b", Type: "unmapped"},
	}
	set, err := mediasource.NewSet(kinds, cfgs, mediasource.Deps{}, sourcetest.TVDBPlaces())
	if err != nil {
		t.Fatal(err)
	}
	if got := rootsOnly(set.MediaRoots(t.Context())); !slices.Equal(got, []string{"/m1", "/m2", "/tv"}) {
		t.Errorf("MediaRoots = %q, want [/m1 /m2 /tv]", got)
	}
}

func TestMediaRootsAfterFailedRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		answer := folders("/tv")
		s := &script{caps: allCaps, folders: func(ctx context.Context) ([]string, error) {
			mu.Lock()
			defer mu.Unlock()
			return answer(ctx)
		}}
		set, rec := oneSet(t, s, mediasource.Config{})
		if got := rootsOnly(set.MediaRoots(t.Context())); !slices.Equal(got, []string{"/tv"}) {
			t.Fatalf("roots %q, want [/tv]", got)
		}
		refresh := func(f func(context.Context) ([]string, error)) {
			mu.Lock()
			answer = f
			mu.Unlock()
			time.Sleep(5 * time.Minute)
			if _, err := set.Probe(t.Context(), "src"); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
		}
		refresh(failingFolders)
		if got, unknown := set.MediaRoots(t.Context()); !slices.Equal(got, []string{"/tv"}) || len(unknown) != 0 {
			t.Errorf("roots %q, unknown %q after a failed refresh, want the last answer [/tv] and none", got, unknown)
		}
		refresh(folders("/tv2"))
		if got := rootsOnly(set.MediaRoots(t.Context())); !slices.Equal(got, []string{"/tv2"}) {
			t.Errorf("roots after a good refresh %q, want [/tv2]", got)
		}
		if rec.Len() != 0 {
			t.Errorf("logged %q, want nothing", rec.Messages())
		}
	})
}

func TestMediaRootsFailedFillRootless(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &script{caps: allCaps, folders: failingFolders}
		set, rec := oneSet(t, s, mediasource.Config{})
		// The first probe answering after the fill would refresh it.
		synctest.Wait()
		for range 2 {
			if got, unknown := set.MediaRoots(t.Context()); len(got) != 0 || !slices.Equal(unknown, []media.SourceID{"src"}) {
				t.Errorf("roots %q, unknown %q after a failed fill, want none and [src]", got, unknown)
			}
		}
		if n := s.calls.Load(); n != 1 {
			t.Errorf("%d Folders calls, want the one fill per Set", n)
		}
		if rec.Count("folders unread") != 1 {
			t.Errorf("WARNs %q, want one for the failed fill", rec.Messages())
		}
	})
}

func TestCloseJoinsFill(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cancelled, release := make(chan struct{}), make(chan struct{})
		var exited atomic.Bool
		s := &script{caps: allCaps, folders: func(ctx context.Context) ([]string, error) {
			defer exited.Store(true)
			<-ctx.Done()
			close(cancelled)
			<-release
			return nil, &mediasource.SourceError{Cause: mediasource.Unreachable, Err: ctx.Err()}
		}}
		set, rec := oneSet(t, s, mediasource.Config{})
		answered := make(chan []string)
		go func() { answered <- rootsOnly(set.MediaRoots(t.Context())) }()
		synctest.Wait()
		if exited.Load() {
			t.Fatal("the fill returned before Close; the test holds nothing")
		}
		start := time.Now()
		closed := make(chan struct{})
		go func() {
			set.Close()
			close(closed)
		}()
		<-cancelled
		if waited := time.Since(start); waited != 0 {
			t.Errorf("the fill saw its end %v after Close began, want at once rather than at its deadline", waited)
		}
		synctest.Wait()
		select {
		case <-closed:
			t.Error("Close returned while the fill was still running")
		default:
		}
		close(release)
		<-closed
		if !exited.Load() {
			t.Error("Close returned before the fill did")
		}
		if got := <-answered; len(got) != 0 {
			t.Errorf("the caller waiting on the closed fill got %q, want nothing", got)
		}
		if rec.Len() != 0 {
			t.Errorf("logged %q at Close, want nothing: a closed Set's fill is not unread", rec.Messages())
		}
	})
}

func TestClosedSetStartsNoFill(t *testing.T) {
	s := &script{caps: allCaps, folders: folders("/tv")}
	set, rec := oneSet(t, s, mediasource.Config{})
	set.Close()
	if got := rootsOnly(set.MediaRoots(t.Context())); len(got) != 0 {
		t.Errorf("a closed Set with no roots read answered %q, want nothing", got)
	}
	if n := s.calls.Load(); n != 0 {
		t.Errorf("%d Folders calls after Close, want none", n)
	}
	if mediasource.ReadStarted(set, "src") {
		t.Error("MediaRoots on a closed Set started a folder read")
	}
	if n := rec.Count("folders unread"); n != 0 {
		t.Errorf("logged %q after Close, want nothing: a closed Set starts no fill to fail", rec.Messages())
	}
	mapped, _ := oneSet(t, &script{caps: allCaps}, mediasource.Config{PathMappings: []mediasource.PathMapping{{From: "/tv", To: "/media/tv"}}})
	mapped.Close()
	if got := rootsOnly(mapped.MediaRoots(t.Context())); !slices.Equal(got, []string{"/media/tv"}) {
		t.Errorf("a closed Set's mapped roots %q, want [/media/tv]", got)
	}
}

func TestMediaRootsWithoutFolders(t *testing.T) {
	bare := mediasource.Capabilities{Kinds: allCaps.Kinds}
	kinds := []mediasource.AdapterKind{
		scriptKind("bare", &script{caps: bare, folders: folders("/tv")}),
		scriptKind("full", &script{caps: allCaps, folders: folders("/films")}),
	}
	cfgs := []mediasource.Config{
		{ID: "unmapped", Type: "bare"},
		{ID: "mapped", Type: "bare", PathMappings: []mediasource.PathMapping{{From: "/x", To: "/anime"}}},
		{ID: "full", Type: "full"},
	}
	set, err := mediasource.NewSet(kinds, cfgs, mediasource.Deps{}, sourcetest.TVDBPlaces())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(set.Close)
	if _, err := set.Probe(t.Context(), "unmapped"); err != nil {
		t.Fatal(err)
	}
	got, unknown := set.MediaRoots(t.Context())
	if !slices.Equal(got, []string{"/anime", "/films"}) {
		t.Errorf("MediaRoots = %q, want [/anime /films]: an unmapped source listing no folders contributes none", got)
	}
	if len(unknown) != 0 {
		t.Errorf("unknown %q, want none: a probe listing no folders answers that the source has none", unknown)
	}
}

// An edit to another source rebuilds every adapter; an entry it left alone
// keeps its last good probe while it is down.
func TestInheritKeepsLastGoodProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := mediasource.Config{Values: arrValues(t, "http://sonarr:8989", "k1")}
		prev := rebuild(t, &script{caps: allCaps, answer: instanced("i1")}, cfg)
		defer prev.Close()
		synctest.Wait()
		down := &script{caps: allCaps, probe: func(context.Context) error {
			return &mediasource.SourceError{Cause: mediasource.Unreachable, Err: errDown}
		}}
		next := rebuild(t, down, cfg)
		defer next.Close()
		next.Inherit(prev, nil)
		synctest.Wait()
		snap, err := next.Snapshot("src")
		if err != nil || !snap.Probed || snap.Probe.Instance != "i1" || causeOf(t, snap.Err) != mediasource.Unreachable {
			t.Errorf("snapshot of the untouched entry = %+v %v, want the inherited probe of i1 with the new probe's error", snap, err)
		}
		bumped := rebuild(t, down, cfg)
		defer bumped.Close()
		bumped.Inherit(prev, []media.SourceID{"src"})
		synctest.Wait()
		if snap, _ := bumped.Snapshot("src"); snap.Probed {
			t.Errorf("snapshot of a bumped entry = %+v, want unprobed", snap)
		}
	})
}
