package mediaserver_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/keygate"
	"github.com/cplieger/subflux/internal/keygate/keygatetest"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/status"
)

// TestRefusedKeyIsNotSentAgain: a media server that refuses its key is not asked while
// the key waits, and the failure says so. One that is busy, or denies a call, is asked
// again.
func TestRefusedKeyIsNotSentAgain(t *testing.T) {
	for code, asked := range map[int]int{http.StatusUnauthorized: 1, http.StatusForbidden: 3, http.StatusServiceUnavailable: 3} {
		e, f, n := newEnv(t), &fake{}, 0
		e.keys = keygate.New(&keygatetest.Store{}, slog.New(slog.DiscardHandler))
		f.folders = func(context.Context) ([]mediaserver.Folder, error) {
			n++
			return nil, mediaserver.Classified(mediaserver.CauseStatus, code, true, errors.New("an answer"))
		}
		s := e.active(t, map[string]*fake{"plex": f}, nil, cfgToken("plex", "http://a", "a-key"))
		var err error
		for range 3 {
			err = s.Refresh(t.Context(), "plex", localMovie)
		}
		if waits := strings.Contains(serverErr(t, err).Error(), "waits before it sends it again"); n != asked || waits != (asked == 1) {
			t.Errorf("%d: asked %d times, then %v; want %d times", code, n, err, asked)
		}
	}
}

// TestAskKeepsAsking: a media server that refuses its key says so in its condition with
// the time of the next try, and is asked again then, also by the set that replaced the one
// that was told, until the key was refused three times.
func TestAskKeepsAsking(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, f, start := newEnv(t), &fake{}, time.Now()
		store := &keygatetest.Store{}
		e.keys = keygate.New(store, slog.New(slog.DiscardHandler))
		var mu sync.Mutex
		var at []time.Duration
		f.folders = func(context.Context) ([]mediaserver.Folder, error) {
			mu.Lock()
			defer mu.Unlock()
			at = append(at, time.Since(start))
			return nil, mediaserver.Classified(mediaserver.CauseStatus, http.StatusUnauthorized, true, errors.New("an answer"))
		}
		retry := func(want time.Duration) {
			t.Helper()
			synctest.Wait()
			snap, _ := e.st.Snapshot()
			if len(snap.Conditions) != 1 {
				t.Fatalf("after %v: %+v, want plex's condition", time.Since(start), snap.Conditions)
			}
			c := snap.Conditions[0]
			state, _ := c.Facts.Text(status.FactState)
			got, ok := c.Facts.Instant(status.FactRetryAt)
			if c.ID != "plex" || state != status.StateKeyRefused || ok != (want != 0) || ok && !got.Equal(start.Add(want)) {
				t.Errorf("after %v: %q until %v, want the key refused until %v", time.Since(start), state, got.Sub(start), want)
			}
		}
		adapters := map[string]*fake{"plex": f}
		s := e.active(t, adapters, nil, cfgToken("plex", "http://a", "a-key"))
		s.Ask("plex")
		s.Ask("plex")
		retry(5 * time.Minute)
		next := e.active(t, adapters, s, cfgToken("plex", "http://a", "a-key"), cfg("other", "http://b"))
		if err := s.Shutdown(t.Context()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(6 * time.Minute)
		retry(35 * time.Minute)
		time.Sleep(24 * time.Hour)
		retry(0)
		if want := []time.Duration{0, 5 * time.Minute, 35 * time.Minute}; !slices.Equal(at, want) {
			t.Errorf("asked at %v, want %v", at, want)
		}
		if err := next.Shutdown(t.Context()); err != nil {
			t.Fatal(err)
		}
	})
}

// TestUnreadKeyIsNoRefusedKey: while nobody can read whether the key was refused, it is not
// sent, and the condition does not say that the server refused it.
func TestUnreadKeyIsNoRefusedKey(t *testing.T) {
	e, f, store := newEnv(t), &fake{}, &keygatetest.Store{}
	store.Fail(errors.New("the store is gone"))
	e.keys = keygate.New(store, slog.New(slog.DiscardHandler))
	s := e.active(t, map[string]*fake{"plex": f}, nil, cfgToken("plex", "http://a", "a-key"))
	err := s.Ping(t.Context(), "plex")
	if text, _ := alert(e.st, "plex"); err == nil || !keygate.Waits(err) || text != status.StateUnreachable || f.folderReads() != 0 {
		t.Errorf("Ping = %v with the condition %q after %d requests, want it not sent and %q", err, text, f.folderReads(), status.StateUnreachable)
	}
}

// TestDeniedRefresh: a server that takes the key for its folders and not for a refresh
// refuses the refresh alone.
func TestDeniedRefresh(t *testing.T) {
	e, f, n := newEnv(t), &fake{}, 0
	e.keys = keygate.New(&keygatetest.Store{}, slog.New(slog.DiscardHandler))
	f.refresh = func(context.Context, mediaserver.Target) error {
		n++
		return mediaserver.Classified(mediaserver.CauseStatus, http.StatusUnauthorized, true, errors.New("an answer"))
	}
	s := e.active(t, map[string]*fake{"plex": f}, nil, cfgToken("plex", "http://a", "a-key"))
	for range 3 {
		if err := s.Refresh(t.Context(), "plex", localMovie); err == nil || keygate.Waits(err) {
			t.Errorf("Refresh = %v, want a failure that no key can repair", err)
		}
	}
	if err := s.Ping(t.Context(), "plex"); n != 3 || err != nil {
		t.Errorf("asked %d times, then its folders: %v; want 3 and no error", n, err)
	}
}
