// Package servertext breaks each of TestServerTextStaysTyped's rules once,
// for TestServerTextChecker; ok lists what the rules admit.
package servertext

import (
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediaserver"
)

func bad(t mediaserver.ServerText, log *slog.Logger) []any {
	log.Warn("x", "folder", t.Unredacted())
	return []any{
		string(t),
		[]byte(t),
		errtext.Own(t.Unredacted()),
		fmt.Sprintf("%s", t.Unredacted()),
		errors.New(t.Unredacted()),
		filepath.Join("/m", t.Unredacted()),
		"/m/" + t.Unredacted(),
		&mediaserver.ServerError{Local: []string{t.Unredacted()}},
	}
}

func ok(t mediaserver.ServerText, log *slog.Logger) []any {
	log.Warn("x", "folder", t)
	return []any{
		t.Unredacted() == "/srv",
		len(t.Unredacted()),
		mediaserver.Target{Path: t},
		fmt.Sprintf("%s", t),
		mediaserver.Folder{Path: t},
		mediaserver.ServerText("/srv/" + "Movies"),
	}
}
