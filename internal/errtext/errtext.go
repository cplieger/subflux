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

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/ssrf/v2"
	"github.com/cplieger/go/textsafe"
)

const (
	// maxLine bounds a Line, in bytes.
	maxLine = 256
	// maxText bounds a Text, in bytes: an alert's bound.
	maxText = 512
	// maxCode bounds a Code word, in bytes.
	maxCode = 64
)

// Sentence is an error whose text is its Said, which Line renders as is.
type Sentence interface {
	error
	Said() Said
}

// Said is a sentence only New, Errorf and Say build.
type Said struct{ s string }

// String is the sentence.
func (s Said) String() string { return s.s }

// Value is an Errorf or Say operand the caller marked as its own words.
type Value struct{ s string }

// Own marks s as subflux's own words (a configured id, an operation or
// field name, a code word) and checks nothing: the caller owns that s holds
// no text a server, a library or a file supplied, since the call-site test
// does not read Own's argument.
func Own(s string) Value { return Value{s: s} }

// Numeric marks s, an id a server chose, as shown only when it is 1 to 20
// ASCII digits; any other s shows as "?", since a server can echo anything,
// a credential included, in an id.
func Numeric(s string) Value {
	if s == "" || len(s) > 20 || strings.ContainsFunc(s, func(r rune) bool { return r < '0' || r > '9' }) {
		return Value{s: "?"}
	}
	return Value{s: s}
}

// String is the value.
func (v Value) String() string { return v.s }

// sentence is the error New and Errorf build.
type sentence struct {
	said Said
	errs []error
}

func (e *sentence) Error() string   { return e.said.s }
func (e *sentence) Unwrap() []error { return e.errs }
func (e *sentence) Said() Said      { return e.said }

// New is a Sentence error whose text is text, a constant.
func New(text string) error { return &sentence{said: Said{s: text}} }

// Errorf is fmt.Errorf's Sentence over a constant format: every error
// operand renders as its Uncut text, uncapped, and is wrapped, %w included.
// Every other operand is a constant, a number or bool (of a subflux type when
// named), a Value or a Said; testrig's TestSentenceOperands holds every call
// site to that. An error operand formats as a string, so %T of one prints
// string.
func Errorf(format string, args ...any) error {
	said, errs := say(format, args)
	return &sentence{said: said, errs: errs}
}

// Say is Errorf's sentence alone, for a type that is a Sentence by its own
// fields and unwraps them itself.
func Say(format string, args ...any) Said {
	said, _ := say(format, args)
	return said
}

func say(format string, args []any) (Said, []error) {
	var errs []error
	shown := make([]any, len(args))
	for i, a := range args {
		if err, ok := a.(error); ok {
			errs = append(errs, err)
			shown[i] = Uncut(err)
			continue
		}
		shown[i] = a
	}
	return Said{s: fmt.Sprintf(strings.ReplaceAll(format, "%w", "%v"), shown...)}, errs
}

// Redact is s with every non-empty secret replaced, then cleaned to one
// line and cut to at most limit bytes with cut appended: redacting before
// the cut leaves no prefix of a secret the cut split.
func Redact(s Said, limit int, cut textsafe.Marker, secrets ...string) Said {
	t, _ := textsafe.RedactSingleLineCapped(s.s, limit, cut, secrets...)
	return Said{s: t}
}

// Line is err as one line of at most 256 bytes: for a join that is no
// Sentence, the words of a Wrap above it that name it whole, unless a
// Sentence or a Wrap sits inside it, else its parts' lines separated by
// "; "; else the Said of the first
// Sentence in its chain, else the words a Wrap in its chain gives it, else
// words for the first typed fact it holds (a context end, an ssrf refusal,
// an os operation and errno, a JSON decode, a redirect's unparsable
// Location, an end of input, an httpclient transport cause, an errno, an
// io/fs sentinel), else err's Go type. It is "" for a nil err.
func Line(err error) string {
	if err == nil {
		return ""
	}
	line, _ := textsafe.SanitizeSingleLineCapped(facts(err, nil), maxLine, "…")
	return line
}

// Uncut is Line's text before its cleaning and cap, for a caller that
// redacts a secret first: a cap can cut a secret its redaction then misses.
func Uncut(err error) string {
	if err == nil {
		return ""
	}
	return facts(err, nil)
}

type library struct {
	err   error
	words func(error) (Said, bool)
}

func (e *library) Error() string { return e.err.Error() }
func (e *library) Unwrap() error { return e.err }

// Wrap is err with words, which Line tries at every link of err's chain
// before its own facts; of nested Wraps, the one nearest the fact wins, in
// each branch of a join on its own. words reads a chain through errors.Is
// and errors.As only. Wrap changes neither err's text nor what it matches,
// and is err itself when words names nothing in it, nil included.
func Wrap(err error, words func(error) (Said, bool)) error {
	if err == nil {
		return nil
	}
	if _, ok := words(err); !ok {
		return err
	}
	return &library{err: err, words: words}
}

