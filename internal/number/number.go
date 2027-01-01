// Package number holds the numbers a call takes or answers: a browser's number
// is exact up to 2^53-1 alone.
package number

const maxSafe = 1<<53 - 1

// Count is an amount or a position; 0 is none.
type Count int

// Range starts at none.
func (Count) Range() (lo, hi int64) { return 0, maxSafe }
