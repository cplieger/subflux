// Package servertext breaks each of TestServerTextStaysTyped's rules once,
// for TestServerTextChecker, over its own ServerText; ok lists what the
// rules admit.
package servertext

import (
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"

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

func boxed(t ServerText, f Folder, ch chan any) any {
	_ = any(t)
	fmt.Println(t)
	var a any
	a = t
	var b fmt.Stringer = nil
	var c any = f
	_ = []any{t}
	_ = holder{v: t}
	_ = map[string]any{"k": t}
	ch <- t
	_, _, _ = a, b, c
	return &f
}

func ok(t ServerText, f Folder, ch chan ServerText) (ServerText, bool) {
	_ = Folder{Path: t}
	_ = []ServerText{t}
	_ = slices.Contains([]Folder{f}, f)
	ch <- t
	var u ServerText = t.join("Film")
	fmt.Println(len(t.Unredacted()), t.Unredacted() == "/srv")
	return u, ServerText("/srv/"+"Movies") == t
}

// ServerText stands in for mediaserver.ServerText.
type ServerText string

func (t ServerText) Unredacted() string         { return string(t) }
func (t ServerText) join(rel string) ServerText { return ServerText(filepath.Join(string(t), rel)) }

// ServerError and Folder stand in for the media server types.
type (
	ServerError struct{ Local []string }
	Folder      struct{ Path ServerText }
	holder      struct{ v any }
)
