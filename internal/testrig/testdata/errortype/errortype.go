// Package errortype uses errtext.Detail in each way TestErrorTypeOnlyInLogs
// reads once, for TestErrorTypeChecker; ok lists what it admits.
package errortype

import (
	"log/slog"

	"github.com/cplieger/subflux/internal/errtext"
)

func logf(msg string, args ...any) {}

func bad(err error) []any {
	slog.Warn("the scan failed", "type", errtext.Detail(err))
	cause := errtext.Detail(err).String()
	typeOf := errtext.Detail
	logf("the scan failed", errtext.Detail(err))
	return []any{cause, typeOf}
}

func ok(err error) {
	slog.Warn("the scan failed", "error", errtext.Line(err), "", errtext.Detail(err))
	logf("the scan failed", "", errtext.Detail(err))
}
