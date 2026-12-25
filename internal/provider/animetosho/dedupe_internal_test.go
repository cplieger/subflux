package animetosho

import (
	"slices"
	"testing"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
)

func TestDedupeMergesReadings(t *testing.T) {
	ref := provider.NewRef("https://storage.animetosho.net/attachments/1/0.xz")
	offered := provider.Candidate{Ref: ref, Unconfirmed: true}
	placed := provider.Candidate{Ref: ref, Covers: []media.Numbering{{Scheme: media.TMDB, Season: 1, Episode: 7}}}
	other := provider.Candidate{Ref: provider.NewRef("https://storage.animetosho.net/attachments/1/1.xz"), Unconfirmed: true}
	for name, in := range map[string][]provider.Candidate{"offered first": {offered, other, placed}, "placed first": {placed, other, offered}} {
		got := dedupe(slices.Clone(in))
		if len(got) != 2 || got[0].Ref.Token() != ref.Token() || got[0].Unconfirmed || got[0].Covers == nil || got[1].Ref.Token() != other.Ref.Token() {
			t.Errorf("%s: %+v; want the placed reading of the shared track, then the other track", name, got)
		}
	}
	s8 := media.Numbering{Scheme: media.TMDB, Season: 1, Episode: 8}
	two := dedupe([]provider.Candidate{placed, {Ref: ref, Covers: []media.Numbering{s8}}})
	if len(two) != 1 || !slices.Equal(two[0].Covers, []media.Numbering{{Scheme: media.TMDB, Season: 1, Episode: 7}, s8}) {
		t.Errorf("two placed readings: %+v; want one track covering S01E07 and S01E08", two)
	}
}
