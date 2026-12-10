// Package panicguard turns a panic in code subflux calls into an error in
// fixed words, logging only the panic's type, since a panic's value can
// quote what the panicking code was handed (an API key, a URL).
package panicguard

import (
	"log/slog"

	"github.com/cplieger/go/slogx"
	"github.com/cplieger/subflux/internal/errtext"
)

// ErrPanicked is Run's error for a panic: its type goes to the log only.
var ErrPanicked = errtext.New("an unexpected panic")

// Run runs call. A panic in it is logged to log at ERROR as msg with attrs
// and slogx.PanicAttrs, and becomes Run's error, ErrPanicked.
func Run(log *slog.Logger, msg string, call func() error, attrs ...any) (err error) {
	defer func() {
		if v := recover(); v != nil {
			for _, a := range slogx.PanicAttrs(v) {
				attrs = append(attrs, a)
			}
			log.Error(msg, attrs...)
			err = ErrPanicked
		}
	}()
	return call()
}
