package keygate_test

import (
	"errors"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/subflux/internal/keygate"
	"github.com/cplieger/subflux/internal/keygate/keygatetest"
)

type refused bool

func (refused) Error() string      { return "an answer" }
func (r refused) KeyRefused() bool { return bool(r) }

// TestRefusedKey: a refused key waits 5 minutes, then 30, and is then not sent any more,
// after a restart either, until somebody saves or tests it. What fails otherwise, and
// another server or key, counts for nothing.
func TestRefusedKey(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store, log, secret := &keygatetest.Store{}, slog.New(slog.DiscardHandler), masked.NewSecret("a-key")
		gates := keygate.New(store, log)
		bound := func(id string, key masked.Secret) *keygate.Key {
			t.Helper()
			k, err := gates.Key(t.Context(), "source", id, key)
			if err != nil {
				t.Fatal(err)
			}
			return k
		}
		ask := func(k *keygate.Key, answer error) (sent bool, err error) {
			err = k.Call(t.Context(), func() error { sent = true; return answer })
			return sent, err
		}
		waits := func(k *keygate.Key, until time.Duration) {
			t.Helper()
			sent, err := ask(k, nil)
			unsent, ok := errors.AsType[*keygate.NotSentError](err)
			if sent || !ok || unsent.Until.IsZero() != (until == 0) || until > 0 && time.Until(unsent.Until) != until || !k.RetryAt().Equal(unsent.Until) {
				t.Errorf("sent %v, %v, again at %v; want it to wait %v", sent, err, k.RetryAt(), until)
			}
		}
		k := bound("sonarr-b", secret)
		for range 10 {
			if sent, err := ask(k, refused(false)); !sent || !errors.Is(err, refused(false)) {
				t.Fatalf("another fault: sent %v, %v", sent, err)
			}
		}
		for _, wait := range []time.Duration{5 * time.Minute, 30 * time.Minute} {
			if _, err := ask(k, refused(true)); !errors.Is(err, refused(true)) {
				t.Fatalf("the refusal itself = %v", err)
			}
			waits(k, wait)
			if sent, err := ask(bound("sonarr", secret), nil); !sent || err != nil {
				t.Errorf("another server: sent %v, %v", sent, err)
			}
			time.Sleep(wait)
		}
		_, _ = ask(k, refused(true))
		waits(k, 0)
		time.Sleep(1000 * time.Hour)
		waits(k, 0)
		if sent, err := ask(bound("sonarr-b", masked.NewSecret("a-new-key")), nil); !sent || err != nil {
			t.Errorf("another key: sent %v, %v", sent, err)
		}

		gates = keygate.New(store, log)
		k = bound("sonarr-b", secret)
		waits(k, 0)
		if err := gates.Forget(t.Context(), "source", "sonarr-b", secret); err != nil {
			t.Fatal(err)
		}
		if sent, err := ask(k, nil); !sent || err != nil {
			t.Errorf("after a save: sent %v, %v", sent, err)
		}
		if kept, _ := store.Disables(t.Context(), "server/source/sonarr:b"); len(kept) != 0 {
			t.Errorf("%d records are left", len(kept))
		}
		store.Fail(errors.New("the store is gone"))
		k = bound("sonarr-c", secret)
		sent, err := ask(k, nil)
		if unsent, ok := errors.AsType[*keygate.NotSentError](err); sent || !ok || !unsent.Unread {
			t.Errorf("with a store nobody can read: sent %v, %v; want it said", sent, err)
		}
	})
}

// TestNoGates: without gates every call goes out.
func TestNoGates(t *testing.T) {
	var gates *keygate.Gates
	k, err := gates.Key(t.Context(), "source", "a", masked.NewSecret("a-key"))
	if err != nil || k != nil || !k.RetryAt().IsZero() {
		t.Errorf("a key without gates = %v, %v", k, err)
	}
	for range 5 {
		if err := k.Call(t.Context(), func() error { return refused(true) }); !errors.Is(err, refused(true)) {
			t.Errorf("Call = %v", err)
		}
	}
	if err := gates.Forget(t.Context(), "source", "a", masked.NewSecret("a-key")); err != nil {
		t.Error(err)
	}
}
