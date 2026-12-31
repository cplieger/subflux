package arr

import (
	"errors"
	"net/http"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediasource"
)

// Classify maps an arrapi or transport error to a *SourceError by the first
// row that matches, so a *arrapi.ServerChangedError is Unreachable whatever
// status it unwraps. A status probe arrapi reads as ReasonNotAPI, one over
// the cap included, is NotFound, and a status probe with any other
// unsupported API reason, a cut JSON status answer included, is Protocol.
// Source and Op are the Set's to fill.
func Classify(err error) *mediasource.SourceError {
	var (
		changed     *arrapi.ServerChangedError
		unsupported *arrapi.UnsupportedAPIError
		refused     *arrapi.RedirectRefusedError
		tooLarge    *arrapi.ResponseTooLargeError
		undecoded   *arrapi.DecodeError
		status      *arrapi.StatusError
	)
	switch {
	case errors.Is(err, arrapi.ErrCommandOutcomeUnknown):
		e := errtext.Errorf("%w: %w", mediasource.ErrRescanOutcomeUnknown, arrError(err))
		return &mediasource.SourceError{Cause: mediasource.Unreachable, Err: e, Detail: errtext.Line(e)}
	case errors.As(err, &changed):
		return sourceError(mediasource.Unreachable, err)
	case errors.As(err, &unsupported) && unsupported.Reason == arrapi.ReasonNotAPI:
		return sourceError(mediasource.NotFound, err)
	case errors.As(err, &unsupported):
		return sourceError(mediasource.Protocol, err)
	case errors.As(err, &refused):
		return sourceError(mediasource.Protocol, err)
	case errors.As(err, &tooLarge), errors.As(err, &undecoded):
		return sourceError(mediasource.Protocol, err)
	case errors.As(err, &status):
		e := sourceError(statusCause(status.Code), err)
		e.Denied = status.Code == http.StatusForbidden
		return e
	}
	return sourceError(mediasource.Unreachable, err)
}

// sourceError is err classified c, its Detail the line of arrWords, which
// read only arrapi's typed facts and name no application.
func sourceError(c mediasource.Cause, err error) *mediasource.SourceError {
	e := arrError(err)
	return &mediasource.SourceError{Cause: c, Err: e, Detail: errtext.Line(e)}
}

// statusCause partitions every status code: 401 and 403 the credential,
// 404 nothing at the base path, a code httpclient.IsRetryableStatus owns a
// source that may answer later, and every other code, a 2xx a GET was
// answered with included, a server answering outside its API.
func statusCause(code int) mediasource.Cause {
	switch {
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		return mediasource.Unauthorized
	case code == http.StatusNotFound:
		return mediasource.NotFound
	case httpclient.IsRetryableStatus(code):
		return mediasource.Unreachable
	}
	return mediasource.Protocol
}
