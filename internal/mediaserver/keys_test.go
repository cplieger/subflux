package mediaserver_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/cplieger/subflux/internal/keygate"
	"github.com/cplieger/subflux/internal/keygate/keygatetest"
	"github.com/cplieger/subflux/internal/mediaserver"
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
