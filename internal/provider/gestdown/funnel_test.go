package gestdown_test

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/gestdown"
	"github.com/cplieger/subflux/internal/provider/providertest"
	"github.com/cplieger/subflux/internal/providercalls"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
)

// plainHasher fingerprints a credential as itself.
type plainHasher struct{}

func (plainHasher) Hash(_ context.Context, c string) (string, error) { return c, nil }
func (plainHasher) Verify(_ context.Context, fp, c string) (bool, error) {
	return fp == c, nil
}

// newFunnel is a funnel over a fresh store and status store.
func newFunnel(t *testing.T) *providercalls.Funnel {
	t.Helper()
	db, err := statedb.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st, err := status.New(t.Context(), statustest.NewMemPersister())
	if err != nil {
		t.Fatal(err)
	}
	return providercalls.NewFunnel(db, plainHasher{}, st, nil)
}

func TestGestdown423PausesOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sent atomic.Int64
		ctx := providertest.Serve(t, t.Context(), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			sent.Add(1)
			w.WriteHeader(http.StatusLocked)
		}), host)
		a := providertest.Build(t, gestdown.NewEntry(), "")
		q := provider.Query{
			Kind: media.Episode, External: media.ExternalIDs{TVDB: 81189},
			Numbering: media.Numbering{Scheme: media.TVDB, Season: 1, Episode: 1}, Langs: []language.Tag{tag(t, "en")},
		}
		search := func(ctx context.Context) error {
			_, err := a.Search(ctx, q)
			return err
		}
		b := newFunnel(t).Bind(gestdown.ID, "", 0)

		err := b.Call(ctx, providercalls.Search, providercalls.Interactive, search)
		if f, ok := errors.AsType[*provider.Failure](err); !ok || f.Kind != provider.RateLimited || sent.Load() != 1 {
			t.Fatalf("first call: err %v after %d requests, want RateLimited after 1", err, sent.Load())
		}
		err = b.Call(ctx, providercalls.Search, providercalls.Interactive, search)
		if _, ok := errors.AsType[*providercalls.BackoffError](err); !ok || sent.Load() != 1 {
			t.Errorf("second call: err %v after %d requests, want *BackoffError with none sent", err, sent.Load())
		}
	})
}
