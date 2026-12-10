package arr

import (
	"errors"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/subflux/internal/errtext"
)

// arrError is err with arrWords, since errtext.Line cannot read arrapi's
// types and arrapi's text can quote the server's.
func arrError(err error) error { return errtext.Wrap(err, arrWords) }

// arrWords is the words for the first arrapi fact in err's chain.
func arrWords(err error) (errtext.Said, bool) {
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
		return errtext.Say("the server behind the URL changed"), true
	}
	if e, ok := errors.AsType[*arrapi.UnsupportedAPIError](err); ok {
		return errtext.Say("%s", errtext.Own(unsupportedWords(e))), true
	}
	if e, ok := errors.AsType[*arrapi.RedirectRefusedError](err); ok {
		return redirectWords(e.Reason == arrapi.RedirectTooMany), true
	}
	if e, ok := errors.AsType[*arrapi.StatusError](err); ok {
		return errtext.Say("HTTP %d", e.Code), true
	}
	if e, ok := errors.AsType[*arrapi.ResponseTooLargeError](err); ok {
		return errtext.Say("%s", errtext.Own(errtext.TooLarge(e.Limit))), true
	}
	if e, ok := errors.AsType[*arrapi.DecodeError](err); ok {
		return withCause("the answer does not decode", e.Err), true
	}
	switch {
	case errors.Is(err, arrapi.ErrCommandOutcomeUnknown):
		return errtext.Say("the command's outcome is unknown"), true
	case errors.Is(err, arrapi.ErrCommandNotSent):
		return errtext.Say("the command was not sent"), true
	}
	return errtext.Said{}, false
}

// redirectWords is a refused redirect as the fix the user makes, the hop
// cap as a loop and any other refusal as another address to set url to,
// never naming the address: the server or a proxy chose it.
func redirectWords(loop bool) errtext.Said {
	if loop {
		return errtext.Say("redirects too many times; check url for a redirect loop")
	}
	return errtext.Say("redirects to another address; set url to the address it redirects to")
}

// withCause is lead, then cause's line in arr's words when there is a cause.
func withCause(lead string, cause error) errtext.Said {
	if cause == nil {
		return errtext.Say("%s", errtext.Own(lead))
	}
	return errtext.Say("%s: %w", errtext.Own(lead), arrError(cause))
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
