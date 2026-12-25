package timing

import (
	"github.com/cplieger/subflux/internal/errtext"
)

var (
	// ErrTimingInvalid is a Timing outside Validate's rules.
	ErrTimingInvalid = errtext.New("invalid timing")
	// ErrFormatUnsupported is a subtitle document no parser here reads.
	ErrFormatUnsupported = errtext.New("unsupported subtitle format")
)
