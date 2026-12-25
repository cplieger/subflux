package animetosho_test

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/animemap"
	"github.com/cplieger/subflux/internal/provider/animetosho"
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

// funnelRig is a funnel over a fresh store and the status store it reports
// to.
type funnelRig struct {
	f  *providercalls.Funnel
	st *status.Store
}

func newFunnelRig(t *testing.T) *funnelRig {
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
	return &funnelRig{f: providercalls.NewFunnel(db, plainHasher{}, st, nil), st: st}
}

func (r *funnelRig) state() status.ProviderState {
	snap, _ := r.st.Snapshot()
	for _, p := range snap.Providers {
		if p.ID == string(animetosho.ID) {
			return p
		}
	}
	return status.ProviderState{}
}

func (r *funnelRig) alerted() bool {
	snap, _ := r.st.Snapshot()
	return slices.ContainsFunc(snap.Conditions, func(c health.Condition) bool {
		return c.Code == string(status.CodeProvider) && c.ID == string(animetosho.ID)
	})
}

// failUntil makes Interactive searches until tripped reports the funnel
// tripped, failing t if it never does or if a search before it returns
// anything but a DNS failure: the funnel's failure count is its own, so each
// search must reach it.
func failUntil(t *testing.T, ctx context.Context, b *providercalls.Binding, search func(context.Context) error, tripped func() bool) {
	t.Helper()
	for range 100 {
		err := b.Call(ctx, providercalls.Search, providercalls.Interactive, search)
		if f, ok := errors.AsType[*provider.Failure](err); !ok || f.Kind != provider.Transient || f.Cause != httpclient.CauseDNS {
			t.Fatalf("search: %v, want a transient DNS failure", err)
		}
		if tripped() {
			return
		}
	}
	t.Fatal("100 failed searches never tripped the funnel")
}

// animeQuery is a TVDB-keyed episode, so its search asks the anime map first.
func animeQuery(t *testing.T) provider.Query {
	return provider.Query{
		Kind: media.Episode, Titles: []string{"Show"}, External: media.ExternalIDs{TVDB: 100},
		Numbering: media.Numbering{Scheme: media.TVDB, Season: 1, Episode: 1}, Langs: []language.Tag{tag(t, "en")},
	}
}

func searchWith(a provider.Adapter, q provider.Query) func(context.Context) error {
	return func(ctx context.Context) error {
		_, err := a.Search(ctx, q)
		return err
	}
}

func TestProviderStateNamesDNSCause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newFunnelRig(t)
		ctx := providertest.Unresolvable(t.Context(), hosts...)
		a := providertest.Build(t, animetosho.NewEntry(animemap.New()), "")
		b := r.f.Bind(animetosho.ID, "", 0)
		q := animeQuery(t)
		q.External.TVDB = 0
		failUntil(t, ctx, b, searchWith(a, q), func() bool { return r.state().Health != status.OK })
		if s := r.state(); s.Reason != feedHost+" does not resolve" {
			t.Errorf("state %+v; want the DNS cause", s)
		}
	})
}

// TestAnimapAlertOutlivesFeedSuccess: a feed success clears the funnel's
// provider:animetosho, never the map's own condition.
func TestAnimapAlertOutlivesFeedSuccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newFunnelRig(t)
		ctx := providertest.Serve(t, t.Context(), http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.Host == ghHost {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			_, _ = w.Write([]byte("[]"))
		}), hosts...)
		down := providertest.Unresolvable(ctx, feedHost)
		e := animetosho.NewEntry(animemap.New())
		var (
			mu     sync.Mutex
			active bool
		)
		e.Data(func(a bool, _ time.Time) {
			mu.Lock()
			active = a
			mu.Unlock()
		})
		a := providertest.Build(t, e, "")
		b := r.f.Bind(animetosho.ID, "", 0)
		failUntil(t, down, b, searchWith(a, animeQuery(t)), r.alerted)
		if err := b.Call(ctx, providercalls.Search, providercalls.Interactive, searchWith(a, animeQuery(t))); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		defer mu.Unlock()
		if r.alerted() || !active {
			t.Errorf("provider alert %v, map condition active %v; want the first cleared and the second kept", r.alerted(), active)
		}
	})
}
