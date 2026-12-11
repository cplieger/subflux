package arr_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/cplieger/arrapi/v4"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/arr"
)

func TestClassifiedTextIsTypedFactsOnly(t *testing.T) {
	marker := errors.New("MARKER")
	status := &arrapi.StatusError{Code: 500, Message: "MARKER", Body: `{"message":"MARKER"}`, Path: "/api/v3/MARKER"}
	cases := map[string]struct {
		err  error
		want string
	}{
		"an untyped error":           {marker, "*errors.errorString"},
		"a status":                   {fmt.Errorf("MARKER: %w", status), "HTTP 500"},
		"a status in a join":         {errors.Join(marker, status), "HTTP 500"},
		"a cap":                      {&arrapi.ResponseTooLargeError{Path: "/MARKER", Limit: 1024}, "the answer is over its 1024-byte limit"},
		"a decode":                   {&arrapi.DecodeError{Err: &json.SyntaxError{Offset: 7}, Path: "/api/v3/MARKER"}, "the answer does not decode: invalid JSON at byte 7"},
		"a decode as arrapi says it": {&arrapi.DecodeError{Err: &json.SyntaxError{Offset: 0}, Path: "/api/v3/MARKER"}, "the answer does not decode: invalid JSON"},
		"a decode with no cause":     {&arrapi.DecodeError{Path: "/api/v3/MARKER"}, "the answer does not decode"},
		"a wrong app":                {&arrapi.UnsupportedAPIError{Reason: arrapi.ReasonWrongApp, App: "MARKER", Version: "MARKER", Want: "Radarr"}, "the URL answers as another application"},
		"a wrong app, odd want":      {&arrapi.UnsupportedAPIError{Reason: arrapi.ReasonWrongApp, App: "MARKER", Want: "MARKER"}, "the URL answers as another application"},
		"a check":                    {&arrapi.CheckError{Reason: arrapi.CheckKey, Err: &arrapi.StatusError{Code: 401, Message: "MARKER"}}, "the credentials are refused: HTTP 401"},
		"a check without cause":      {&arrapi.CheckError{Reason: arrapi.CheckServer}, "the server failed"},
		"a grab":                     {&arrapi.GrabError{Reason: arrapi.GrabUnmapped, Err: &arrapi.StatusError{Code: 404, Body: "MARKER"}}, "grab refused (not mapped): HTTP 404"},
		"a grab without status":      {&arrapi.GrabError{Reason: arrapi.GrabNotCached}, "grab refused (not in the search cache)"},
		"a server change":            {&arrapi.ServerChangedError{Origin: "https://MARKER", From: "MARKER", To: "MARKER2"}, "the server behind the URL changed"},
		"a command verdict":          {fmt.Errorf("MARKER: %w", arrapi.ErrCommandOutcomeUnknown), "rescan outcome unknown: the command's outcome is unknown"},
		"a command not sent":         {fmt.Errorf("MARKER: %w", arrapi.ErrCommandNotSent), "the command was not sent"},
		"an own sentence in a chain": {fmt.Errorf("MARKER: %w", errtext.New("own words")), "own words"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			se := arr.Classify(c.err)
			if got := errtext.Line(se.Err); got != c.want {
				t.Errorf("Line(Classify(...).Err) = %q, want %q", got, c.want)
			}
			if se.Detail != c.want {
				t.Errorf("Classify(...).Detail = %q, want %q", se.Detail, c.want)
			}
			if got := errtext.Line(se); strings.Contains(got, "MARKER") {
				t.Errorf("Line = %q holds a server's or library's text", got)
			}
			if !errors.Is(se, c.err) {
				t.Errorf("Classify(...) does not wrap %v", c.err)
			}
		})
	}
}

// TestClassifiedErrorIsTheError pins that arr's words come from errtext.Wrap:
// the classified error keeps arrapi's error and is no Sentence of arr's own.
func TestClassifiedErrorIsTheError(t *testing.T) {
	status := &arrapi.StatusError{Code: 500, Message: "MARKER"}
	se := arr.Classify(status)
	if _, ok := errors.AsType[errtext.Sentence](se.Err); ok || se.Err.Error() != status.Error() || !errors.Is(se.Err, status) {
		t.Errorf("Classify(...).Err = %q, want a Wrap of the status error", se.Err)
	}
}

// TestRefusedRedirectIsTheError pins a refused redirect's line, class and
// chain: the classified error keeps arrapi's refusal and is no Sentence.
func TestRefusedRedirectIsTheError(t *testing.T) {
	for reason, want := range map[arrapi.RedirectReason]string{
		arrapi.RedirectTooMany:      "redirects too many times; check url for a redirect loop",
		arrapi.RedirectOtherOrigin:  "redirects to another address; set url to the address it redirects to",
		arrapi.RedirectHTTPSUpgrade: "redirects to another address; set url to the address it redirects to",
	} {
		refused := &arrapi.RedirectRefusedError{Path: "/api/MARKER", Origin: "https://MARKER", URL: "https://MARKER/sonarr", Followed: 5, Reason: reason}
		se := arr.Classify(fmt.Errorf("MARKER: %w", refused))
		_, said := errors.AsType[errtext.Sentence](se.Err)
		got, ok := errors.AsType[*arrapi.RedirectRefusedError](se)
		if se.Cause != mediasource.Protocol || errtext.Line(se.Err) != want || said || !ok || got != refused {
			t.Errorf("reason %d: %v %q, Sentence %v, refusal %v; want protocol %q over the refusal", reason, se.Cause, errtext.Line(se.Err), said, ok, want)
		}
	}
}
