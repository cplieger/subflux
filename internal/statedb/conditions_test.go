package statedb

import (
	"slices"
	"testing"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

func TestSourceConditions(t *testing.T) {
	s, _ := newLibrary(t, "src", "other")
	reconcile(t, s, "src", prints(1, 1))
	a, b, lone, kept := series("1", 100), series("2", 100), series("3", 300), series("4", 400)
	passOver(t, s, "src",
		report{a, []mediasource.Item{episode("1", 1, 1, "/tv/a/s01e01.mkv")}},
		report{b, []mediasource.Item{episode("1", 1, 1, "/tv/b/s01e01.mkv")}},
		report{lone, []mediasource.Item{episode("1", 1, 1, "/tv/c/s01e01.mkv")}},
		report{kept, []mediasource.Item{episode("1", 1, 1, "/tv/d/s01e01.mkv")}})
	p := batchPass(t, s, "src", kept)
	observe(t, s, "src", p, preservedOf(kept), unplaced(episode("1", 1, 1, "/tv/d/s01e01.mkv")))
	finish(t, s, "src", p)
	passOver(t, s, "other", report{series("9", 900), nil}, report{series("8", 900), nil})

	got, err := s.SourceConditions(t.Context(), "src")
	if err != nil {
		t.Fatal(err)
	}
	t.Run("conflicts", func(t *testing.T) {
		want := []Conflict{{ID: 100, Claimants: 2, Kind: media.Episode, Scheme: media.TVDB}}
		if !slices.Equal(got.Conflicts, want) {
			t.Errorf("conflicts %+v, want the one set of series 1 and 2, %+v", got.Conflicts, want)
		}
	})
	t.Run("preserved", func(t *testing.T) {
		want := []PreservedRoot{{Root: kept.Native, Cause: mediasource.Unauthorized, Scheme: media.TVDB}}
		if !slices.Equal(got.Preserved, want) {
			t.Errorf("preserved %+v, want %+v", got.Preserved, want)
		}
	})
	t.Run("another scope", func(t *testing.T) {
		reconcile(t, s, "src", prints(1, 2))
		got, err := s.SourceConditions(t.Context(), "src")
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Conflicts) != 0 || len(got.Preserved) != 0 {
			t.Errorf("after a scope bump %+v, want none of the hidden rows", got)
		}
	})
}
