package wirespec

import (
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// ListQuery pages a list.
type ListQuery struct {
	httpwire.Page
}

// ItemsQuery pages the episodes of a title, or of one of its seasons.
type ItemsQuery struct {
	Season *Count `json:"season,omitempty"`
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

// The orders beside the title: by how many subtitles one lacks, and by the day a series was
// first shown or a film came out, by its year where nobody knows the day.
const (
	SortMissing    = "missing"
	SortFirstShown = "first_shown"
)

// Values lists the orders.
func (RootSort) Values() []string { return httpwire.Orders("title", SortMissing, SortFirstShown) }

// Bytes bounds a RootSort.
func (RootSort) Bytes() (lo, hi int) { return 1, 16 }

// RootPage is a page of titles. MissingSubtitles is how many subtitles lack in all the
// query chooses, when it asked for the counts.
type RootPage struct {
	httpwire.List[RootDoc]
	httpwire.Counted
	MissingSubtitles *Count `json:"missing_subtitles,omitempty"`
}

// HistoryChoice chooses tries: those of one root, one item or the whole library.
type HistoryChoice struct {
	Root   *media.RootKey  `json:"root,omitempty"`
	Item   *media.Key      `json:"item,omitempty"`
	Season *Count          `json:"season,omitempty"`
	Kind   *media.Kind     `json:"kind,omitempty"`
	Target *language.Tag   `json:"target,omitempty"`
	Result Results         `json:"result,omitempty"`
	Q      httpwire.Search `json:"q,omitempty"`
	Site   *SiteID         `json:"site,omitempty"`
	Round  *Serial         `json:"round,omitempty"`
}

// HistoryQuery chooses tries and pages them.
type HistoryQuery struct {
	HistoryChoice
	httpwire.Page
}

// Results are the results a list is asked for, none for every one.
type Results []statedb.TryResult

// Count bounds how many there are.
func (Results) Count() (lo, hi int) { return 0, int(statedb.TryRetimed) }

// HistoryDaysQuery chooses tries and how many days of them are counted, today the last.
type HistoryDaysQuery struct {
	HistoryChoice
	Days Days `json:"days,omitempty"`
}

// Days is how many days are counted, 0 for 30.
type Days int

// Range ends at a quarter of a year.
func (Days) Range() (lo, hi int64) { return 0, 92 }

// JobKinds are the kinds of job a list is asked for, none for every kind.
type JobKinds []status.Kind

// Count bounds how many there are.
func (JobKinds) Count() (lo, hi int) { return 0, 16 }

// JobsQuery chooses unfinished jobs and pages them.
type JobsQuery struct {
	Kind JobKinds `json:"kind,omitempty"`
	httpwire.Page
}

// EndedJobsQuery chooses ended jobs and pages them.
type EndedJobsQuery struct {
	Kind    JobKinds        `json:"kind,omitempty"`
	Source  *media.SourceID `json:"source,omitempty"`
	Outcome *status.Outcome `json:"outcome,omitempty"`
	httpwire.Page
}

// JobPage is jobs.list's answer: one page of every unfinished job, newest
// started first, at the published boot and seq.
type JobPage struct {
	httpwire.List[JobDoc]
	Seq  Serial `json:"seq"`
	Boot Hex16  `json:"boot"`
}
