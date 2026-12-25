// Package sitetest is a subtitle site for tests, without a network.
package sitetest

import (
	"context"
	"fmt"
	"strconv"
	"sync"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/provider"
)

// Subtitle is one that a [Site] has.
type Subtitle struct {
	provider.Candidate
	Text string
}

// Site is a subtitle site without a network.
type Site struct {
	Has      []Subtitle
	Searches []provider.Query
	Fetched  []string // by release
	Fails    error    // what a search answers beside what it has
	Refuses  error    // what a fetch answers
	mu       sync.Mutex
}

// Search answers all it has in the languages of q, whatever the title.
func (s *Site) Search(_ context.Context, q provider.Query) ([]provider.Candidate, error) { //nolint:gocritic // as the interface has it
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Searches = append(s.Searches, q)
	var out []provider.Candidate
	for i := range s.Has {
		c := s.Has[i].Candidate
		for _, l := range q.Langs {
			if l == c.Lang {
				c.Ref = provider.NewRef(strconv.Itoa(i))
				out = append(out, c)
			}
		}
	}
	return out, s.Fails
}

// Fetch hands one out.
func (s *Site) Fetch(_ context.Context, ref provider.Ref) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var i int
	if _, err := fmt.Sscan(ref.Token(), &i); err != nil || i >= len(s.Has) {
		return nil, provider.Fail(provider.NotFound, errtext.Say("there is none"))
	}
	s.Fetched = append(s.Fetched, s.Has[i].Release)
	if s.Refuses != nil {
		return nil, s.Refuses
	}
	return []byte(s.Has[i].Text), nil
}
