package arr

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/cplieger/arrapi/v3"
	"github.com/cplieger/go/httpclient"
	"github.com/cplieger/go/textsafe"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediasource"
)

// Classify maps an arrapi or transport error to a *SourceError, first
// matching row: a command outcome unknown, a server change, an address
// that is not the API, an unsupported API, a refused redirect, an answer
// too large or undecodable, a status code, else Unreachable, so a
// *arrapi.ServerChangedError is Unreachable whatever status it unwraps. A
// status answer that is cut JSON or over the cap is the app answering
// badly, Protocol with that answer's own error, never a wrong address.
// Source and Op are the Set's to fill.
func Classify(err error) *mediasource.SourceError {
	var (
		changed     *arrapi.ServerChangedError
		unsupported *arrapi.UnsupportedAPIError
		refused     *httpclient.RedirectRefusedError
		tooLarge    *arrapi.ResponseTooLargeError
		undecoded   *arrapi.DecodeError
		status      *arrapi.StatusError
	)
	switch {
	case errors.Is(err, arrapi.ErrCommandOutcomeUnknown):
		return sourceError(mediasource.Unreachable, errtext.Errorf("%w: %w", mediasource.ErrRescanOutcomeUnknown, arrError{err}))
	case errors.As(err, &changed):
		return sourceError(mediasource.Unreachable, err)
	case errors.As(err, &unsupported) && unsupported.Reason == arrapi.ReasonNotAPI && damaged(unsupported.Err):
		return sourceError(mediasource.Protocol, unsupported.Err)
	case errors.As(err, &unsupported) && unsupported.Reason == arrapi.ReasonNotAPI:
		return sourceError(mediasource.NotFound, err)
	case errors.As(err, &unsupported):
		return sourceError(mediasource.Protocol, err)
	case errors.As(err, &refused):
		return sourceError(mediasource.Protocol, redirectError{refused: refused, err: err})
	case errors.As(err, &tooLarge), errors.As(err, &undecoded):
		return sourceError(mediasource.Protocol, err)
	case errors.As(err, &status):
		return sourceError(statusCause(status.Code), err)
	}
	return sourceError(mediasource.Unreachable, err)
}

// damaged reports whether a status answer arrapi read as no API is one
// over the cap or a JSON answer that does not parse, the rule arrapi's own
// connection check applies (internal/detect/check.go, cutJSON).
func damaged(err error) bool {
	if _, ok := errors.AsType[*arrapi.ResponseTooLargeError](err); ok {
		return true
	}
	de, ok := errors.AsType[*arrapi.DecodeError](err)
	if !ok {
		return false
	}
	mt := strings.ToLower(de.ContentType)
	_, syntax := errors.AsType[*json.SyntaxError](de.Err)
	return syntax && (mt == "application/json" || strings.HasSuffix(mt, "+json"))
}

func sourceError(c mediasource.Cause, err error) *mediasource.SourceError {
	return &mediasource.SourceError{Cause: c, Err: arrError{err}}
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

// redirectError renders a refused redirect as the fix the user makes: the
// hop cap as a loop, any other refusal as the origin to set url to, named
// only when it is a bare http or https origin.
type redirectError struct {
	refused *httpclient.RedirectRefusedError
	err     error
}

func (e redirectError) Error() string {
	if e.refused.Reason == httpclient.RedirectTooMany {
		return "redirects too many times; check url for a redirect loop"
	}
	if u, ok := plainHTTP(e.refused.Origin); ok && u.User == nil && u.Path == "" && !strings.ContainsFunc(e.refused.Origin, textsafe.IsUnsafeSingleLine) {
		return "redirects to " + e.refused.Origin + "; set url to that address"
	}
	return "redirects to another address; set url to the address it redirects to"
}

// OwnSentence marks redirectError's text as subflux's own.
func (redirectError) OwnSentence() {}

func (e redirectError) Unwrap() error { return e.err }
