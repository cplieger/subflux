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

// ItemsQuery pages the episodes of a title, or of one of its seasons.
type ItemsQuery struct {
	Season *Count `json:"season,omitempty"`
	httpwire.Page
}

// RootsQuery chooses titles and pages them. Q is part of one of a title's names,
// without regard to case and accents. Status chooses the titles of which some
// video lacks a subtitle, has only a close one, or has one a person locked, in
// Target when that is given. Counts asks for RootPage's.
type RootsQuery struct {
	Kind   *media.Kind       `json:"kind,omitempty"`
	Status *statedb.Standing `json:"status,omitempty"`
	Target *language.Tag     `json:"target,omitempty"`
	Q      SearchText        `json:"q,omitempty"`
	Sort   statedb.RootSort  `json:"sort,omitempty"`
	httpwire.Page
	Counts bool `json:"counts,omitempty"`
}

// SearchText is what a person types to find something.
type SearchText string

// Bytes bounds a SearchText.
func (SearchText) Bytes() (lo, hi int) { return 0, 256 }

// RootPage is a page of titles. Counts are the titles the query would choose
// with another kind or status in place of its own, when it asked for them.
type RootPage struct {
	httpwire.List[RootDoc]
	Counts *RootCountsDoc `json:"counts,omitempty"`
}

// RootCountsDoc is statedb.RootCounts; MissingSubtitles counts subtitles, not titles.
type RootCountsDoc struct {
	Series           Count `json:"series"`
	Movies           Count `json:"movies"`
	Missing          Count `json:"missing"`
	Substitute       Count `json:"substitute"`
	Locked           Count `json:"locked"`
	MissingSubtitles Count `json:"missing_subtitles"`
}

// HistoryQuery chooses tries and pages them: those of one root, one item or the
// whole library. Q is part of one of the title's names, without regard to case and
// accents, or of the release's name.
type HistoryQuery struct {
	Root   *media.RootKey     `json:"root,omitempty"`
	Item   *media.Key         `json:"item,omitempty"`
	Season *Count             `json:"season,omitempty"`
	Kind   *media.Kind        `json:"kind,omitempty"`
	Target *language.Tag      `json:"target,omitempty"`
	Result *statedb.TryResult `json:"result,omitempty"`
	Q      SearchText         `json:"q,omitempty"`
	Site   *SiteID            `json:"site,omitempty"`
	httpwire.Page
}

// JobPage is jobs.list's answer: one page of every unfinished job, newest
// started first, at the published boot and seq.
type JobPage struct {
	httpwire.List[JobDoc]
	Seq  Serial `json:"seq"`
	Boot Hex16  `json:"boot"`
}