// facts is err's line, words being the words of the Wrap above err, if any.
func facts(err error, words func(error) (Said, bool)) string {
	if l, ok := err.(*library); ok {
		return facts(l.err, l.words)
	}
	if line, ok := joinFacts(err, words); ok {
		return line
	}
	if s, ok := errors.AsType[Sentence](err); ok {
		return s.Said().String()
	}
	if words = nearest(err, words); words != nil {
		if said, ok := words(err); ok {
			return said.String()
		}
	}
	for _, find := range []func(error) (string, bool){ssrfFacts, contextFacts, osFacts, decodeFacts, locationFacts, endFacts, transportFacts, errnoFacts, fsFacts} {
		if line, ok := find(err); ok {
			return line
		}
	}
	return fmt.Sprintf("%T", err)
}

// nearest is the words of the Wrap nearest the end of err's single-error
// chain, else of the first Wrap below the join that ends it, else words.
func nearest(err error, words func(error) (Said, bool)) func(error) (Said, bool) {
	for err != nil {
		if l, ok := err.(*library); ok {
			words = l.words
		}
		if _, ok := err.(interface{ Unwrap() []error }); ok {
			if l, ok := errors.AsType[*library](err); ok {
				return l.words
			}
			return words
		}
		err = errors.Unwrap(err)
	}
	return words
}

// joinFacts is the line of a join that is no Sentence. A library's join
// (bolttable's "%w: %w" of ErrCommit and an errno) is one error its words
// read whole; subflux's own words inside it make it a composite, whose parts
// each speak.
func joinFacts(err error, words func(error) (Said, bool)) (string, bool) {
	j, ok := err.(interface{ Unwrap() []error })
	if !ok {
		return "", false
	}
	if _, own := err.(Sentence); own {
		return "", false
	}
	if words != nil && !holdsOwnWords(err) {
		if said, ok := words(err); ok {
			return said.String(), true
		}
	}
	parts := make([]string, 0, len(j.Unwrap()))
	for _, e := range j.Unwrap() {
		if e != nil {
			parts = append(parts, facts(e, words))
		}
	}
	return strings.Join(parts, "; "), true
}

func holdsOwnWords(err error) bool {
	_, said := errors.AsType[Sentence](err)
	_, wrapped := errors.AsType[*library](err)
	return said || wrapped
}

func contextFacts(err error) (string, bool) {
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled", true
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline exceeded", true
	}
	return "", false
}

func ssrfFacts(err error) (string, bool) {
	e, ok := errors.AsType[*ssrf.Error](err)
	switch {
	case !ok:
		return "", false
	case e.Kind == ssrf.KindDNSFailed:
		return "the host name did not resolve", true
	case e.Kind == ssrf.KindTooManyRedirects:
		return "too many redirects", true
	}
	return "the address is refused (" + ssrfWords(e.Kind) + ")", true
}

func transportFacts(err error) (string, bool) {
	said, ok := Transport(err)
	return said.s, ok
}

// Transport is the words for the httpclient transport cause err's chain
// holds, for a Wrap's words that name a library's error and its cause.
func Transport(err error) (Said, bool) {
	if c := httpclient.CauseOf(err); c != httpclient.CauseUnknown {
		return Said{s: transportWords(c)}, true
	}
	return Said{}, false
}

// endFacts is an end of input: before transportFacts, whose CauseOf reads a
// cut read as a reset connection, though a file read cuts too.
func endFacts(err error) (string, bool) {
	switch {
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "unexpected end of input", true
	case errors.Is(err, io.EOF):
		return "end of input", true
	}
	return "", false
}

// errnoFacts is a bare errno.
func errnoFacts(err error) (string, bool) {
	if e, ok := errors.AsType[syscall.Errno](err); ok {
		return e.Error(), true
	}
	return "", false
}

// fsFacts is an io/fs sentinel a library wrapped in its own text, such as
// a refused existing path.
func fsFacts(err error) (string, bool) {
	for _, sentinel := range []error{fs.ErrExist, fs.ErrNotExist, fs.ErrPermission, fs.ErrClosed, fs.ErrInvalid} {
		if errors.Is(err, sentinel) {
			return sentinel.Error(), true
		}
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

// decodeFacts names a JSON decode failure. A syntax error's Offset of 0 is no
// position: encoding/json reports at least 1, and a library that withholds the
// position (arrapi does, since the answer's bytes choose it) zeroes it.
func decodeFacts(err error) (string, bool) {
	if e, ok := errors.AsType[*json.SyntaxError](err); ok {
		if e.Offset <= 0 {
			return "invalid JSON", true
		}
		return "invalid JSON at byte " + strconv.FormatInt(e.Offset, 10), true
	}
	if e, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
		return "JSON does not decode into " + e.Type.String(), true
	}
	return "", false
}

// locationFacts is net/http's error for a redirect whose Location does not
// parse, whose text quotes that Location.
func locationFacts(err error) (string, bool) {
	if e, ok := errors.AsType[*url.Error](err); ok && e.Err != nil && strings.HasPrefix(e.Err.Error(), "failed to parse Location header") {
		return "the redirect's Location header does not parse", true
	}
	return "", false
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
		return "a disallowed scheme"
	case ssrf.KindEmptyHost:
		return "no host"
	case ssrf.KindLocalhost, ssrf.KindBareHostname, ssrf.KindNonPublicIP, ssrf.KindPolicyDenied:
		return "not a public host"
	case ssrf.KindBadPort:
		return "a port outside the allowed ones"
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
