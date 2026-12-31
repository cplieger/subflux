package mediasource_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// heard is what a Watch caller was handed.
type heard struct {
	hints []mediasource.Hint
	ready int
}

func (h *heard) watch(ctx context.Context, set *mediasource.Set) error {
	return set.Watch(ctx, "src", func() { h.ready++ }, func(x mediasource.Hint) { h.hints = append(h.hints, x) })
}

func movie(id string) mediasource.NativeRef {
	return mediasource.NativeRef{ID: mediasource.NativeID(id), Kind: media.Movie}
}

// The Set passes a stream's checked hints on in order, each root a copy
// the adapter cannot change afterwards, and ready once however often the
// adapter calls it.
func TestWatchPassesCheckedHints(t *testing.T) {
	s := &script{caps: allCaps}
	s.watch = func(_ context.Context, ready func(), emit func(mediasource.Hint)) error {
		ready()
		ready()
		ref := series("1")
		emit(mediasource.Hint{Root: &ref})
		ref = movie("2")
		emit(mediasource.Hint{Gap: true})
		emit(mediasource.Hint{Root: &ref})
		ref.ID = "9"
		return nil
	}
	set, _ := oneSet(t, s, mediasource.Config{})
	var h heard
	if err := h.watch(t.Context(), set); err != nil {
		t.Fatalf("Watch = %v, want nil once the stream ends", err)
	}
	if h.ready != 1 {
		t.Errorf("ready called %d times, want once", h.ready)
	}
	var got []string
	for _, x := range h.hints {
		switch {
		case x.Gap && x.Root == nil:
			got = append(got, "gap")
		case x.Root != nil && !x.Gap:
			k, _ := x.Root.Kind.MarshalText()
			got = append(got, string(k)+":"+string(x.Root.ID))
		default:
			got = append(got, "malformed")
		}
	}
	if want := []string{"episode:1", "gap", "movie:2"}; !slices.Equal(got, want) {
		t.Errorf("hints %v, want %v", got, want)
	}
}

// echoedKey is the entry's credential in the tests whose source echoes it,
// all digits so an id may.
const echoedKey = "12345678"

// A hint the Set cannot vouch for ends the stream as Protocol, its text
// naming no root id: the adapter's context ends at once and neither it nor
// any later hint is passed on.
func TestWatchRefusesBadHint(t *testing.T) {
	bad := mediasource.NativeRef{ID: "not an id", Kind: media.Episode}
	ep := series("1")
	for name, c := range map[string]mediasource.Hint{
		"an id outside the rule":         {Root: &bad},
		"a kind the source cannot serve": {Root: new(movie(echoedKey))},
		"a root and a gap":               {Root: &ep, Gap: true},
		"neither a root nor a gap":       {},
	} {
		t.Run(name, func(t *testing.T) {
			s := &script{caps: mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Episode: {}}, Events: true}}
			var cut atomic.Bool
			s.watch = func(ctx context.Context, ready func(), emit func(mediasource.Hint)) error {
				ready()
				emit(mediasource.Hint{Root: &ep})
				emit(c)
				cut.Store(ctx.Err() != nil)
				emit(mediasource.Hint{Gap: true})
				<-ctx.Done()
				return &mediasource.SourceError{Cause: mediasource.Unreachable, Err: ctx.Err()}
			}
			set, _ := oneSet(t, s, mediasource.Config{URL: "http://sonarr:8989", APIKey: masked.NewSecret(echoedKey)})
			var h heard
			err := h.watch(t.Context(), set)
			se, ok := errors.AsType[*mediasource.SourceError](err)
			if !ok || se.Cause != mediasource.Protocol || se.Op != "Watch" || se.Source != "src" {
				t.Fatalf("Watch = %v, want the source's Protocol answer to Watch", err)
			}
			if line := errtext.Line(err); strings.Contains(line, echoedKey) {
				t.Errorf("the refusal reads %q, naming the hint's id", line)
			}
			if !cut.Load() {
				t.Error("the adapter's context did not end at the refused hint")
			}
			if len(h.hints) != 1 || h.hints[0].Root == nil || *h.hints[0].Root != ep {
				t.Errorf("hints %+v, want only the one before the refusal", h.hints)
			}
		})
	}
}

