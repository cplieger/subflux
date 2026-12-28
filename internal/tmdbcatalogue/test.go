package tmdbcatalogue

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/cplieger/go/masked"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediasource"
)

// testBudget bounds a token test, which a user waits on.
const testBudget = 10 * time.Second

// Test asks TMDB whether it accepts token, over New's client and
// under 10 s: ok with a message for the user, no request without a token,
// and err only when ctx ends before TMDB answers.
func Test(ctx context.Context, base *http.Client, proxy func(*http.Request) (*url.URL, error), token masked.Secret, log *slog.Logger) (ok bool, message string, err error) {
	if token.IsZero() {
		return true, "no token to check", nil
	}
	return New(base, proxy, token.Reveal(), log).test(ctx)
}

// test sends TMDB's Validate Key request
// (https://developer.themoviedb.org/reference/authentication-validate-key).
func (r *Reader) test(ctx context.Context) (ok bool, message string, err error) {
	tctx, cancel := context.WithTimeout(ctx, testBudget)
	defer cancel()
	_, err = r.c.get(tctx, "/3/authentication", nil)
	switch {
	case err == nil:
		return true, "connected", nil
	case errors.Is(err, mediasource.ErrCatalogueRefused):
		return false, "TMDB refused the token", nil
	case ctx.Err() != nil:
		return false, "", errtext.Errorf("could not test the TMDB token: %w", err)
	}
	return false, "could not reach TMDB: " + errtext.Line(err), nil
}
