package mediaserver

import (
	"path/filepath"

	"github.com/cplieger/go/core/pathinside"
	"github.com/cplieger/subflux/internal/mediasource"
)

// ServerText is text a media server reported, such as a library folder, or
// a path holding some. It is never converted to an interface, alone or
// inside a value holding it, so it reaches no fmt, slog or encoding call,
// and so no error, log line or report. Unredacted is its value, for
// comparing it and sending it to the server; bound is the one way it
// reaches text a person reads. TestServerTextStaysTyped refuses any other
// way out.
type ServerText string

// Unredacted is t's value.
func (t ServerText) Unredacted() string { return string(t) }

// join is t, a server folder, with rel, a path below it, appended.
func (t ServerText) join(rel string) ServerText { return ServerText(filepath.Join(string(t), rel)) }

// under is t, a relative path, placed under subflux's folder dir.
func (t ServerText) under(dir string) ServerText { return ServerText(filepath.Join(dir, string(t))) }

// below answers t's path relative to base, and whether base contains t.
func (t ServerText) below(base ServerText) (ServerText, bool) {
	rel, err := filepath.Rel(string(base), string(t))
	return ServerText(rel), err == nil && pathinside.Root(string(base)).Contains(string(t))
}

// holds reports whether t, a clean absolute path, contains p by
// component.
func (t ServerText) holds(p ServerText) bool { return pathinside.Root(string(t)).Contains(string(p)) }

// inside reports whether the clean absolute dir contains t by component.
func (t ServerText) inside(dir string) bool { return pathinside.Root(dir).Contains(string(t)) }

func (t ServerText) valid() bool        { return mediasource.ValidPath(string(t)) }
func (t ServerText) segments() []string { return segments(string(t)) }