// An adapter calling ready or emit after its Watch returned reaches no
// caller.
func TestWatchSilentAfterReturn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		returned := make(chan struct{})
		s := &script{caps: allCaps}
		s.watch = func(_ context.Context, ready func(), emit func(mediasource.Hint)) error {
			go func() {
				<-returned
				ready()
				emit(mediasource.Hint{Gap: true})
			}()
			return nil
		}
		set, _ := oneSet(t, s, mediasource.Config{})
		var h heard
		if err := h.watch(t.Context(), set); err != nil {
			t.Fatal(err)
		}
		close(returned)
		synctest.Wait()
		if h.ready != 0 || len(h.hints) != 0 {
			t.Errorf("after Watch returned the caller heard ready %d times and %d hints, want nothing", h.ready, len(h.hints))
		}
	})
}

// Closing the Set ends its streams with no error, since the source said
// nothing; the caller's own cancellation is its context's error.
func TestWatchEnds(t *testing.T) {
	blocking := func(ctx context.Context, ready func(), _ func(mediasource.Hint)) error {
		ready()
		<-ctx.Done()
		return &mediasource.SourceError{Cause: mediasource.Unreachable, Err: ctx.Err()}
	}
	t.Run("the Set closes", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			set, _ := oneSet(t, &script{caps: allCaps, watch: blocking}, mediasource.Config{})
			done := make(chan error, 1)
			go func() { done <- set.Watch(t.Context(), "src", func() {}, func(mediasource.Hint) {}) }()
			synctest.Wait()
			set.Close()
			if err := <-done; err != nil {
				t.Errorf("Watch = %v after the Set closed, want nil", err)
			}
		})
	})
	t.Run("the caller cancels", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			set, _ := oneSet(t, &script{caps: allCaps, watch: blocking}, mediasource.Config{})
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { done <- set.Watch(ctx, "src", func() {}, func(mediasource.Hint) {}) }()
			synctest.Wait()
			cancel()
			err := <-done
			if _, isSource := errors.AsType[*mediasource.SourceError](err); isSource || !errors.Is(err, context.Canceled) {
				t.Errorf("Watch = %v after the caller cancelled, want context.Canceled", err)
			}
		})
	})
	t.Run("the adapter calls back after the caller cancels", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &script{caps: allCaps, watch: func(ctx context.Context, ready func(), emit func(mediasource.Hint)) error {
				<-ctx.Done()
				ready()
				emit(mediasource.Hint{Gap: true})
				return &mediasource.SourceError{Cause: mediasource.Unreachable, Err: ctx.Err()}
			}}
			set, _ := oneSet(t, s, mediasource.Config{})
			ctx, cancel := context.WithCancel(t.Context())
			var h heard
			done := make(chan error, 1)
			go func() { done <- h.watch(ctx, set) }()
			synctest.Wait()
			cancel()
			<-done
			if h.ready != 0 || len(h.hints) != 0 {
				t.Errorf("after the caller cancelled it heard ready %d times and %d hints, want nothing", h.ready, len(h.hints))
			}
		})
	})
	t.Run("the source's error echoes the credential", func(t *testing.T) {
		s := &script{caps: allCaps, watch: func(context.Context, func(), func(mediasource.Hint)) error {
			return &mediasource.SourceError{Cause: mediasource.Protocol, Err: errtext.Errorf("frame for root %s refused", errtext.Numeric(echoedKey))}
		}}
		set, _ := oneSet(t, s, mediasource.Config{URL: "http://sonarr:8989", APIKey: masked.NewSecret(echoedKey)})
		err := set.Watch(t.Context(), "src", func() {}, func(mediasource.Hint) {})
		line := errtext.Line(err)
		if se, ok := errors.AsType[*mediasource.SourceError](err); !ok || se.Cause != mediasource.Protocol || strings.Contains(line, echoedKey) || !strings.Contains(line, "[redacted]") {
			t.Errorf("Watch = %q, want the source's Protocol answer with the credential redacted", line)
		}
	})
	t.Run("the source refuses", func(t *testing.T) {
		s := &script{caps: allCaps, watch: func(context.Context, func(), func(mediasource.Hint)) error {
			return &mediasource.SourceError{Cause: mediasource.Unauthorized}
		}}
		set, _ := oneSet(t, s, mediasource.Config{})
		err := set.Watch(t.Context(), "src", func() {}, func(mediasource.Hint) {})
		if se, ok := errors.AsType[*mediasource.SourceError](err); !ok || se.Cause != mediasource.Unauthorized || se.Op != "Watch" || se.Source != "src" {
			t.Errorf("Watch = %v, want the source's Unauthorized answer to Watch", err)
		}
	})
}
