package arr_test

import (
	"errors"
	"testing"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/arr"
)

func TestID(t *testing.T) {
	if id, err := arr.ID(mediasource.NativeRef{ID: "42", Kind: media.Episode}, media.Episode); id != 42 || err != nil {
		t.Errorf("ID(42) = %d %v, want 42", id, err)
	}
	for name, ref := range map[string]mediasource.NativeRef{
		"leading zero": {ID: "042", Kind: media.Episode},
		"zero":         {ID: "0", Kind: media.Episode},
		"negative":     {ID: "-1", Kind: media.Episode},
		"letters":      {ID: "abc", Kind: media.Episode},
		"plus":         {ID: "+4", Kind: media.Episode},
		"other kind":   {ID: "42", Kind: media.Movie},
	} {
		var se *mediasource.SourceError
		if id, err := arr.ID(ref, media.Episode); id != 0 || !errors.As(err, &se) || se.Cause != mediasource.Protocol {
			t.Errorf("%s: ID(%v) = %d %v, want protocol", name, ref, id, err)
		}
	}
}

// TestExternal: an id below 1 or from 2^53 is 0, unknown, never a
// catalogue id.
func TestExternal(t *testing.T) {
	for in, want := range map[int]uint64{0: 0, -1: 0, 5: 5, 1<<53 - 1: 1<<53 - 1, 1 << 53: 0} {
		if got := arr.External(in); got != want {
			t.Errorf("External(%d) = %d, want %d", in, got, want)
		}
	}
}
