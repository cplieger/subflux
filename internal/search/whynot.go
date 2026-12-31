package search

import (
	"github.com/cplieger/subflux/internal/enumtext"
)

// WhyNot is why a candidate is not taken automatically, or why a pair was
// skipped; None is a candidate automation would take.
type WhyNot uint8

// The reasons.
const (
	None WhyNot = iota
	NoCandidate
	BelowMinFit
	DifferentCut
	PreRelease
	LanguageManualOnly
	PartialCoverage
	FormatUnsupported
	// IdentityUnconfirmed: a candidate its adapter could not place on the
	// item, or a title-matched movie whose year is unknown on either side.
	IdentityUnconfirmed
	// DifferentEpisode, EpisodeCount and OrderUndetermined: an automatic
	// run within attemptMemory refused the candidate's pack member chosen
	// by number, the pack's count, or its undetermined order (8.11).
	DifferentEpisode
	EpisodeCount
	OrderUndetermined
	// fileUndetermined: an automatic run within attemptMemory could not tell
	// which file of the candidate's archive is the film's (8.12).
	fileUndetermined
	// referenceUnread: an automatic run within unreadMemory could not read the
	// video that was to tell.
	referenceUnread
	// NeverAgain: a person never wants the candidate again for an item.
	NeverAgain
)

var whyNotText = []string{
	None: "none", NoCandidate: "no_candidate", BelowMinFit: "below_min_fit", DifferentCut: RefusalDifferentCut,
	PreRelease: "pre_release", LanguageManualOnly: "language_manual_only", PartialCoverage: "partial_coverage",
	FormatUnsupported: RefusalFormatUnsupported, IdentityUnconfirmed: RefusalIdentityUnconfirmed,
	DifferentEpisode: RefusalDifferentEpisode, EpisodeCount: RefusalEpisodeCount, OrderUndetermined: RefusalOrderUndetermined,
	fileUndetermined: RefusalFileUndetermined, referenceUnread: RefusalReferenceUnread, NeverAgain: "never_again",
}

// MarshalText is the reason's wire spelling, refusing any other value.
func (w WhyNot) MarshalText() ([]byte, error) {
	return enumtext.Marshal(whyNotText, "refusal reason", w)
}

// UnmarshalText reads a reason's wire spelling and refuses every other one.
func (w *WhyNot) UnmarshalText(b []byte) error {
	return enumtext.Unmarshal(whyNotText, "refusal reason", b, w)
}

// Values lists the words MarshalText writes.
func (WhyNot) Values() []string { return enumtext.Values(whyNotText) }
