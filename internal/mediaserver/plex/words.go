package plex

import (
	"errors"
	"strconv"

	"github.com/cplieger/plexapi/v3"
	"github.com/cplieger/subflux/internal/errtext"
)

// plexError is err with plexWords; every plexapi error passes through it
// before the adapter wraps, returns or renders it, since plexapi is
// importable here only.
func plexError(err error) error { return errtext.Wrap(err, plexWords) }

// plexWords is the words for the first plexapi fact in err's chain.
func plexWords(err error) (string, bool) {
	if e, ok := errors.AsType[*plexapi.StatusError](err); ok {
		return "HTTP " + strconv.Itoa(e.Code), true
	}
	if e, ok := errors.AsType[*plexapi.ResponseTooLargeError](err); ok {
		return errtext.TooLarge(e.Limit), true
	}
	if errors.Is(err, plexapi.ErrNotFound) {
		return "not found", true
	}
	return "", false
}
