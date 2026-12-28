package tmdbcatalogue

import (
	"context"
	"encoding/json"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
)

// testBudget bounds Test, which a person waits for.
const testBudget = 10 * time.Second

// Test asks TMDB whether it accepts the reader's token (its Validate Key request,
// https://developer.themoviedb.org/reference/authentication-validate-key), for 10 s
// at most. A refusal is mediasource.ErrCatalogueRefused, and an answer that does not
// say yes is none of TMDB's.
func (r *Reader) Test(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, testBudget)
	defer cancel()
	b, err := r.c.get(ctx, "/3/authentication", nil)
	if err != nil {
		return err
	}
	var says struct {
		Success bool `json:"success"`
	}
	if json.Unmarshal(b, &says) != nil || !says.Success {
		return errNotTMDB
	}
	return nil
}

var errNotTMDB = errtext.New("the answer is not one of TMDB's")
