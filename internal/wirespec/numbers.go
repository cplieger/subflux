package wirespec

// maxSafe is the largest integer a browser's number holds exactly, 2^53-1.
const maxSafe = 1<<53 - 1

// Count is an amount or a position; 0 is none.
type Count int

// Serial is an id, a revision or a sequence number; 0 is none.
type Serial int64

// Owner is a job's owner: a user's id, 0 for the system, -1 with sign-in off.
type Owner int64

// Bound is a settings number's least or greatest value; 0 is none.
type Bound int64

// AtMs is a time in a video in milliseconds.
type AtMs int64

// LengthMs is how long a video is in milliseconds.
type LengthMs int64

// ShiftMs moves a subtitle by milliseconds; a negative one shows it earlier.
type ShiftMs int64

// Range starts at none.
func (Count) Range() (lo, hi int64) { return 0, maxSafe }

// Range starts at none.
func (Serial) Range() (lo, hi int64) { return 0, maxSafe }

// Range starts at the owner with sign-in off.
func (Owner) Range() (lo, hi int64) { return -1, maxSafe }

// Range is every integer a browser's number holds exactly.
func (Bound) Range() (lo, hi int64) { return -maxSafe, maxSafe }

// Range is one day, timing.Validate's bound on a segment.
func (AtMs) Range() (lo, hi int64) { return 0, 86_400_000 }

// Range is what the prober takes for a length, 1,000 hours.
func (LengthMs) Range() (lo, hi int64) { return 0, 3_600_000_000 }

// Range is six hours either way, timing.Validate's bound on an offset.
func (ShiftMs) Range() (lo, hi int64) { return -21_600_000, 21_600_000 }
