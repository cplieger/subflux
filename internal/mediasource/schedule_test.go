package mediasource_test

import (
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/mediasource"
)

// TestScheduleAtAnHour: a full scan begins at the hour, as many days after the last one as
// its span holds, whenever that one ended; and a new download waits for the next such hour
// where that is wished.
func TestScheduleAtAnHour(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	at := func(text string) time.Time {
		t.Helper()
		v, err := time.ParseInLocation("2006-01-02 15:04", text, paris)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	night := mediasource.Schedule{Whole: 24 * time.Hour, Hour: 3, Zone: paris, NewAtHour: true}
	week, free, evening := night, night, night
	week.Whole, free.Zone, evening.Hour = 7*24*time.Hour, nil, 23
	for _, c := range []struct {
		name            string
		s               mediasource.Schedule
		last, next, new string // new is empty for at once
	}{
		{"after the night's scan", night, "2027-01-02 04:34", "2027-01-03 03:00", "2027-01-03 03:00"},
		{"after one by hand in the evening", night, "2027-01-02 23:50", "2027-01-03 03:00", "2027-01-03 03:00"},
		{"after one just past midnight", night, "2027-01-03 00:30", "2027-01-03 03:00", "2027-01-03 03:00"},
		{"at the hour itself", night, "2027-01-02 03:00", "2027-01-03 03:00", ""},
		{"in the evening, and it ends after midnight", evening, "2027-01-03 00:10", "2027-01-03 23:00", "2027-01-03 23:00"},
		{"in the evening, and it ends before midnight", evening, "2027-01-02 23:40", "2027-01-03 23:00", ""},
		{"over the change of the clock", night, "2027-03-27 04:34", "2027-03-28 03:00", "2027-03-28 03:00"},
		{"once a week", week, "2027-01-02 04:34", "2027-01-09 03:00", "2027-01-03 03:00"},
		{"without an hour", free, "2027-01-02 03:34", "2027-01-03 03:34", ""},
	} {
		if got := c.s.Next(at(c.last)); !got.Equal(at(c.next)) {
			t.Errorf("%s the next begins at %v, want %s", c.name, got, c.next)
		}
		switch got := c.s.Later(at(c.last)); {
		case c.new == "" && !got.IsZero(), c.new != "" && !got.Equal(at(c.new)):
			t.Errorf("%s a new download waits until %v, want %q", c.name, got, c.new)
		}
	}
	again, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	set := night
	set.From = at("2027-01-02 14:00")
	if got := set.Next(at("2027-01-01 15:05")); !got.Equal(at("2027-01-03 03:00")) {
		t.Errorf("an hour that was set in the afternoon begins a scan at %v, want the next night", got)
	}
	santiago, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Fatal(err)
	}
	midnight, before := mediasource.Schedule{Whole: 24 * time.Hour, Zone: santiago}, time.Date(2024, 9, 7, 23, 5, 0, 0, santiago)
	if got := midnight.Next(before); !got.After(before) || got.Sub(before) > 25*time.Hour {
		t.Errorf("where the clock skips midnight the scan after %v begins at %v", before, got)
	}
	same, other := night, night
	same.Zone, other.Zone = again, time.UTC
	if !night.Equal(same) || night.Equal(other) || night.Equal(free) || night.Equal(week) {
		t.Error("a timetable equals only itself")
	}
}
