// Package errtext renders an error as one line of subflux's own words, built
// from the typed facts in its chain and never from the text a library or a
// server put in it.
package errtext

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"

	"github.com/cplieger/arrapi/v3"
	"github.com/cplieger/go/httpclient"
	"github.com/cplieger/go/textsafe"
	"github.com/cplieger/plexapi/v3"
)

const (
	// maxLine bounds a Line, in bytes.
	maxLine = 256
	// maxText bounds a Text, in bytes: an alert's bound.
	maxText = 512
	// maxCode bounds a Code word, in bytes.
	maxCode = 64
)

// Sentence is an error type whose Error text is subflux's own sentence,
// which Line renders as is: the type builds it from its own fields and the
// Line of any error it wraps.
type Sentence interface {
	error
	OwnSentence()
}

// Line is err as one line of at most 256 bytes: the Error text of the first
// Sentence in its chain, else words for the first typed fact it holds (an
// arrapi or plexapi answer, a context end, an os operation and errno, a JSON
// decode, an httpclient transport cause), else err's Go type. It is "" for a
// nil err.
func Line(err error) string {
	if err == nil {
		return ""
	}
	line, _ := textsafe.SanitizeSingleLineCapped(facts(err), maxLine, "…")
	return line
}

func facts(err error) string {
	if s, ok := errors.AsType[Sentence](err); ok {
		return s.Error()
	}
	if line, ok := arrFacts(err); ok {
		return line
	}
	if line, ok := plexFacts(err); ok {
		return line
	}
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline exceeded"
	}
	if line, ok := osFacts(err); ok {
		return line
	}
	if line, ok := decodeFacts(err); ok {
		return line
	}
	if c := httpclient.CauseOf(err); c != httpclient.CauseUnknown {
		return transportWords(c)
	}
	if e, ok := errors.AsType[syscall.Errno](err); ok {
		return e.Error()
	}
	switch {
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "unexpected end of input"
	case errors.Is(err, io.EOF):
		return "end of input"
	}
	return fmt.Sprintf("%T", err)
}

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
		return unsupportedWords(e.Reason), true
	}
	if e, ok := errors.AsType[*arrapi.StatusError](err); ok {
		return "HTTP " + strconv.Itoa(e.Code), true
	}
	if e, ok := errors.AsType[*arrapi.ResponseTooLargeError](err); ok {
		return tooLarge(e.Limit), true
	}
	if e, ok := errors.AsType[*arrapi.DecodeError](err); ok {
		return e.Error(), true
	}
	switch {
	case errors.Is(err, arrapi.ErrCommandOutcomeUnknown):
		return "the command's outcome is unknown", true
	case errors.Is(err, arrapi.ErrCommandNotSent):
		return "the command was not sent", true
	}
	return "", false
}

func plexFacts(err error) (string, bool) {
	if e, ok := errors.AsType[*plexapi.StatusError](err); ok {
		return "HTTP " + strconv.Itoa(e.Code), true
	}
	if e, ok := errors.AsType[*plexapi.ResponseTooLargeError](err); ok {
		return tooLarge(e.Limit), true
	}
	if errors.Is(err, plexapi.ErrNotFound) {
		return "not found", true
	}
	return "", false
}

func osFacts(err error) (string, bool) {
	if e, ok := errors.AsType[*fs.PathError](err); ok {
		return e.Op + ": " + errnoWords(e.Err), true
	}
	if e, ok := errors.AsType[*os.LinkError](err); ok {
		return e.Op + ": " + errnoWords(e.Err), true
	}
	if e, ok := errors.AsType[*os.SyscallError](err); ok {
		return e.Syscall + ": " + errnoWords(e.Err), true
	}
	return "", false
}

func decodeFacts(err error) (string, bool) {
	if e, ok := errors.AsType[*json.SyntaxError](err); ok {
		return "invalid JSON at byte " + strconv.FormatInt(e.Offset, 10), true
	}
	if e, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
		return "JSON does not decode into " + e.Type.String(), true
	}
	return "", false
}

// withCause is lead, then the Line of cause when there is one.
func withCause(lead string, cause error) string {
	if cause == nil {
		return lead
	}
	return lead + ": " + facts(cause)
}

func errnoWords(err error) string {
	if e, ok := errors.AsType[syscall.Errno](err); ok {
		return e.Error()
	}
	return fmt.Sprintf("%T", err)
}

func tooLarge(limit int64) string {
	return "the answer is over its " + strconv.FormatInt(limit, 10) + "-byte limit"
}

func transportWords(c httpclient.Cause) string {
	switch c {
	case httpclient.CauseDNS:
		return "the host name did not resolve"
	case httpclient.CauseRefused:
		return "the connection was refused"
	case httpclient.CauseReset:
		return "the connection was reset"
	case httpclient.CauseTimeout:
		return "timed out"
	case httpclient.CauseTLS:
		return "the TLS handshake failed"
	case httpclient.CauseTooLarge:
		return "a body is over its limit"
	}
	return "transport failed (" + c.String() + ")"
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

func unsupportedWords(r arrapi.UnsupportedReason) string {
	switch r {
	case arrapi.ReasonV5Unreachable:
		return "the announced API path does not answer: let it through the reverse proxy"
	case arrapi.ReasonUnsupportedVersion:
		return "the server's version is not supported"
	case arrapi.ReasonUnknownGeneration:
		return "the server announces an API generation that cannot be read"
	case arrapi.ReasonWrongApp:
		return "the URL answers as another application"
	case arrapi.ReasonNotAPI:
		return "the URL answers with a web page or other content: check its base path"
	case arrapi.ReasonNoVersionHeader:
		return "the answer carries no X-Application-Version: let the header through the reverse proxy"
	}
	return "the API cannot be read"
}

// Text is a line built only here: a Code word, the Line of an error (Of), or
// a List of Texts. The zero Text is empty.
type Text struct{ s string }

// Code is word as a Text when word is one to 64 lowercase ASCII letters,
// digits and underscores, the wire code grammar; any other word gives the
// zero Text.
func Code(word string) Text {
	if word == "" || len(word) > maxCode {
		return Text{}
	}
	for i := range len(word) {
		switch c := word[i]; {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '_':
		default:
			return Text{}
		}
	}
	return Text{s: word}
}

// Of is Line(err) as a Text.
func Of(err error) Text { return Text{s: Line(err)} }

// List is the non-empty parts separated by commas, cut to 512 bytes.
func List(parts ...Text) Text {
	words := make([]string, 0, len(parts))
	for _, p := range parts {
		if p.s != "" {
			words = append(words, p.s)
		}
	}
	return stored(strings.Join(words, ","))
}

// String is the text.
func (t Text) String() string { return t.s }

// MarshalText writes the text.
func (t Text) MarshalText() ([]byte, error) { return []byte(t.s), nil }

// UnmarshalText reads a text MarshalText wrote, cleaned to one line of at
// most 512 bytes again, since a stored copy can be edited.
func (t *Text) UnmarshalText(b []byte) error {
	*t = stored(string(b))
	return nil
}

func stored(s string) Text {
	line, _ := textsafe.SanitizeSingleLineCapped(s, maxText, "…")
	return Text{s: line}
}
