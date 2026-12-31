package mediasource_test

import (
	"errors"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/subflux/internal/keygate"
	"github.com/cplieger/subflux/internal/keygate/keygatetest"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
)

// TestRefusedKeyIsNotSentAgain: a source that refuses its key is not asked while the key
// waits, and each call says so and until when. Its other failures stop nothing.
func TestRefusedKeyIsNotSentAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := sourcetest.NewFake(&sourcetest.Library{}, mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Movie: {}}})
		f.Fail("Probe", &mediasource.SourceError{Cause: mediasource.Unauthorized, Err: errors.New("401")})
		deps := mediasource.Deps{Logger: slog.New(slog.DiscardHandler), Keys: keygate.New(&keygatetest.Store{}, slog.New(slog.DiscardHandler))}
		cfgs := []mediasource.Config{{ID: "films", Type: "fake", APIKey: masked.NewSecret("a-key")}}
		set, err := mediasource.NewSet([]mediasource.AdapterKind{sourcetest.FakeKind("fake", f)}, cfgs, deps, sourcetest.TVDBPlaces())
		if err != nil {
			t.Fatal(err)
		}
		defer set.Close()
		synctest.Wait() // the first probe
		until := time.Now().Add(5 * time.Minute)
		f.Fail("Probe", nil)
		refused := func(what string, err error) {
			t.Helper()
			se, ok := errors.AsType[*mediasource.SourceError](err)
			_, unsent := errors.AsType[*keygate.NotSentError](err)
			if !ok || !unsent || se.Cause != mediasource.Unauthorized || !se.RetryAt.Equal(until) || se.Detail == "" {
				t.Errorf("%s = %+v, want the key not sent until %v", what, err, until)
			}
		}
		_, err = set.Probe(t.Context(), "films")
		refused("Probe", err)
		refused("Rescan", set.Rescan(t.Context(), "films", mediasource.NativeRef{ID: "1", Kind: media.Movie}))
		time.Sleep(5 * time.Minute)
		if _, err := set.Probe(t.Context(), "films"); err != nil {
			t.Errorf("Probe after the wait = %v", err)
		}
		f.Fail("Probe", &mediasource.SourceError{Cause: mediasource.Unreachable, Err: errors.New("down")})
		for range 5 {
			if _, err := set.Probe(t.Context(), "films"); causeOf(t, err) != mediasource.Unreachable {
				t.Fatalf("Probe of one that is down = %v", err)
			}
		}
	})
}
