// Package number holds the numbers a call takes or answers: a browser's number
// is exact up to 2^53-1 alone.
package number

import "time"

const maxSafe = 1<<53 - 1

// Count is an amount or a position; 0 is none.
type Count int

// Ms is a time in milliseconds.
type Ms int64

// Range starts at none.
func (Count) Range() (lo, hi int64) { return 0, maxSafe }

// Range starts at none.
func (Ms) Range() (lo, hi int64) { return 0, maxSafe }

// Of is d in whole milliseconds.
func Of(d time.Duration) Ms { return Ms(d.Milliseconds()) }

// Duration is n as Go has it.
func (n Ms) Duration() time.Duration { return time.Duration(n) * time.Millisecond }
