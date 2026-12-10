// Package nativeids breaks TestNativeIDsUnprinted's rule once per call
// shape, for TestNativeIDChecker; ok lists what the rule admits.
package nativeids

import (
	"fmt"
	"log/slog"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediasource"
)

func bad(log *slog.Logger, id mediasource.NativeID, ref mediasource.NativeRef) []any {
	return []any{fmt.Errorf("%s", id),
		fmt.Sprintf("%v", ref),
		func() int { log.Warn("w", "ref", ref); return 0 }(),
		slog.Any("ref", []mediasource.NativeRef{ref}),
		errtext.Own(string(id)),
	}
}

func ok(log *slog.Logger, id mediasource.NativeID, ref mediasource.NativeRef) []any {
	log.Warn("w", "kind", ref.Kind)
	return []any{fmt.Sprintf("%d", ref.Kind), "/library/" + string(id)}
}
