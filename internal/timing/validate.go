package timing

import (
	"math"
	"reflect"

	"github.com/cplieger/subflux/internal/errtext"
)

// The bounds of architecture contract C7.
const (
	maxOffsetMs     = 21_600_000
	minScale        = 0.9
	maxScale        = 1.1
	minSegments     = 2
	maxSegments     = 2_048
	maxSegmentEndMs = 86_400_000
)

// Validate is the one Timing check: it refuses, as ErrTimingInvalid, a nil
// or unknown Timing, an offset past ±6 h, a Scale outside [0.9, 1.1], a
// Piecewise of fewer than 2 or more than 2,048 segments, whose first FromMs
// is not 0, whose segments do not chain or end past 24 h, or whose last ToMs
// is not 0, and any form Canonical would change.
func Validate(t Timing) error {
	if err := checkBounds(t); err != nil {
		return err
	}
	// Canonical changes a value exactly when it changes its variant.
	if c := Canonical(t); reflect.TypeOf(c) != reflect.TypeOf(t) {
		return errtext.Errorf("%w: %s is not in its simplest form; use %s", ErrTimingInvalid, errtext.Own(variantWords(t)), errtext.Own(variantWords(c)))
	}
	return nil
}

func checkBounds(t Timing) error {
	switch v := t.(type) {
	case Identity:
		return nil
	case Shift:
		return checkOffset("the shift", v.Ms)
	case Linear:
		if err := checkScale(v.Scale); err != nil {
			return err
		}
		return checkOffset("the offset", v.OffsetMs)
	case Piecewise:
		if err := checkScale(v.Scale); err != nil {
			return err
		}
		return checkSegments(v.Segments)
	default:
		return errtext.Errorf("%w: the timing is missing or of no known kind", ErrTimingInvalid)
	}
}

// variantWords names t's variant in a line.
func variantWords(t Timing) string {
	switch t.(type) {
	case Identity:
		return "no change"
	case Shift:
		return "a shift"
	case Linear:
		return "a linear timing"
	case Piecewise:
		return "a piecewise timing"
	}
	return "an unknown timing"
}

func checkOffset(field string, ms int64) error {
	if ms < -maxOffsetMs || ms > maxOffsetMs {
		return errtext.Errorf("%w: %s of %d ms is outside ±%d ms", ErrTimingInvalid, errtext.Own(field), ms, maxOffsetMs)
	}
	return nil
}

func checkScale(s float64) error {
	if math.IsNaN(s) || s < minScale || s > maxScale {
		return errtext.Errorf("%w: the scale %v is outside %v to %v", ErrTimingInvalid, s, minScale, maxScale)
	}
	return nil
}

func checkSegments(segs []Segment) error {
	n := len(segs)
	if n < minSegments || n > maxSegments {
		return errtext.Errorf("%w: %d segments outside [%d, %d]", ErrTimingInvalid, n, minSegments, maxSegments)
	}
	var from int64
	for i, s := range segs {
		if s.FromMs != from {
			return errtext.Errorf("%w: segment %d starts at %d, want %d", ErrTimingInvalid, i, s.FromMs, from)
		}
		if s.OffsetMs < -maxOffsetMs || s.OffsetMs > maxOffsetMs {
			return errtext.Errorf("%w: segment %d offset %d outside ±%d", ErrTimingInvalid, i, s.OffsetMs, maxOffsetMs)
		}
		if i < n-1 && (s.ToMs <= s.FromMs || s.ToMs > maxSegmentEndMs) {
			return errtext.Errorf("%w: segment %d ends at %d, outside (%d, %d]", ErrTimingInvalid, i, s.ToMs, s.FromMs, maxSegmentEndMs)
		}
		from = s.ToMs
	}
	if last := segs[n-1].ToMs; last != 0 {
		return errtext.Errorf("%w: last segment ends at %d, want 0 (open-ended)", ErrTimingInvalid, last)
	}
	return nil
}
