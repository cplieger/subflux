package mediaserver

import (
	"fmt"
	"io"
	"log/slog"
	"path/filepath"

	"github.com/cplieger/subflux/internal/mediasource"
)

// ServerText is text a media server reported, such as a library folder, or
// a path holding some. Every way of printing it (each fmt verb, slog, text
// and JSON marshalling) gives a placeholder, so it reaches no error, log
// line or report by accident. Unredacted is its value, for comparing it and
// sending it to the server; bound is the one way it reaches text a person
// reads. TestServerTextStaysTyped refuses any other way out.
type ServerText string

const serverTextShown = "[server text]"

// String is the placeholder.
func (ServerText) String() string { return serverTextShown }

// GoString is the placeholder, for %#v.
func (ServerText) GoString() string { return serverTextShown }

// Format writes the placeholder for every verb.
func (ServerText) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, serverTextShown) }

// LogValue is the placeholder.
func (ServerText) LogValue() slog.Value { return slog.StringValue(serverTextShown) }

// MarshalText is the placeholder.
func (ServerText) MarshalText() ([]byte, error) { return []byte(serverTextShown), nil }

// Unredacted is t's value.
func (t ServerText) Unredacted() string { return string(t) }

// join is t, a server folder, with rel, a path below it, appended.
func (t ServerText) join(rel string) ServerText { return ServerText(filepath.Join(string(t), rel)) }

// under is t, a relative path, placed under subflux's folder dir.
func (t ServerText) under(dir string) ServerText { return ServerText(filepath.Join(dir, string(t))) }

// below answers t's path relative to base, and whether base contains t.
func (t ServerText) below(base ServerText) (ServerText, bool) {
	rel, err := filepath.Rel(string(base), string(t))
	return ServerText(rel), err == nil && contains(string(base), string(t))
}

// holds reports whether t, a clean absolute path, contains p by
// component.
func (t ServerText) holds(p ServerText) bool { return contains(string(t), string(p)) }

// inside reports whether the clean absolute dir contains t by component.
func (t ServerText) inside(dir string) bool { return contains(dir, string(t)) }

func (t ServerText) valid() bool        { return mediasource.ValidPath(string(t)) }
func (t ServerText) segments() []string { return segments(string(t)) }
