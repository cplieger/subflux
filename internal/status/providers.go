package status

import (
	"time"

	"github.com/cplieger/go/core/textsafe"
)

// maxReason bounds a provider's reason, in bytes.
const maxReason = 512

// Health is a provider's state.
type Health uint8

// The provider states; the zero Health is none of them.
const (
	OK Health = iota + 1
	Degraded
	Disabled
)

// ProviderState is one provider's health, until when it holds, and why.
type ProviderState struct {
	Until  time.Time
	ID     string
	Reason string
	Health Health
}

// SetProvider records p, its Reason cut to one line of at most 512 bytes.
// Snapshot leaves it out while Configure's set of providers does not name it.
func (s *Store) SetProvider(p ProviderState) {
	p.Reason, _ = textsafe.SanitizeSingleLineCapped(p.Reason, maxReason, "…")
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur, ok := s.providers[p.ID]; ok && cur.Health == p.Health && cur.Reason == p.Reason && cur.Until.Equal(p.Until) {
		return
	}
	s.providers[p.ID] = p
	s.bump()
}
