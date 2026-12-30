package arr_test

import (
	"slices"
	"testing"

	"github.com/cplieger/subflux/internal/mediasource/arr"
)

// TestRootFolders: a folder somebody typed with a slash at its end is the folder without
// it, and the root of the disk stays what it is.
func TestRootFolders(t *testing.T) {
	typed := []string{"/tv/", "/movies", "/", "/anime//", "tv/"}
	if got, want := arr.RootFolders(typed), []string{"/tv", "/movies", "/", "/anime", "tv"}; !slices.Equal(got, want) {
		t.Errorf("RootFolders(%q) = %q, want %q", typed, got, want)
	}
	if typed[0] != "/tv/" {
		t.Error("the caller's own list has changed")
	}
}
