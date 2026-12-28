package tmdbcatalogue

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediasource"
)

// hung is a TMDB that never answers, failing a request once its context ends.
type hung struct{}

func (hung) RoundTrip(r *http.Request) (*http.Response, error) {
	<-r.Context().Done()
	return nil, r.Context().Err()
}

// TestTokenTest: TMDB is asked once for a token that is right, and what is wrong is
// told apart without a word of the token.
func TestTokenTest(t *testing.T) {
	t.Run("one it takes", func(t *testing.T) {
		f := &FakeTMDB{Status: http.StatusOK}
		if err := NewOver(f, token).Test(t.Context()); err != nil {
			t.Errorf("Test = %v", err)
		}
		reqs := f.Set(func(*FakeTMDB) {})
		if len(reqs) != 1 {
			t.Fatalf("%d requests, want 1", len(reqs))
		}
		if r := reqs[0]; r.Method != http.MethodGet || r.URL.String() != origin+"/3/authentication" || r.Header.Get("Authorization") != "Bearer "+token {
			t.Errorf("request %s %s, Authorization %q; want GET %s/3/authentication with the bearer", r.Method, r.URL, r.Header.Get("Authorization"), origin)
		}
	})
	t.Run("one it refuses", func(t *testing.T) {
		if err := NewOver(&FakeTMDB{Status: http.StatusUnauthorized}, token).Test(t.Context()); !errors.Is(err, mediasource.ErrCatalogueRefused) {
			t.Errorf("Test = %v, want ErrCatalogueRefused", err)
		}
	})
	t.Run("an outage", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := &FakeTMDB{Status: http.StatusServiceUnavailable}
			if err := NewOver(f, token).Test(t.Context()); err == nil || errors.Is(err, mediasource.ErrCatalogueRefused) || errtext.Line(err) != "HTTP 503" {
				t.Errorf("Test = %v, want HTTP 503", err)
			}
			if n := len(f.Set(func(*FakeTMDB) {})); n != maxAttempts {
				t.Errorf("%d requests, want %d", n, maxAttempts)
			}
		})
	})
	t.Run("one that never answers", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			start := time.Now()
			if err := NewOver(hung{}, token).Test(t.Context()); err == nil || strings.Contains(errtext.Line(err), token) || time.Since(start) != testBudget {
				t.Errorf("Test = %v after %v, want an error after %v", err, time.Since(start), testBudget)
			}
		})
	})
}
