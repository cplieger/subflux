package moviesubtitles_test

import (
	"testing"

	"github.com/cplieger/subflux/internal/provider/moviesubtitles"
	"github.com/cplieger/subflux/internal/provider/providertest"
)

func TestContract(t *testing.T) {
	providertest.Contract(t, providertest.Harness{
		Entry:    moviesubtitles.NewEntry(),
		Query:    inception("en"),
		Recorded: recorded(),
	})
}
