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
// the key waits, and the failure says so. A server that is busy is asked again.
func TestRefusedKeyIsNotSentAgain(t *testing.T) {
	for code, asked := range map[int]int{http.StatusUnauthorized: 1, http.StatusForbidden: 1, http.StatusServiceUnavailable: 3} {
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
