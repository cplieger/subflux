package jellyfin

import (
	"errors"

	"github.com/cplieger/jellyapi"
	"github.com/cplieger/subflux/internal/mediaserver"
)

// classify is a jellyapi error as the class the Set words it by; nil stays
// nil, and an error jellyapi did not type is left for the Set.
func classify(err error) error {
	if err == nil {
		return nil
	}
	if se, ok := errors.AsType[*jellyapi.StatusError](err); ok {
		return mediaserver.Classified(mediaserver.CauseStatus, se.Code, true, err)
	}
	if isUnusable(err) {
		return mediaserver.Classified(mediaserver.CauseUnknownAnswer, 0, true, err)
	}
	if _, ok := errors.AsType[*jellyapi.ConfigError](err); ok {
		return mediaserver.Classified(mediaserver.CauseConfig, 0, false, err)
	}
	if _, ok := errors.AsType[*jellyapi.TransportError](err); ok {
		return mediaserver.Classified(mediaserver.CauseUnreachable, 0, false, err)
	}
	return err
}

// isUnusable reports an answer no read can use: one no Jellyfin writes, a
// listing that may lack matches, or one over the body cap.
func isUnusable(err error) bool {
	if _, ok := errors.AsType[*jellyapi.UnusableAnswerError](err); ok {
		return true
	}
	if _, ok := errors.AsType[*jellyapi.ResponseTooLargeError](err); ok {
		return true
	}
	return isShort(err)
}
