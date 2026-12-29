package status_test

import (
	"slices"
	"testing"

	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/status/statustest"
)

func providerIDs(s *status.Store) []string {
	snap, _ := s.Snapshot()
	ids := make([]string, 0, len(snap.Providers))
	for _, p := range snap.Providers {
		ids = append(ids, p.ID)
	}
	return ids
}

// TestProviderThatIsOffLeavesSnapshot: a provider that was switched off is not
// listed, whatever is still heard of it, and is there with its state when it is on again.
func TestProviderThatIsOffLeavesSnapshot(t *testing.T) {
	s := open(t, statustest.NewMemPersister())
	s.Configure(status.SubjectProvider, []string{"a", "b"})
	s.SetProvider(status.ProviderState{ID: "a", Health: status.OK})
	s.SetProvider(status.ProviderState{ID: "b", Health: status.Degraded, Reason: "rate limited"})
	for _, c := range []struct {
		name string
		do   func()
		want []string
	}{
		{"both on", func() {}, []string{"a", "b"}},
		{"b off", func() { s.Configure(status.SubjectProvider, []string{"a"}) }, []string{"a"}},
		{"a late call to b", func() { s.SetProvider(status.ProviderState{ID: "b", Health: status.Disabled}) }, []string{"a"}},
		{"b on again", func() { s.Configure(status.SubjectProvider, []string{"b", "a"}) }, []string{"a", "b"}},
	} {
		_, before := s.Snapshot()
		c.do()
		if got := providerIDs(s); !slices.Equal(got, c.want) {
			t.Errorf("%s: providers %v, want %v", c.name, got, c.want)
		}
		if _, after := s.Snapshot(); c.name != "both on" && after == before {
			t.Errorf("%s: the sequence stays at %d, so nobody hears of it", c.name, after)
		}
	}
}
