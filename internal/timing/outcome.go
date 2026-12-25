package timing

// Action is what a timing pass does with a subtitle.
type Action uint8

// The actions; the zero Action is none.
const (
	Skip Action = iota + 1
	ActionReference
	ReferenceThenAudio
	// RigidReference syncs by Shift or Linear only and runs no audio: the
	// answer for a flagged different cut.
	RigidReference
)

// Method is what decided a delivered Timing.
type Method uint8

// The methods; MethodNone when the pass was skipped or had no reference.
const (
	MethodNone Method = iota
	MethodReference
	Audio
)

// Verdict is how far a delivered Timing is trusted.
type Verdict uint8

// The verdicts: Trusted when the pass was skipped, Verified when a gate
// passed or a user edited the timing, Unverified otherwise (shown to users
// as "Timing unverified"). The zero Verdict is none.
const (
	Trusted Verdict = iota + 1
	Verified
	Unverified
)

// Outcome records one timing pass.
type Outcome struct {
	Method  Method
	Verdict Verdict
}
