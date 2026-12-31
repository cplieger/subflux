// Package buildinfo answers which subflux build is running.
package buildinfo

import (
	"os"
	"runtime/debug"
)

// stamped is the release tag the image build sets with -X.
var stamped string

// Version is the release tag: what the image says in BUILD_VERSION, since an image is
// tested before it has a number, else what the build was stamped with, else the module
// version, else "unknown".
func Version() string {
	if v := os.Getenv("BUILD_VERSION"); v != "" {
		return v
	}
	if stamped != "" {
		return stamped
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		return bi.Main.Version
	}
	return "unknown"
}

// UserAgent is how subflux names itself to every service it asks that has no other
// rule.
func UserAgent() string {
	return "subflux/" + Version() + " (+https://github.com/cplieger/subflux)"
}
