package settings

import (
	"context"
	"time"

	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/subflux/internal/errtext"
)

// General is what every part of subflux goes by.
type General struct {
	// TimeZone is the one that the hour of the nightly backup is in, "" for that of the
	// container. The log is in UTC.
	TimeZone TimeZone `json:"time_zone"`
}

// TimeZone is a time zone by its IANA name, such as Europe/Paris.
type TimeZone string

// Bytes bounds a TimeZone.
//
//deadset:ignore DS1102 -- httpwire asks every type of a body for its bounds by this method
func (TimeZone) Bytes() (lo, hi int) { return 0, 64 }

var errNoZone = errtext.New("this is no name of a time zone")

// location answers z. "Local" is no name: whoever wants the container's leaves z empty.
func (z TimeZone) location() (*time.Location, error) {
	switch z {
	case "":
		return time.Local, nil //nolint:gosmopolitan // that of the container, TZ
	case "Local":
		return nil, errNoZone
	default:
		return time.LoadLocation(string(z))
	}
}

func newGeneralSection() *settings.Section[General] {
	return &settings.Section[General]{
		Name:    "general",
		Default: func() General { return General{} },
		Check: func(f settings.Findings, g General) {
			if _, err := g.TimeZone.location(); err != nil {
				f.Refuse("time_zone", errcode.FieldMalformed, "time_zone")
			}
		},
	}
}

// TimeZone is the one that is saved, or the container's.
func (c *Sections) TimeZone(ctx context.Context, q sqlitestore.Queryer) (*time.Location, error) {
	r := reader{ctx: ctx, q: q}
	g, _ := get(&r, c.General)
	if r.err != nil {
		return nil, r.err
	}
	return g.TimeZone.location()
}
