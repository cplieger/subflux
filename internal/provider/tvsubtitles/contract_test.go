package tvsubtitles_test

import (
	"testing"

	"github.com/cplieger/subflux/internal/provider/providertest"
	"github.com/cplieger/subflux/internal/provider/tvsubtitles"
)

func TestContract(t *testing.T) {
	providertest.Contract(t, providertest.Harness{
		Entry:    tvsubtitles.NewEntry(),
		Query:    breakingBad("en"),
		Recorded: recorded(),
	})
}
