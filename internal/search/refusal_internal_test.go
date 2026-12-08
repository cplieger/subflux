package search

import "testing"

// TestStoredRefusalIsClosed pins that a stored refusal reaches a skip
// reason only when it is one of the spellings search writes.
func TestStoredRefusalIsClosed(t *testing.T) {
	for _, s := range []string{RefusalDifferentCut, RefusalEpisodeCount, whyNotText[NoCandidate], whyNotText[BelowMinFit]} {
		if got := storedRefusal(s); got != s {
			t.Errorf("storedRefusal(%q) = %q, want it kept", s, got)
		}
	}
	for _, s := range []string{"marker_a1b2c3d4", "MARKER", RefusalFetchFailed, ""} {
		if got := storedRefusal(s); got != "" {
			t.Errorf("storedRefusal(%q) = %q, want none", s, got)
		}
	}
}
