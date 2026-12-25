package animetosho

import (
	"slices"
	"testing"

	"github.com/cplieger/subflux/internal/provider"
)

// TestDedupeMergesReadings: a track in two answers is one candidate, and its placed
// reading counts.
func TestDedupeMergesReadings(t *testing.T) {
	ref := provider.NewRef("https://storage.animetosho.net/attachments/1/0.xz")
	offered := provider.Candidate{Ref: ref, Unconfirmed: true}
	placed := provider.Candidate{Ref: ref, Placed: true}
	other := provider.Candidate{Ref: provider.NewRef("https://storage.animetosho.net/attachments/1/1.xz"), Unconfirmed: true}
	for name, in := range map[string][]provider.Candidate{"offered first": {offered, other, placed}, "placed first": {placed, other, offered}} {
		got := dedupe(slices.Clone(in))
		if len(got) != 2 || got[0].Ref.Token() != ref.Token() || got[0].Unconfirmed || !got[0].Placed || got[1].Ref.Token() != other.Ref.Token() {
			t.Errorf("%s: %+v; want the placed reading of the shared track, then the other track", name, got)
		}
	}
}
