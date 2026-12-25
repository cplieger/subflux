package main

import (
	"slices"
	"testing"
	"time"
)

func TestEverythingHasItsTurn(t *testing.T) {
	day := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	gaps := []gap{
		{path: "asked today", asked: day, shown: "2026"},
		{path: "old", shown: "1950"},
		{path: "asked last week", asked: day.AddDate(0, 0, -7), shown: "1990-05-01"},
		{path: "new", shown: "2025-03-01"},
		{path: "its other cut", asked: day.AddDate(0, 0, -7), last: day.AddDate(0, 0, -7), shown: "1990-05-01"},
		{path: "newer", shown: "2025-04-01"},
	}
	slices.SortStableFunc(gaps, gap.compare)
	var got []string
	for i := range gaps {
		got = append(got, gaps[i].path)
	}
	if want := []string{"newer", "new", "old", "asked last week", "its other cut", "asked today"}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}
