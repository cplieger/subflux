package plex

import (
	"errors"

	"github.com/cplieger/plexapi/v3"
	"github.com/cplieger/subflux/internal/errtext"
)

// plexError is err with plexWords. A plexapi error the adapter returns or
// renders without it shows as a Go type in errtext.Line; TestPlexCallsInOwnWords
// and TestServerTextStaysOut pin every request.
func plexError(err error) error { return errtext.Wrap(err, plexWords) }

// plexWords is the words for the first plexapi fact in err's chain.
func plexWords(err error) (errtext.Said, bool) {
	if e, ok := errors.AsType[*plexapi.StatusError](err); ok {
		return errtext.Say("HTTP %d", e.Code), true
	}
	if e, ok := errors.AsType[*plexapi.ResponseTooLargeError](err); ok {
		return errtext.Say("%s", errtext.Own(errtext.TooLarge(e.Limit))), true
	}
	if errors.Is(err, plexapi.ErrNotFound) {
		return errtext.Say("not found"), true
	}
	return errtext.Said{}, false
}
