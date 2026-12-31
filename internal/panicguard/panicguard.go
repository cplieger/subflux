// Package panicguard turns a panic in code subflux calls into an error in
// fixed words, logging only the panic's type, since a panic's value can
// quote what the panicking code was handed (an API key, a URL).
package panicguard

import (
	"log/slog"

	"github.com/cplieger/go/core/slogx"
	"github.com/cplieger/subflux/internal/errtext"
)

// errPanicked is Run's error for a panic: its type goes to the log only.
var errPanicked = errtext.New("an unexpected panic")

// Run runs call. A panic in it is logged to log at ERROR under name with attrs
// and slogx.PanicAttrs, and becomes Run's error, "an unexpected panic".
func Run(log *slog.Logger, name string, call func() error, attrs ...any) (err error) {
	defer func() {
		if v := recover(); v != nil {
			for _, a := range slogx.PanicAttrs(v) {
				attrs = append(attrs, a)
			}
			log.Error(name, attrs...)
			err = errPanicked
		}
	}()
	return call()
}
