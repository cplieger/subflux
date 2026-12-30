// Package errtext renders an error as one line of subflux's own words, built
// from the typed facts in its chain and never from the text a library or a
// server put in it.
package errtext

import (
	"context"
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/cplieger/go/core/jsonx"
	"github.com/cplieger/go/core/textsafe"
	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/ssrf/v2"
)

const (
	// maxLine bounds a Line, in bytes.
	maxLine = 256
	// maxText bounds a Text, in bytes.
	maxText = 512
	// maxCode bounds a Code word, in bytes.
	maxCode = 64
)

// Sentence is an error whose text is its Said, which Line renders as is.
type Sentence interface {
	error
	Said() Said
}

// Said is a sentence only New, Errorf and Say build, with the Go types its
// error and Said operands' lines fell back on, which Detail gives for the line.
type Said struct {
	s     string
	types []string
}

// String is the sentence.
func (s Said) String() string { return s.s }

// Text is the sentence as a Text.
func (s Said) Text() Text { return stored(s.s) }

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
	var fb fallback
	shown := make([]any, len(args))
	for i, a := range args {
		if err, ok := a.(error); ok {
			errs = append(errs, err)
			shown[i] = facts(err, nil, &fb)
			continue
		}
		if said, ok := a.(Said); ok {
			shown[i] = fb.said(said)
			continue
		}
		shown[i] = a
	}
	return Said{s: fmt.Sprintf(strings.ReplaceAll(format, "%w", "%v"), shown...), types: fb.types}, errs
}

// Redact is s with every non-empty secret replaced, then cleaned to one
// line and cut to at most limit bytes with cut appended: redacting before
// the cut leaves no prefix of a secret the cut split.
func Redact(s Said, limit int, cut textsafe.Marker, secrets ...string) Said {
	t, _ := textsafe.SanitizeSingleLineCapped(s.s, limit, cut, secrets...)
	return Said{s: t, types: s.types}
}

// Line is err as one line of at most 256 bytes, the same under any plain
// %w a caller adds. Along err's chain it is the Said of the first Sentence,
// or at a join holding a Sentence or a Wrap, its parts' lines separated by
// "; "; else the words of the Wrap nearest the fact; else at a join, the
// lines of the parts that hold words or a typed fact; else words for the
// first typed fact err holds (a refusal, a proxy failure or a timeout of a
// call, a context end, an os operation and errno, a JSON decode, a redirect's
// unparsable Location, an end of input, a transport cause, an errno, an io/fs
// sentinel, another failed call); else "an unexpected error", whose Go type
// Detail gives. It is "" for nil.
func Line(err error) string {
	if err == nil {
		return ""
	}
	line, _ := textsafe.SanitizeSingleLineCapped(facts(err, nil, nil), maxLine, "…")
	return line
}

// unexpected is the words for an error that holds none of subflux's words
// and no typed fact.
const unexpected = "an unexpected error"

// Detail is the log attributes beside a Line, a group a log call takes under
// the key "", which makes a handler inline its members: error_type, the Go
// type of each part of err that Line reads as "an unexpected error" (the
// chain's end, a join's first part standing for the join), comma-separated,
// and cause, httpclient's code for why a call failed. Each is left out when
// it has nothing to say, and a handler drops an empty group. It goes to a log
// only, never to a condition, a job cause or an API answer.
func Detail(err error) slog.Value {
	if err == nil {
		return slog.GroupValue()
	}
	var fb fallback
	facts(err, nil, &fb)
	var attrs []slog.Attr
	if len(fb.types) > 0 {
		attrs = append(attrs, slog.String("error_type", strings.Join(fb.types, ", ")))
	}
	if c := httpclient.CauseOf(err); c != httpclient.CauseUnknown {
		attrs = append(attrs, slog.String("cause", c.String()))
	}
	return slog.GroupValue(attrs...)
}

// fallback gathers the Go types a line fell back on, for Detail; a nil
// fallback gathers nothing.
type fallback struct{ types []string }

