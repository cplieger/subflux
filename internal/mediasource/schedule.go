package mediasource

import (
	"time"

	"github.com/cplieger/go/sqlitestore/settings"
)

// Schedule is the scan section: how often scan checks each source for
// changes, and how long after a whole pass ends the next is due. It lives
// here, not in scan, so settings can hold it without importing scan, which
// imports status.
type Schedule struct{ Change, Whole time.Duration }

// ScheduleSettings is Schedule as it is saved.
type ScheduleSettings struct {
	ChangeMs ChangeInterval `json:"change_interval_ms"`
	WholeMs  WholeInterval  `json:"whole_interval_ms"`
}

// ChangeInterval is from 10 seconds to an hour, in milliseconds.
type ChangeInterval int64

// Range is what the API's document and a save hold it to.
func (ChangeInterval) Range() (lo, hi int64) { return 10_000, 3_600_000 }

// WholeInterval is from an hour to 30 days, in milliseconds.
type WholeInterval int64

// Range is ChangeInterval's.
func (WholeInterval) Range() (lo, hi int64) { return 3_600_000, 2_592_000_000 }

// Schedule is s for the scanner.
func (s ScheduleSettings) Schedule() Schedule {
	return Schedule{Change: time.Duration(s.ChangeMs) * time.Millisecond, Whole: time.Duration(s.WholeMs) * time.Millisecond}
}

// NewScheduleSection is the scan section.
func NewScheduleSection() *settings.Section[ScheduleSettings] {
	return &settings.Section[ScheduleSettings]{
		Name:    "scan",
		Default: func() ScheduleSettings { return ScheduleSettings{ChangeMs: 30_000, WholeMs: 86_400_000} },
	}
}
