// Package panicguard turns a panic in code subflux calls into an error that
// names the panic's type only, since a panic's value can quote what the
// panicking code was handed (an API key, a URL).
package panicguard

import (
	"fmt"
	"log/slog"

	"github.com/cplieger/go/slogx"
	"github.com/cplieger/subflux/internal/errtext"
)

// Run runs call. A panic in it is logged to log at ERROR as msg with attrs
// and slogx.PanicAttrs, and becomes Run's error, whose text names the
// panic's type.
func Run(log *slog.Logger, msg string, call func() error, attrs ...any) (err error) {
	defer func() {
		if v := recover(); v != nil {
			for _, a := range slogx.PanicAttrs(v) {
				attrs = append(attrs, a)
			}
			log.Error(msg, attrs...)
			err = errtext.Errorf("panicked: %s", errtext.Own(fmt.Sprintf("%T", v)))
		}
	}()
	return call()
}
