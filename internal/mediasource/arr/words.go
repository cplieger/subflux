package arr

import (
	"errors"
	"strconv"

	"github.com/cplieger/arrapi/v3"
	"github.com/cplieger/subflux/internal/errtext"
)

// arrError is an arrapi error as an errtext.Sentence: its text is the
// typed facts of err's chain, never the text arrapi or the server put in
// it, since errtext.Line cannot read arrapi's types.
type arrError struct{ err error }

func (e arrError) Error() string { return e.Said().String() }
func (e arrError) Unwrap() error { return e.err }

// Said is words, built of this file's fixed words, numbers and errtext lines.
func (e arrError) Said() errtext.Said { return errtext.Say("%s", errtext.Own(words(e.err))) }

// words is the first own Sentence in err's chain, else its first arrapi
// fact, else errtext.Line.
func words(err error) string {
	if s, ok := errors.AsType[errtext.Sentence](err); ok {
		return s.Said().String()
	}
	if line, ok := arrFacts(err); ok {
		return line
	}
	return errtext.Line(err)
}

// arrFacts is words for the first arrapi fact in err's chain.
func arrFacts(err error) (string, bool) {
	if e, ok := errors.AsType[*arrapi.CheckError](err); ok {
		return withCause(checkWords(e.Reason), e.Err), true
	}
	if e, ok := errors.AsType[*arrapi.GrabError](err); ok {
		var inner error // a nil *StatusError boxed as an error is not nil
		if e.Err != nil {
			inner = e.Err
		}
		return withCause("grab refused ("+grabWords(e.Reason)+")", inner), true
	}
	if _, ok := errors.AsType[*arrapi.ServerChangedError](err); ok {
		return "the server behind the URL changed", true
	}
	if e, ok := errors.AsType[*arrapi.UnsupportedAPIError](err); ok {
		return unsupportedWords(e), true
	}
	if e, ok := errors.AsType[*arrapi.StatusError](err); ok {
		return "HTTP " + strconv.Itoa(e.Code), true
	}
	if e, ok := errors.AsType[*arrapi.ResponseTooLargeError](err); ok {
		return errtext.TooLarge(e.Limit), true
	}
	if e, ok := errors.AsType[*arrapi.DecodeError](err); ok {
		return withCause("the answer does not decode", e.Err), true
	}
	switch {
	case errors.Is(err, arrapi.ErrCommandOutcomeUnknown):
		return "the command's outcome is unknown", true
	case errors.Is(err, arrapi.ErrCommandNotSent):
		return "the command was not sent", true
	}
	return "", false
}

// withCause is lead, then cause's words when there is one.
func withCause(lead string, cause error) string {
	if cause == nil {
		return lead
	}
	return lead + ": " + words(cause)
}

func checkWords(r arrapi.CheckReason) string {
	switch r {
	case arrapi.CheckKey:
		return "the API key is refused"
	case arrapi.CheckBasePath:
		return "nothing answers at the URL's path"
	case arrapi.CheckURL:
		return "the URL is wrong or unreachable"
	case arrapi.CheckWrongApp:
		return "the URL answers as another application"
	case arrapi.CheckUnsupported:
		return "the application cannot be read"
	case arrapi.CheckNotArrAPI:
		return "the URL does not answer as the Sonarr or Radarr API"
	case arrapi.CheckServer:
		return "the server failed"
	}
	return "the connection check failed"
}

func grabWords(r arrapi.GrabReason) string {
	switch r {
	case arrapi.GrabNotCached:
		return "not in the search cache"
	case arrapi.GrabUnmapped:
		return "not mapped"
	case arrapi.GrabUnavailable:
		return "unavailable from the indexer"
	}
	return "refused"
}

// unsupportedWords names the app the client expected only when Want is
// one of arrapi's own two names; App and Version are the server's text.
func unsupportedWords(e *arrapi.UnsupportedAPIError) string {
	switch e.Reason {
	case arrapi.ReasonV5Unreachable:
		return "the announced API path does not answer: let it through the reverse proxy"
	case arrapi.ReasonUnsupportedVersion:
		return "the server's version is not supported"
	case arrapi.ReasonUnknownGeneration:
		return "the server announces an API generation that cannot be read"
	case arrapi.ReasonWrongApp:
		if e.Want == "Sonarr" || e.Want == "Radarr" {
			return "the URL answers as another application, not " + e.Want
		}
		return "the URL answers as another application"
	case arrapi.ReasonNotAPI:
		return "the URL answers with a web page or other content: check its base path"
	case arrapi.ReasonNoVersionHeader:
		return "the answer carries no X-Application-Version: let the header through the reverse proxy"
	}
	return "the API cannot be read"
}
