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
		{arrsonarr.Info{API: arrapi.APIv5, Version: "5.0.0.2942"}, "5.0.0.2942"},
		{arrsonarr.Info{API: arrapi.APIv5, Version: "5.0.0"}, ""},
		{arrsonarr.Info{API: arrapi.APIv5, Version: "5.0.0.2941.1"}, "5.0.0.2941.1"},
		{arrsonarr.Info{API: arrapi.APIv5, Version: "5.0.x"}, "5.0.x"},
		{arrsonarr.Info{API: arrapi.APIv5, Version: "5.0.0.2941-develop"}, "5.0.0.2941-develop"},
		{arrsonarr.Info{API: arrapi.APIv5, Version: ""}, "unknown version"},
		{arrsonarr.Info{API: arrapi.APIv3, Version: "9.0.0.1"}, ""},
	} {
		if got := unverifiedBuild(c.info); got != c.want {
			t.Errorf("unverifiedBuild(%s %q) = %q, want %q", c.info.API, c.info.Version, got, c.want)
		}
	}
}
