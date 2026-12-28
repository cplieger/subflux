package tmdbcatalogue

import (
	"context"
	"time"
)

// testBudget bounds Test, which a person waits for.
const testBudget = 10 * time.Second

// Test asks TMDB whether it accepts the reader's token (its Validate Key request,
// https://developer.themoviedb.org/reference/authentication-validate-key), for 10 s
// at most. A refusal is mediasource.ErrCatalogueRefused.
func (r *Reader) Test(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, testBudget)
	defer cancel()
	_, err := r.c.get(ctx, "/3/authentication", nil)
	return err
}
