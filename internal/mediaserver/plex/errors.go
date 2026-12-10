package plex

import (
	"errors"
	"net/http"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/plexapi/v4"
	"github.com/cplieger/subflux/internal/mediaserver"
)

// classify is a plexapi error as the class the Set words it by. A 404 is a
// status whether or not Plex marked it, and a 200 no read can use is an
// unknown answer, so the code decides, never IsUnknownAnswer alone. An error
// plexapi did not type is left for the Set.
func classify(err error) error {
	if se, ok := errors.AsType[*plexapi.StatusError](err); ok {
		return mediaserver.Classified(mediaserver.CauseStatus, se.Code, true, err)
	}
	if ue, ok := errors.AsType[*plexapi.UnknownAnswerError](err); ok {
		if ue.Code == http.StatusNotFound {
			return mediaserver.Classified(mediaserver.CauseStatus, ue.Code, true, err)
		}
		return mediaserver.Classified(mediaserver.CauseUnknownAnswer, 0, true, err)
	}
	if _, ok := errors.AsType[*plexapi.ResponseTooLargeError](err); ok {
		return mediaserver.Classified(mediaserver.CauseUnknownAnswer, 0, true, err)
	}
	if plexapi.IsInputError(err) {
		return mediaserver.Classified(mediaserver.CauseConfig, 0, false, err)
	}
	if c := httpclient.CauseOf(err); c != httpclient.CauseUnknown && c != httpclient.CauseTooLarge {
		return mediaserver.Classified(mediaserver.CauseUnreachable, 0, false, err)
	}
	return err
}

// is404 reports whether err is a 404, marked by Plex or not.
func is404(err error) bool {
	if se, ok := errors.AsType[*plexapi.StatusError](err); ok {
		return se.Code == http.StatusNotFound
	}
	ue, ok := errors.AsType[*plexapi.UnknownAnswerError](err)
	return ok && ue.Code == http.StatusNotFound
}

// worst is the answer of a call that collected failures: nil for none, else
// the first transient one, so the call is retried, else the first.
func worst(failed []error) error {
	if len(failed) == 0 {
		return nil
	}
	for _, err := range failed {
		if httpclient.IsTransient(err) {
			return err
		}
	}
	return failed[0]
}
