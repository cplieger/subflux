package sonarr

import (
	"testing"

	"github.com/cplieger/arrapi/v3"
	arrsonarr "github.com/cplieger/arrapi/v3/sonarr"
)

// TestUnverifiedBuild covers versions a recording cannot serve: arrapi
// passes the status answer's version text through, parsed or not.
func TestUnverifiedBuild(t *testing.T) {
	for _, c := range []struct {
		info arrsonarr.Info
		want string
	}{
		{arrsonarr.Info{API: arrapi.APIv5, Version: verifiedV5}, ""},
		{arrsonarr.Info{API: arrapi.APIv5, Version: "5.0.0.3040"}, ""},
		{arrsonarr.Info{API: arrapi.APIv5, Version: "5.0.0.3042"}, "5.0.0.3042"},
		{arrsonarr.Info{API: arrapi.APIv5, Version: "5.0.0"}, "5.0.0"},
		{arrsonarr.Info{API: arrapi.APIv5, Version: "5"}, "5"},
		{arrsonarr.Info{API: arrapi.APIv5, Version: "5.0.0.3041.1"}, "5.0.0.3041.1"},
		{arrsonarr.Info{API: arrapi.APIv5, Version: "5.0.x"}, "5.0.x"},
		{arrsonarr.Info{API: arrapi.APIv5, Version: "5.0.0.3041-develop"}, "5.0.0.3041-develop"},
		{arrsonarr.Info{API: arrapi.APIv5, Version: ""}, "unknown version"},
		{arrsonarr.Info{API: arrapi.APIv3, Version: "9.0.0.1"}, ""},
	} {
		if got := unverifiedBuild(c.info); got != c.want {
			t.Errorf("unverifiedBuild(%s %q) = %q, want %q", c.info.API, c.info.Version, got, c.want)
		}
	}
}

// TestCompareBuildsParsesEveryPart: a malformed part after the first
// difference still makes the version unreadable.
func TestCompareBuildsParsesEveryPart(t *testing.T) {
	for _, c := range []struct {
		x, y  string
		order int
		ok    bool
	}{
		{"5.0.0.12", "5.1.0.1", -1, true},
		{"5.0.0.12-rc", "5.1.0.1", 0, false},
		{"4.x.0.1", "5.0.0.1", 0, false},
		{"5.0.0.1", "5.0.0.1", 0, true},
		{"6.0.0.1", "5.9.9.9", 1, true},
	} {
		if order, ok := compareBuilds(c.x, c.y); order != c.order || ok != c.ok {
			t.Errorf("compareBuilds(%q, %q) = %d, %v; want %d, %v", c.x, c.y, order, ok, c.order, c.ok)
		}
	}
}
