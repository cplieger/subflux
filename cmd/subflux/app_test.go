package main

import (
	"slices"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/store"
)

func TestEverythingHasItsTurn(t *testing.T) {
	day := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	gaps := []gap{
		{path: "asked today", asked: day, title: store.Title{Year: 2026}},
		{path: "old", title: store.Title{Year: 1950}},
		{path: "asked last week", asked: day.AddDate(0, 0, -7), title: store.Title{Year: 1990}},
		{path: "new", title: store.Title{Year: 2025}},
	}
	slices.SortStableFunc(gaps, gap.compare)
	var got []string
	for i := range gaps {
		got = append(got, gaps[i].path)
	}
	if want := []string{"new", "old", "asked last week", "asked today"}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}
