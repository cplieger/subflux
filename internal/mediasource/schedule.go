package mediasource

import (
	"time"

	"github.com/cplieger/go/errcode"
	"github.com/cplieger/go/sqlitestore/settings"
)

// Schedule is the scan section: how often scan checks each source for
// changes, and how long after a whole pass ends the next is due. It lives
// here, not in scan, so settings can hold it without importing scan, which
// imports status.
type Schedule struct{ Change, Whole time.Duration }

// ScheduleSettings is Schedule as it is saved.
type ScheduleSettings struct {
	ChangeMs int64 `json:"change_interval_ms"`
	WholeMs  int64 `json:"whole_interval_ms"`
}

// Schedule is s for the scanner.
func (s ScheduleSettings) Schedule() Schedule {
	return Schedule{Change: time.Duration(s.ChangeMs) * time.Millisecond, Whole: time.Duration(s.WholeMs) * time.Millisecond}
}

// NewScheduleSection is the scan section.
func NewScheduleSection() *settings.Section[ScheduleSettings] {
	return &settings.Section[ScheduleSettings]{
		Name: "scan",
		Default: func() ScheduleSettings {
			return ScheduleSettings{ChangeMs: (30 * time.Second).Milliseconds(), WholeMs: (24 * time.Hour).Milliseconds()}
		},
		Check: func(f settings.Findings, s ScheduleSettings) {
			between(f, "change_interval_ms", s.ChangeMs, 10*time.Second, time.Hour)
			between(f, "whole_interval_ms", s.WholeMs, time.Hour, 30*24*time.Hour)
		},
	}
}

func between(f settings.Findings, path string, ms int64, low, high time.Duration) {
	if ms < low.Milliseconds() || ms > high.Milliseconds() {
		f.RefuseRange(path, errcode.Range{Min: new(low.Milliseconds()), Max: new(high.Milliseconds()), Of: errcode.RangeValue}, path)
	}
}
