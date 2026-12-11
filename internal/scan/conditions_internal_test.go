package scan

import (
	"testing"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// A root preserved for a refused catalogue reads the same, live with its
// read's reason or read back from the store with none, and names the
// catalogue whose token in subflux's settings was refused.
func TestCatalogueConditionSameLiveAndStored(t *testing.T) {
	ref := mediasource.NativeRef{ID: "1", Kind: media.Episode}
	refused := &mediasource.OrderUnavailableError{Err: errtext.New("HTTP 401"), Scheme: media.TMDB}
	live := preservedCondition("src", ref, media.TMDB, &mediasource.SourceError{Source: "src", Cause: mediasource.Unauthorized, Err: refused})
	stored := preservedCondition("src", ref, media.TMDB, &mediasource.SourceError{Source: "src", Cause: mediasource.Unauthorized})
	if live != stored || live.kind != condCatalogue {
		t.Errorf("live %+v, stored %+v; want one refused-catalogue condition", live, stored)
	}
	if want := "src lists a root in another episode order, and TMDB refused the token in subflux's settings: check it there"; live.text != want {
		t.Errorf("text %q, want %q", live.text, want)
	}
}
