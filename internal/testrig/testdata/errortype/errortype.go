// Package errortype uses errtext.Type in each way TestErrorTypeOnlyInLogs
// reads once, for TestErrorTypeChecker; ok lists what it admits.
package errortype

import (
	"log/slog"

	"github.com/cplieger/subflux/internal/errtext"
)

func logf(msg string, args ...any) {}

func bad(err error) []any {
	slog.Warn("the scan failed", "type", errtext.Type(err))
	cause := errtext.Type(err).String()
	typeOf := errtext.Type
	logf("the scan failed", errtext.Type(err))
	return []any{cause, typeOf}
}

func ok(err error) {
	slog.Warn("the scan failed", "error", errtext.Line(err), "error_type", errtext.Type(err))
	logf("the scan failed", "error_type", errtext.Type(err))
}
