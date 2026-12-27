package wirespec

import (
	"reflect"

	"github.com/cplieger/subflux/internal/timing"
)

// TimingWire is timing.Timing on the wire, a union tagged by kind; Cases
// names each kind's members, which httpwire holds a request to before
// ToTiming reads it.
type TimingWire struct {
	Ms       *ShiftMs   `json:"ms,omitempty"`
	Scale    *float64   `json:"scale,omitempty"`
	OffsetMs *ShiftMs   `json:"offset_ms,omitempty"`
	Segments Segments   `json:"segments,omitempty"`
	Kind     TimingKind `json:"kind"`
}

// TimingKind is TimingWire's tag.
type TimingKind string

// The timing kinds, one per timing.Timing variant.
const (
	TimingIdentity  TimingKind = "identity"
	TimingShift     TimingKind = "shift"
	TimingLinear    TimingKind = "linear"
	TimingPiecewise TimingKind = "piecewise"
)

// Values lists the kinds, for httpwire.
func (TimingKind) Values() []string {
	return []string{string(TimingIdentity), string(TimingShift), string(TimingLinear), string(TimingPiecewise)}
}

// SegmentDoc is timing.Segment on the wire.
type SegmentDoc struct {
	FromMs   AtMs    `json:"from_ms"`
	ToMs     AtMs    `json:"to_ms"`
	OffsetMs ShiftMs `json:"offset_ms"`
	Drop     bool    `json:"drop,omitempty"`
}

// Segments is a piecewise timing's segments in order.
type Segments []SegmentDoc

// Count is timing.Validate's bound.
func (Segments) Count() (lo, hi int) { return 2, 2048 }

// The members each kind takes beside its tag.
type (
	identityCase struct{}
	shiftCase    struct {
		Ms ShiftMs `json:"ms"`
	}
	linearCase struct {
		Scale    float64 `json:"scale"`
		OffsetMs ShiftMs `json:"offset_ms"`
	}
	piecewiseCase struct {
		Segments Segments `json:"segments"`
		Scale    float64  `json:"scale"`
	}
)

// Cases names the members each kind takes, for httpwire.
func (TimingWire) Cases() (tag string, cases map[string]reflect.Type) {
	return "kind", map[string]reflect.Type{
		string(TimingIdentity):  reflect.TypeFor[identityCase](),
		string(TimingShift):     reflect.TypeFor[shiftCase](),
		string(TimingLinear):    reflect.TypeFor[linearCase](),
		string(TimingPiecewise): reflect.TypeFor[piecewiseCase](),
	}
}

// ToTiming reads a w httpwire has bound, so each member its kind takes is
// set. It answers timing.Canonical's form, or timing.Validate's refusal of
// it, which wraps timing.ErrTimingInvalid.
func ToTiming(w TimingWire) (timing.Timing, error) {
	var t timing.Timing
	switch w.Kind {
	case TimingIdentity:
		t = timing.Identity{}
	case TimingShift:
		t = timing.Shift{Ms: int64(*w.Ms)}
	case TimingLinear:
		t = timing.Linear{Scale: *w.Scale, OffsetMs: int64(*w.OffsetMs)}
	case TimingPiecewise:
		segs := make([]timing.Segment, len(w.Segments))
		for i, s := range w.Segments {
			segs[i] = timing.Segment{FromMs: int64(s.FromMs), ToMs: int64(s.ToMs), OffsetMs: int64(s.OffsetMs), Drop: s.Drop}
		}
		t = timing.Piecewise{Segments: segs, Scale: *w.Scale}
	}
	t = timing.Canonical(t)
	if err := timing.Validate(t); err != nil {
		return nil, err
	}
	return t, nil
}

// FromTiming is t on the wire; timing.Identity and a nil t are the identity
// kind.
func FromTiming(t timing.Timing) TimingWire {
	switch v := t.(type) {
	case timing.Shift:
		return TimingWire{Kind: TimingShift, Ms: new(ShiftMs(v.Ms))}
	case timing.Linear:
		return TimingWire{Kind: TimingLinear, Scale: &v.Scale, OffsetMs: new(ShiftMs(v.OffsetMs))}
	case timing.Piecewise:
		segs := make(Segments, len(v.Segments))
		for i, s := range v.Segments {
			segs[i] = SegmentDoc{FromMs: AtMs(s.FromMs), ToMs: AtMs(s.ToMs), OffsetMs: ShiftMs(s.OffsetMs), Drop: s.Drop}
		}
		return TimingWire{Kind: TimingPiecewise, Scale: &v.Scale, Segments: segs}
	}
	return TimingWire{Kind: TimingIdentity}
}
