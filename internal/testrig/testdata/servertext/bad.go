// Package servertext breaks each of TestServerTextStaysTyped's rules once,
// for TestServerTextChecker, over its own ServerText; ok lists what the
// rules admit.
package servertext

import (
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"

	"github.com/cplieger/subflux/internal/errtext"
)

func bad(t ServerText, log *slog.Logger) []any {
	log.Warn("x", "folder", t.Unredacted())
	return []any{
		string(t),
		[]byte(t),
		errtext.Own(t.Unredacted()),
		fmt.Sprintf("%s", t.Unredacted()),
		errors.New(t.Unredacted()),
		filepath.Join("/m", t.Unredacted()),
		"/m/" + t.Unredacted(),
		&ServerError{Local: []string{t.Unredacted()}},
	}
}

func ok(t ServerText, log *slog.Logger) []any {
	log.Warn("x", "folder", t)
	return []any{
		t.Unredacted() == "/srv",
		len(t.Unredacted()),
		fmt.Sprintf("%s", t),
		Folder{Path: t},
		ServerText("/srv/" + "Movies"),
		t.join("Film"),
	}
}

// ServerText stands in for mediaserver.ServerText.
type ServerText string

func (ServerText) String() string               { return "[server text]" }
func (t ServerText) Unredacted() string         { return string(t) }
func (t ServerText) join(rel string) ServerText { return ServerText(filepath.Join(string(t), rel)) }

// ServerError and Folder stand in for the media server types.
type (
	ServerError struct{ Local []string }
	Folder      struct{ Path ServerText }
)
