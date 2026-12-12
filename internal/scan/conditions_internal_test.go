package scan

import (
	"testing"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// A root preserved for a refused catalogue reads the same, live with its
// read's reason or read back from the store with none, and names the
// catalogue whose token in subflux's settings was refused.
func TestCatalogueConditionSameLiveAndStored(t *testing.T) {
	ref := mediasource.NativeRef{ID: "1", Kind: media.Episode}
	refused := &mediasource.OrderUnavailableError{Err: errtext.New("HTTP 401"), Title: "Show", Scheme: media.TMDB}
	live := preservedCondition(ref, refused.Title, media.TMDB, &mediasource.SourceError{Source: "src", Cause: mediasource.Unauthorized, Err: refused})
	stored := storedConditions("src", &statedb.StoredConditions{Preserved: []statedb.PreservedRoot{{Root: ref, Title: "Show", Cause: mediasource.Unauthorized, Scheme: media.TMDB}}})
	if len(stored) != 1 || live != stored[0] || live.kind != condCatalogue {
		t.Fatalf("live %+v, stored %+v; want one refused-catalogue condition", live, stored)
	}
	f := conditionFacts([]condition{live})
	if got, _ := f.Text(status.FactCatalogue); got != status.CatalogueTMDB {
		t.Errorf("catalogue %q, want %q", got, status.CatalogueTMDB)
	}
	if got, _ := f.Text(status.FactSeries); got != "Show" {
		t.Errorf("series %q, want %q", got, "Show")
	}
}

// A preserved root of a scheme no catalogue fact names, such as one stored
// before its scheme was, carries no catalogue fact, and one of no title no
// series fact.
func TestConditionWithoutCatalogue(t *testing.T) {
	c := preservedCondition(mediasource.NativeRef{ID: "1", Kind: media.Episode}, "", media.None, &mediasource.SourceError{Source: "src", Cause: mediasource.Unauthorized})
	f := conditionFacts([]condition{c})
	if _, ok := f.Text(status.FactCatalogue); ok {
		t.Error("a root of no scheme names a catalogue")
	}
	if _, ok := f.Text(status.FactSeries); ok {
		t.Error("a root of no title names a series")
	}
}
