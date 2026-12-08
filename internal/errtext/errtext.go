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
	"net/url"
	"os"
	"strconv"
	"strings"
	"syscall"

	"github.com/cplieger/go/httpclient"
	"github.com/cplieger/go/ssrf"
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

// own is an error whose text is a sentence subflux wrote.
type own struct {
	msg  string
	errs []error
}

func (e *own) Error() string   { return e.msg }
func (e *own) Unwrap() []error { return e.errs }
func (*own) OwnSentence()      {}

// New is a Sentence error whose text is text, which the caller writes in
// its own words.
func New(text string) error { return &own{msg: text} }

// Errorf is fmt.Errorf's Sentence: every error argument renders as its Line
// and is wrapped, %w included, so the text holds no error text a library or
// a server wrote; every other argument is the caller's to keep to its own
// words.
func Errorf(format string, args ...any) error {
	var errs []error
	shown := make([]any, len(args))
	for i, a := range args {
		if err, ok := a.(error); ok {
			errs = append(errs, err)
			shown[i] = Line(err)
			continue
		}
		shown[i] = a
	}
	return &own{msg: fmt.Sprintf(strings.ReplaceAll(format, "%w", "%v"), shown...), errs: errs}
}

// Line is err as one line of at most 256 bytes: the Error text of the first
// Sentence in its chain, else words for the first typed fact it holds (a
// plexapi answer, a context end, an ssrf refusal, an os operation and errno,
// a JSON decode, a redirect's unparsable Location, an httpclient transport
// cause), else err's Go type. It is "" for a nil err. An adapter whose library is confined to it renders that
// library's errors as a Sentence.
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
	if line, ok := plexFacts(err); ok {
		return line
	}
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline exceeded"
	}
	if e, ok := errors.AsType[*ssrf.Error](err); ok {
		return "the address is refused (" + ssrfWords(e.Kind) + ")"
	}
	if line, ok := osFacts(err); ok {
		return line
	}
	if line, ok := decodeFacts(err); ok {
		return line
	}
	if badLocation(err) {
		return "the redirect's Location header does not parse"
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

func plexFacts(err error) (string, bool) {
	if e, ok := errors.AsType[*plexapi.StatusError](err); ok {
		return "HTTP " + strconv.Itoa(e.Code), true
	}
	if e, ok := errors.AsType[*plexapi.ResponseTooLargeError](err); ok {
		return TooLarge(e.Limit), true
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

// badLocation reports net/http's error for a redirect whose Location does
// not parse, whose text quotes that Location.
func badLocation(err error) bool {
	e, ok := errors.AsType[*url.Error](err)
	return ok && e.Err != nil && strings.HasPrefix(e.Err.Error(), "failed to parse Location header")
}

func errnoWords(err error) string {
	if e, ok := errors.AsType[syscall.Errno](err); ok {
		return e.Error()
	}
	return fmt.Sprintf("%T", err)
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

// TooLarge is the words for an answer over its limit of limit bytes.
func TooLarge(limit int64) string {
	return "the answer is over its " + strconv.FormatInt(limit, 10) + "-byte limit"
}

func ssrfWords(k ssrf.ErrorKind) string {
	switch k {
	case ssrf.KindInvalidURL, ssrf.KindInvalidHost:
		return "not a valid URL"
	case ssrf.KindBadScheme:
		return "not http or https"
	case ssrf.KindEmptyHost:
		return "no host"
	case ssrf.KindLocalhost, ssrf.KindBareHostname, ssrf.KindNonPublicIP, ssrf.KindPolicyDenied:
		return "not a public host"
	case ssrf.KindDNSFailed:
		return "the host name did not resolve"
	case ssrf.KindBadPort:
		return "a port outside the allowed ones"
	case ssrf.KindTooManyRedirects:
		return "too many redirects"
	}
	return "refused"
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
