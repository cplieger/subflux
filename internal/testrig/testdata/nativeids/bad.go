// Package nativeids breaks TestNativeIDsUnprinted's rule once per call
// shape, for TestNativeIDChecker; ok lists what the rule admits.
package nativeids

import (
	"errors"
	"fmt"
	"log/slog"

	"github.com/cplieger/subflux/internal/errtext"
)

// NativeID, TagRef and NativeRef stand in for mediasource's.
type (
	NativeID  string
	TagRef    NativeID
	NativeRef struct {
		ID   NativeID
		Kind int
	}
)

func bad(log *slog.Logger, id NativeID, ref NativeRef) []any {
	return []any{fmt.Errorf("%s", id),
		fmt.Sprintf("%v", ref),
		func() int { log.Warn("w", "ref", ref); return 0 }(),
		slog.Any("ref", []NativeRef{ref}),
		errtext.Own(string(id)),
		errors.New("rescan of root " + string(ref.ID) + " failed"),
	}
}

func ok(log *slog.Logger, id NativeID, ref NativeRef) []any {
	log.Warn("w", "kind", ref.Kind)
	return []any{fmt.Sprintf("%d", ref.Kind), TagRef(id)}
}
