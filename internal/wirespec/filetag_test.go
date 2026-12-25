package wirespec_test

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/wirespec"
)

func TestFileTagForm(t *testing.T) {
	sum := sha256.Sum256([]byte("1\n00:00:01,000 --> 00:00:02,000\nhi\n"))
	e := mediawrite.Expectation{Generation: 7, SHA256: sum}
	if got, want := wirespec.FileTag(e), wirespec.Version(hex.EncodeToString(sum[:8])+".7"); got != want {
		t.Errorf("FileTag = %q, want %q", got, want)
	}
	otherContent := e
	otherContent.SHA256[0] ^= 1
	otherGeneration := e
	otherGeneration.Generation++
	for name, o := range map[string]mediawrite.Expectation{"content": otherContent, "generation": otherGeneration} {
		if wirespec.FileTag(o) == wirespec.FileTag(e) {
			t.Errorf("two expectations differing only in %s answer one tag", name)
		}
	}
}

// TestFileTagFitsVersionBytes: FileTag's shortest and longest answers sit
// inside Version's bounds.
func TestFileTagFitsVersionBytes(t *testing.T) {
	lo, hi := wirespec.Version("").Bytes()
	for _, gen := range []uint64{0, ^uint64(0)} {
		if n := len(wirespec.FileTag(mediawrite.Expectation{Generation: gen})); n < lo || n > hi {
			t.Errorf("generation %d answers %d bytes, outside %d to %d", gen, n, lo, hi)
		}
	}
}
