// Package keygatetest keeps refused keys in memory for the tests of whatever is behind
// internal/keygate.
package keygatetest

import (
	"context"
	"slices"
	"sync"

	"github.com/cplieger/go/callgate"
	"github.com/cplieger/go/core/masked"
)

// Store is a callgate.DisableStore whose hash of a key is the key.
type Store struct {
	kept map[string][]callgate.Record
	err  error
	mu   sync.Mutex
}

// Fail makes every read of the records answer err.
func (s *Store) Fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}

// Disables answers the records of server.
func (s *Store) Disables(_ context.Context, server string) ([]callgate.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.kept[server]), s.err
}

// PutDisable keeps r.
func (s *Store) PutDisable(_ context.Context, server string, r callgate.Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.kept == nil {
		s.kept = map[string][]callgate.Record{}
	}
	s.kept[server] = append(s.kept[server], r)
	return nil
}

// DeleteDisable forgets fingerprint.
func (s *Store) DeleteDisable(_ context.Context, server, fingerprint string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.kept[server] = slices.DeleteFunc(s.kept[server], func(r callgate.Record) bool { return r.Fingerprint == fingerprint })
	return nil
}

// Hash answers the key itself.
func (*Store) Hash(_ context.Context, key masked.Secret) (string, error) { return key.Reveal(), nil }

// Verify reports whether fingerprint is key's.
func (*Store) Verify(_ context.Context, fingerprint string, key masked.Secret) (bool, error) {
	return fingerprint == key.Reveal(), nil
}