// unexpected is the fallback words for err, whose type fb keeps.
func (fb *fallback) unexpected(err error) string {
	if fb != nil {
		if t := fmt.Sprintf("%T", err); !slices.Contains(fb.types, t) {
			fb.types = append(fb.types, t)
		}
	}
	return unexpected
}

// said is s's text, keeping the types its operands fell back on: a
// Sentence's line names what its Said printed, never what it only unwraps.
func (fb *fallback) said(s Said) string {
	if fb != nil {
		for _, t := range s.types {
			if !slices.Contains(fb.types, t) {
				fb.types = append(fb.types, t)
			}
		}
	}
	return s.s
}

// Uncut is Line's text before its cleaning and cap, for a caller that
// redacts a secret first: a cap can cut a secret its redaction then misses.
func Uncut(err error) string {
	if err == nil {
		return ""
	}
	return facts(err, nil, nil)
}

type library struct {
	err   error
	words func(error) (Said, bool)
}

func (e *library) Error() string { return e.err.Error() }
func (e *library) Unwrap() error { return e.err }

// Wrap is err with words, which Line reads err with before its typed facts;
// of nested Wraps the innermost wins, in each branch of a join on its own.
// words reads a chain through errors.Is and errors.As only. Wrap changes
// neither err's text nor what it matches, and is err itself when words
// names nothing in it, nil included.
func Wrap(err error, words func(error) (Said, bool)) error {
	if err == nil {
		return nil
	}
	if _, ok := words(err); !ok {
		return err
	}
	return &library{err: err, words: words}
}

// facts is Line's text, words being the words of the Wrap above err, if any,
// and fb gathering the types it fell back on. Under a test it panics on a
// text opening with a package prefix, so every package's tests hold each
// line, each join part and each Errorf error operand to subflux's words.
func facts(err error, words func(error) (Said, bool), fb *fallback) string {
	line, ok := named(err, words, fb)
	if !ok {
		line = fb.unexpected(chainLast(err))
	}
	if testing.Testing() {
		if p := packagePrefix.FindString(line); p != "" {
			panic(fmt.Sprintf("the line %q opens with the package prefix %q; drop it and say what failed in subflux's words", line, p))
		}
	}
	return line
}

