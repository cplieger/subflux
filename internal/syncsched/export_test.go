package syncsched

import (
	"time"

	"github.com/cplieger/go/httpwire"
)

// Causes is every cause a sync job ends with, in its wire spelling: its
// own, then the codes of mediawrite's and timing's owners, which a file's
// read, video open or write passes on.
var Causes = append([]string{
	causeDifferentCut, causeFFmpegUnavailable, causeNoReference, causeNoAudio,
	causeUnverified, causeWriteFailed, causeSyncFailed,
}, codesOf(passedCodes)...)

func codesOf(codes []httpwire.OwnerCode) []string {
	out := make([]string, len(codes))
	for i, c := range codes {
		out[i] = string(c.Code)
	}
	return out
}

// HearWithin has a call for a piece of sound end after d while t runs.
func HearWithin(t interface{ Cleanup(func()) }, d time.Duration) {
	was := heardWithin
	heardWithin = d
	t.Cleanup(func() { heardWithin = was })
}
