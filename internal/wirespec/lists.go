package wirespec

import (
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/statedb"
)

// ListQuery pages a list.
type ListQuery struct {
	httpwire.Page
}

// RootsQuery chooses titles and pages them. Status chooses the titles of which some
// video lacks a subtitle, has only a close one, or has one a person locked, in
// Target when that is given.
type RootsQuery struct {
	Kind   *media.Kind       `json:"kind,omitempty"`
	Status *statedb.Standing `json:"status,omitempty"`
	Target *language.Tag     `json:"target,omitempty"`
	Q      httpwire.Search   `json:"q,omitempty"`
	Sort   RootSort          `json:"sort,omitempty"`
	httpwire.Page
	httpwire.AskCounts
}

// RootSort is the order of titles.
type RootSort string

// The orders: by title, and by how many subtitles a title lacks.
const (
	SortTitle   = "title"
	SortMissing = "missing"
)

// Values lists the orders.
func (RootSort) Values() []string { return httpwire.Orders(SortTitle, SortMissing) }

// Bytes bounds a RootSort.
func (RootSort) Bytes() (lo, hi int) { return 1, 16 }

// RootPage is a page of titles.
type RootPage struct {
	httpwire.List[RootDoc]
	httpwire.Counted
}

// HistoryQuery pages the history of one root, one item or the whole library.
type HistoryQuery struct {
	Root *media.RootKey `json:"root,omitempty"`
	Item *media.Key     `json:"item,omitempty"`
	httpwire.Page
}

// JobPage is jobs.list's answer: one page of every unfinished job, newest
// started first, at the published boot and seq.
type JobPage struct {
	httpwire.List[JobDoc]
	Seq  Serial `json:"seq"`
	Boot Hex16  `json:"boot"`
}
