package tmdbcatalogue

import (
	"context"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/go/ssrf/v2"
)

// hung is a TMDB that never answers, failing a request once its context ends.
type hung struct{}

func (hung) RoundTrip(r *http.Request) (*http.Response, error) {
	<-r.Context().Done()
	return nil, r.Context().Err()
}

// countingResolver answers addr and counts the lookups it was asked.
type countingResolver struct {
	n    *atomic.Int32
	addr netip.Addr
}

func (r countingResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	r.n.Add(1)
	return []netip.Addr{r.addr}, nil
}

func TestTokenTest(t *testing.T) {
	t.Run("an accepted token is connected", func(t *testing.T) {
		f := &FakeTMDB{}
		f.Status = http.StatusOK
		ok, msg, err := NewOver(f, token).test(t.Context())
		if !ok || msg != "connected" || err != nil {
			t.Errorf("test = %v, %q, %v; want true, connected, nil", ok, msg, err)
		}
		reqs := f.Set(func(*FakeTMDB) {})
		if len(reqs) != 1 {
			t.Fatalf("%d requests, want 1", len(reqs))
		}
		r := reqs[0]
		if r.Method != http.MethodGet || r.URL.String() != origin+"/3/authentication" || r.Header.Get("Authorization") != "Bearer "+token {
			t.Errorf("request %s %s, Authorization %q; want GET %s/3/authentication with the bearer", r.Method, r.URL, r.Header.Get("Authorization"), origin)
		}
	})
	t.Run("a refused token is not ok", func(t *testing.T) {
		f := &FakeTMDB{Status: http.StatusUnauthorized}
		ok, msg, err := NewOver(f, token).test(t.Context())
		if ok || msg != "TMDB refused the token" || err != nil {
			t.Errorf("test = %v, %q, %v; want false, TMDB refused the token, nil", ok, msg, err)
		}
	})
	t.Run("an outage is not ok", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := &FakeTMDB{Status: http.StatusServiceUnavailable}
			ok, msg, err := NewOver(f, token).test(t.Context())
			if ok || msg != "could not reach TMDB: HTTP 503" || err != nil {
				t.Errorf("test = %v, %q, %v; want false, could not reach TMDB: HTTP 503, nil", ok, msg, err)
			}
			if n := len(f.Set(func(*FakeTMDB) {})); n != maxAttempts {
				t.Errorf("%d requests, want %d", n, maxAttempts)
			}
		})
	})
	t.Run("a hung TMDB is unreached after the budget", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := NewOver(hung{}, token)
			start := time.Now()
			ok, msg, err := r.test(t.Context())
			if ok || !strings.HasPrefix(msg, "could not reach TMDB: ") || err != nil || time.Since(start) != testBudget {
				t.Errorf("test = %v, %q, %v after %v; want false, could not reach TMDB, nil after %v", ok, msg, err, time.Since(start), testBudget)
			}
		})
	})
	t.Run("a caller's ended context is an error", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			ok, msg, err := NewOver(hung{}, token).test(ctx)
			if ok || msg != "" || err == nil {
				t.Errorf("test = %v, %q, %v; want false, empty, an error", ok, msg, err)
			}
		})
	})
	t.Run("Test dials only for a token", func(t *testing.T) {
		var lookups atomic.Int32
		saved := transportOptions
		t.Cleanup(func() { transportOptions = saved })
		transportOptions = []ssrf.TransportOption{ssrf.WithResolver(countingResolver{n: &lookups, addr: netip.MustParseAddr("127.0.0.1")})}
		ok, msg, err := Test(t.Context(), nil, nil, Config{}, nil)
		if !ok || msg != "no token to check" || err != nil || lookups.Load() != 0 {
			t.Errorf("Test without a token = %v, %q, %v after %d lookups; want true, no token to check, nil, none", ok, msg, err, lookups.Load())
		}
		cfg, errs := ParseConfig(sectionNode(t, "tmdb_token: "+token+"\n"))
		if len(errs) > 0 {
			t.Fatal(errs)
		}
		ok, msg, err = Test(t.Context(), nil, nil, cfg, nil)
		if ok || !strings.HasPrefix(msg, "could not reach TMDB: ") || strings.Contains(msg, token) || err != nil || lookups.Load() == 0 {
			t.Errorf("Test of a private address = %v, %q, %v after %d lookups; want false, could not reach TMDB without the token, nil, a lookup", ok, msg, err, lookups.Load())
		}
	})
}