// packagePrefix is a text opening with a Go identifier, or a dotted path of
// them, and a colon: code text, never subflux's words.
var packagePrefix = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*: `)

// named is err's line from own words, a Wrap's words or typed facts, and
// false when err holds none of them.
func named(err error, words func(error) (Said, bool), fb *fallback) (string, bool) {
	end := walk(err, words, fb)
	if end.said {
		return end.line, true
	}
	if end.words != nil {
		if said, ok := end.words(err); ok {
			return fb.said(said), true
		}
	}
	if j, ok := end.last.(interface{ Unwrap() []error }); ok {
		if line, ok := namedParts(j.Unwrap(), end.words, fb); ok {
			return line, true
		}
	}
	for _, find := range []func(error) (string, bool){callFacts, contextFacts} {
		if line, ok := find(err); ok {
			return line, true
		}
	}
	if line, ok := osFacts(err, fb); ok {
		return line, true
	}
	for _, find := range []func(error) (string, bool){decodeFacts, locationFacts, endFacts, transportFacts, errnoFacts, fsFacts, otherCallFacts} {
		if line, ok := find(err); ok {
			return line, true
		}
	}
	return "", false
}

// namedParts is the lines of the parts of a join that named reads.
func namedParts(errs []error, words func(error) (Said, bool), fb *fallback) (string, bool) {
	parts := make([]string, 0, len(errs))
	for _, e := range errs {
		if e == nil {
			continue
		}
		if line, ok := named(e, words, fb); ok {
			parts = append(parts, line)
		}
	}
	return strings.Join(parts, "; "), len(parts) > 0
}

// chainLast is the end of err's chain, read through a join's first part.
func chainLast(err error) error {
	for {
		if j, ok := err.(interface{ Unwrap() []error }); ok {
			i := slices.IndexFunc(j.Unwrap(), func(e error) bool { return e != nil })
			if i < 0 {
				return err
			}
			err = j.Unwrap()[i]
			continue
		}
		next := errors.Unwrap(err)
		if next == nil {
			return err
		}
		err = next
	}
}

// chainEnd is where walk stopped: a line when said, else the chain's last
// link (a join is one) and the words of the innermost Wrap on the chain.
type chainEnd struct {
	last  error
	words func(error) (Said, bool)
	line  string
	said  bool
}

// walk follows err's single-error chain to a Sentence or to a join holding
// own words, which give the line, else to its end.
func walk(err error, words func(error) (Said, bool), fb *fallback) chainEnd {
	for link := err; ; {
		switch e := link.(type) {
		case *library:
			words, link = e.words, e.err
			continue
		case Sentence:
			return chainEnd{last: link, words: words, line: fb.said(e.Said()), said: true}
		case interface{ Unwrap() []error }:
			if holdsOwnWords(link) {
				return chainEnd{last: link, words: words, line: partFacts(e.Unwrap(), words, fb), said: true}
			}
			return chainEnd{last: link, words: words}
		}
		next := errors.Unwrap(link)
		if next == nil {
			return chainEnd{last: link, words: words}
		}
		link = next
	}
}

// partFacts is the parts' lines of a join subflux's own words sit in.
func partFacts(errs []error, words func(error) (Said, bool), fb *fallback) string {
	parts := make([]string, 0, len(errs))
	for _, e := range errs {
		if e != nil {
			parts = append(parts, facts(e, words, fb))
		}
	}
	return strings.Join(parts, "; ")
}

// holdsOwnWords is whether a Sentence or a Wrap sits in err's tree, which
// makes a join subflux's composite rather than one library error.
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

// callFacts is a call ssrf refused, a proxy failed or a deadline ended, before
// the facts that would read its cause as a file's or the target's. A cancel
// is contextFacts', and so is a bare deadline, which no call need have met.
func callFacts(err error) (string, bool) {
	if errors.Is(err, context.Canceled) {
		return "", false
	}
	_, refused := errors.AsType[*ssrf.Error](err)
	_, proxy := errors.AsType[*ssrf.ProxyError](err)
	_, tunnel := httpclient.ProxyConnectErrorOf(err)
	if refused || proxy || tunnel || onCall(err) && errors.Is(err, context.DeadlineExceeded) {
		return unstopped(httpclient.Describe(err)), true
	}
	return "", false
}

// otherCallFacts is a failed call no other fact names, when httpclient has a
// sentence for it.
func otherCallFacts(err error) (string, bool) {
	words := httpclient.Describe(err)
	if !onCall(err) || words == httpclient.CauseUnknown.Describe() {
		return "", false
	}
	return unstopped(words), true
}

// onCall is whether err comes from an HTTP call or a socket.
func onCall(err error) bool {
	_, call := errors.AsType[*url.Error](err)
	_, socket := errors.AsType[*net.OpError](err)
	return call || socket
}

// unstopped is an httpclient sentence as it stands inside a line.
func unstopped(sentence string) string { return strings.TrimSuffix(sentence, ".") }

func transportFacts(err error) (string, bool) {
	said, ok := Transport(err)
	return said.s, ok
}

// Transport is the words for the httpclient transport cause err's chain
// holds, for a Wrap's words that name a library's error and its cause.
func Transport(err error) (Said, bool) {
	if httpclient.CauseOf(err) == httpclient.CauseUnknown {
		return Said{}, false
	}
	return Said{s: unstopped(httpclient.Describe(err))}, true
}

// Cause is the words for c alone, for a caller that kept no error.
func Cause(c httpclient.Cause) string { return unstopped(c.Describe()) }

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

// osFacts is an os operation's words and its errno's: a path, link or
// syscall error names its operation in code text, which opWords reads. A
// syscall error under a *net.OpError is a socket's, which transportFacts
// names, not a file's.
func osFacts(err error, fb *fallback) (string, bool) {
	if e, ok := errors.AsType[*fs.PathError](err); ok {
		return opWords(e.Op, "a file operation failed") + ": " + errnoWords(e.Err, fb), true
	}
	if e, ok := errors.AsType[*os.LinkError](err); ok {
		return opWords(e.Op, "a file operation failed") + ": " + errnoWords(e.Err, fb), true
	}
	if _, onSocket := errors.AsType[*net.OpError](err); onSocket {
		return "", false
	}
	if e, ok := errors.AsType[*os.SyscallError](err); ok {
		return opWords(e.Syscall, "a system call failed") + ": " + errnoWords(e.Err, fb), true
	}
	return "", false
}

// opWords is the words for an os operation or syscall name, other for one
// opNames does not hold.
func opWords(op, other string) string {
	for _, o := range opNames {
		if slices.Contains(o.ops, op) {
			return o.words
		}
	}
	return other
}

// opNames is the words for the os operations and syscall names a path, link
// or syscall error carries.
var opNames = []struct {
	words string
	ops   []string
}{
	{"could not open the file", []string{"open", "openat", "openfdat", "createtemp"}},
	{"could not read the file", []string{"read", "pread", "readat", "readfile"}},
	{"could not write the file", []string{"write", "pwrite", "writeat"}},
	{"could not close the file", []string{"close"}},
	{"could not seek in the file", []string{"seek"}},
	{"could not read the file's details", []string{"stat", "statat", "lstat", "fstat", "fstatat", "statfs"}},
	{"could not read the folder", []string{"readdir", "readdirent", "readdirnames", "getdents"}},
	{"could not create the folder", []string{"mkdir", "mkdirat", "mkdirtemp"}},
	{"could not remove the file", []string{"remove", "removeat", "RemoveAll", "unlink", "unlinkat", "rmdir"}},
	{"could not rename the file", []string{"rename", "renameat", "renameat2"}},
	{"could not link the file", []string{"link", "linkat"}},
	{"could not create the symbolic link", []string{"symlink", "symlinkat"}},
	{"could not read the symbolic link", []string{"readlink", "readlinkat"}},
	{"could not change the file's permissions", []string{"chmod", "chmodat", "fchmod", "fchmodat"}},
	{"could not change the file's owner", []string{"chown", "chownat", "fchown", "lchown", "lchownat", "fchownat"}},
	{"could not set the file's times", []string{"chtimes", "chtimesat", "utimes", "utimensat"}},
	{"could not truncate the file", []string{"truncate", "ftruncate"}},
	{"could not flush the file to disk", []string{"sync", "fsync", "fdatasync"}},
	{"could not lock the file", []string{"flock", "fcntl"}},
	{"could not map the file into memory", []string{"mmap", "munmap", "madvise"}},
	{"could not connect", []string{"connect"}},
	{"a network socket operation failed", []string{"socket", "setsockopt", "bind", "listen", "accept", "accept4"}},
}

// decodeFacts names a JSON decode failure as Decode does. A decode its reader cut
// short (jsontext wraps io.ErrUnexpectedEOF) is left to endFacts' words.
func decodeFacts(err error) (string, bool) {
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return "", false
	}
	said, ok := Decode(err)
	return said.s, ok
}

// Decode words a JSON decode failure without a byte of the document: what was
// wrong, for a value its type refuses the JSON kinds, and the byte when it is
// above 0, since a library that withholds the position (arrapi does, since the
// answer's bytes choose it) zeroes it. Only a *jsonx.Error adds where, with a map
// element as [*], since its key is document text; encoding/json's own path can hold
// one. It answers false for any other error.
func Decode(err error) (Said, bool) {
	var (
		line string
		at   int64
	)
	if e, ok := errors.AsType[*jsonx.Error](err); ok {
		line, at = kindWords(e), e.Offset
		if p := e.Path(nil); p != "" {
			line += " in " + p
		}
	} else if e, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
		line, at = typeWords(kindOf(e.Type), valueKind(e.Value)), e.Offset
	} else if e, ok := errors.AsType[*json.SyntaxError](err); ok {
		line, at = "invalid JSON", e.Offset
	} else {
		return Said{}, false
	}
	if at > 0 {
		line += " at byte " + strconv.FormatInt(at, 10)
	}
	return Said{s: line}, true
}

func kindWords(e *jsonx.Error) string {
	switch e.Kind {
	case jsonx.WrongType:
		return typeWords(e.Want, e.Got)
	case jsonx.Malformed:
		return "invalid JSON"
	case jsonx.InvalidUTF8:
		return "JSON with invalid UTF-8"
	case jsonx.DuplicateName:
		return "a JSON object with a repeated name"
	case jsonx.UnknownField:
		return "a JSON object with an unknown name"
	case jsonx.TrailingData:
		return "data after the JSON value"
	case jsonx.NullItem:
		return "a JSON null in a list that takes none"
	case jsonx.TooLong, jsonx.TooManyElements, jsonx.TooDeep:
		return "JSON over a decoding limit"
	}
	return "JSON that does not decode"
}

// typeWords says that a value of the JSON kind got stands where want belongs, "" for
// one that is not known.
func typeWords(want, got string) string {
	switch {
	case want == "" || got == "":
		return "a JSON value that does not fit the expected type"
	case want == got:
		return "a JSON " + got + " that does not fit the expected type"
	}
	return "a JSON " + got + " where " + article(want) + " " + want + " belongs"
}

// JSON kinds; the first two take "an".
const (
	kindArray  = "array"
	kindObject = "object"
	kindString = "string"
)

// valueKind is the JSON kind an UnmarshalTypeError names, "" for any other word: a
// type that decodes itself can put the document's text there.
func valueKind(value string) string {
	switch kind, _, _ := strings.Cut(value, " "); kind {
	case kindString, "number", kindObject, kindArray, "null":
		return kind
	case "bool":
		return "boolean"
	}
	return ""
}

// kindOf is the JSON kind t takes, "" for one that decodes itself or takes any.
func kindOf(t reflect.Type) string {
	if t == nil || reflect.PointerTo(t).Implements(reflect.TypeFor[json.Unmarshaler]()) || reflect.PointerTo(t).Implements(reflect.TypeFor[encoding.TextUnmarshaler]()) {
		return ""
	}
	switch t.Kind() {
	case reflect.Bool:
		return "boolean"
	case reflect.String:
		return kindString
	case reflect.Struct, reflect.Map:
		return kindObject
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 && t.Kind() == reflect.Slice {
			return kindString // base64
		}
		return kindArray
	case reflect.Pointer:
		return kindOf(t.Elem())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr, reflect.Float32, reflect.Float64:
		return "number"
	}
	return ""
}

// article is the indefinite article of a JSON kind word.
func article(kind string) string {
	if kind == kindObject || kind == kindArray {
		return "an"
	}
	return "a"
}

// locationFacts is net/http's error for a redirect whose Location does not
// parse, whose text quotes that Location. httpclient's Describe has no sentence
// for it: once it has one, this goes.
func locationFacts(err error) (string, bool) {
	if e, ok := errors.AsType[*url.Error](err); ok && e.Err != nil && strings.HasPrefix(e.Err.Error(), "failed to parse Location header") {
		return "the redirect's Location header does not parse", true
	}
	return "", false
}

func errnoWords(err error, fb *fallback) string {
	if e, ok := errors.AsType[syscall.Errno](err); ok {
		return e.Error()
	}
	return fb.unexpected(err)
}

// TooLarge is the words for an answer over its limit of limit bytes.
func TooLarge(limit int64) string {
	return "the answer is over its " + strconv.FormatInt(limit, 10) + "-byte limit"
}

// Text is a line built only here: a Code word, the Line of an error (Of), a
// Said (Said.Text) or a List of Texts. The zero Text is empty.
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
