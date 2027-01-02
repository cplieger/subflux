package mediasource

import (
	"time"

	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/sqlitestore/settings"
)

// Schedule is the scan section: how often scan checks each source for
// changes, and when the next whole pass is due ([Schedule.Next]). It lives
// here, not in scan, so settings can hold it without importing scan, which
// imports status.
type Schedule struct {
	Change, Whole time.Duration
	// Zone is where Hour counts, nil for no hour.
	Zone *time.Location
	Hour Hour
	// NewAtHour has new downloads wait for that hour too.
	NewAtHour bool
	// From is when a person has set the hour, so that one from before makes no scan due;
	// zero for an hour that was set when the program started.
	From time.Time
}

const day = 24 * time.Hour

// Next is when the whole pass after one that ended at last is due: Whole later, or with an
// hour as many of its beginnings later as Whole has days, and none from before From.
func (s Schedule) Next(last time.Time) time.Time {
	if s.Zone == nil {
		return last.Add(s.Whole)
	}
	for range int(s.Whole / day) {
		last = s.hourAfter(last)
	}
	if last.Before(s.From) {
		return s.hourAfter(s.From)
	}
	return last
}

// Later is from when on a download that comes now is searched, zero for at once, as in the
// hour itself.
func (s Schedule) Later(now time.Time) time.Time {
	if s.Zone == nil || !s.NewAtHour || now.In(s.Zone).Hour() == int(s.Hour) {
		return time.Time{}
	}
	return s.hourAfter(now)
}

// hourAfter is the first beginning of the hour after t. The clock can skip that of a day,
// whose beginning is then given as an earlier one.
func (s Schedule) hourAfter(t time.Time) time.Time {
	y, m, d := t.In(s.Zone).Date()
	for {
		if at := time.Date(y, m, d, int(s.Hour), 0, 0, 0, s.Zone); at.After(t) {
			return at
		}
		d++
	}
}

// Equal reports whether s and o are the same timetable.
func (s Schedule) Equal(o Schedule) bool {
	same := s.Zone == o.Zone || s.Zone != nil && o.Zone != nil && s.Zone.String() == o.Zone.String()
	s.Zone, o.Zone, s.From, o.From = nil, nil, time.Time{}, time.Time{}
	return same && s == o
}

// ScheduleSettings is Schedule as it is saved.
type ScheduleSettings struct {
	ChangeMs ChangeInterval `json:"change_interval_ms"`
	WholeMs  WholeInterval  `json:"whole_interval_ms"`
	// Hour is when a full scan begins, null for no fixed hour.
	Hour httpwire.Null[Hour] `json:"hour"`
	// NewAtHour has new downloads wait for that hour too.
	NewAtHour bool `json:"new_at_hour"`
}

// Hour is an hour of the day in the time zone of the settings.
type Hour int

// Range is that of a clock.
func (Hour) Range() (lo, hi int64) { return 0, 23 }

// ChangeInterval is from 10 seconds to an hour, in milliseconds.
type ChangeInterval int64

// Range is what the API's document and a save hold it to.
func (ChangeInterval) Range() (lo, hi int64) { return 10_000, 3_600_000 }

// WholeInterval is from an hour to 30 days, in milliseconds.
type WholeInterval int64

// Range is ChangeInterval's.
func (WholeInterval) Range() (lo, hi int64) { return 3_600_000, 2_592_000_000 }

// Schedule is s for the scanner, its hour in zone.
func (s ScheduleSettings) Schedule(zone *time.Location) Schedule {
	out := Schedule{Change: time.Duration(s.ChangeMs) * time.Millisecond, Whole: time.Duration(s.WholeMs) * time.Millisecond}
	if s.Hour.Valid {
		out.Hour, out.Zone, out.NewAtHour = s.Hour.V, zone, s.NewAtHour
	}
	return out
}

const (
	fieldWhole     = "whole_interval_ms"
	fieldHour      = "hour"
	fieldNewAtHour = "new_at_hour"
)

func checkSchedule(f settings.Findings, s ScheduleSettings) {
	switch {
	case s.Hour.Valid && time.Duration(s.WholeMs)*time.Millisecond < day:
		f.RefuseRange(fieldWhole, errcode.Range{Min: new(day.Milliseconds()), Of: errcode.RangeValue}, fieldWhole, fieldHour) // at an hour it comes once a day at most
	case !s.Hour.Valid && s.NewAtHour:
		f.Refuse(fieldHour, errcode.FieldRequired, fieldHour, fieldNewAtHour)
	}
}

// NewScheduleSection is the scan section.
func NewScheduleSection() *settings.Section[ScheduleSettings] {
	return &settings.Section[ScheduleSettings]{
		Name: "scan", Check: checkSchedule,
		Default: func() ScheduleSettings { return ScheduleSettings{ChangeMs: 30_000, WholeMs: 86_400_000} },
	}
}
