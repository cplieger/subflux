package search

import (
	"cmp"
	"slices"
	"time"

	"github.com/cplieger/subflux/internal/enumtext"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/statedb"
)

// Searching is a video being searched and how far its sites are. It has none while the
// search is still to ask them, and keeps them while it fetches and compares.
type Searching struct {
	Since time.Time
	Sites []SiteAsked
	Inst  statedb.InstanceID
}

// SiteAsked is a site that a search asks.
type SiteAsked struct {
	ID    provider.ProviderID
	State AskState
}

// AskState is how far a site is with a search.
type AskState uint8

// The states: no answer yet, a whole answer, none.
const (
	Asked AskState = iota + 1
	HasAnswered
	HasFailed
)

var askStateNames = []string{Asked: "asked", HasAnswered: "answered", HasFailed: "failed"}

// MarshalText is asked, answered or failed.
func (a AskState) MarshalText() ([]byte, error) {
	return enumtext.Marshal(askStateNames, "state of a site", a)
}

// UnmarshalText reads MarshalText's words and refuses every other text.
func (a *AskState) UnmarshalText(b []byte) error {
	return enumtext.Unmarshal(askStateNames, "state of a site", b, a)
}

// Values lists the words MarshalText writes.
func (AskState) Values() []string { return enumtext.Values(askStateNames) }

// Searching are the videos being searched from the line, the one that began first
// before the others.
func (e *Engine) Searching() []Searching {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]Searching, 0, len(e.searches))
	for _, s := range e.searches {
		c := *s
		c.Sites = slices.Clone(s.Sites)
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b Searching) int { return cmp.Or(a.Since.Compare(b.Since), cmp.Compare(a.Inst, b.Inst)) })
	return out
}

// asking notes that inst's search asks asks now, and answers how to note what came of
// each.
func (e *Engine) asking(inst statedb.InstanceID, asks []*ask) func(i int, err error) {
	sites := make([]SiteAsked, len(asks))
	for i, a := range asks {
		sites[i] = SiteAsked{ID: a.from.entry.ID, State: Asked}
	}
	e.mu.Lock()
	s := e.searches[inst]
	if s != nil {
		s.Sites = sites
	}
	e.mu.Unlock()
	e.moved()
	return func(i int, err error) {
		e.mu.Lock()
		sites[i].State = HasAnswered
		if err != nil {
			sites[i].State = HasFailed
		}
		e.mu.Unlock()
		e.moved()
	}
}

// moved tells that Searching has another answer.
func (e *Engine) moved() {
	if e.deps.Moved != nil {
		e.deps.Moved()
	}
}
