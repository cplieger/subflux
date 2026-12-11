package wirecodes

import (
	"slices"

	"github.com/cplieger/go/errcode"
)

// Own answers the codes subflux adds to the catalog, sorted.
func Own() []errcode.Code {
	var out []errcode.Code
	for code := range codes {
		if code != "host_not_allowed" {
			out = append(out, code)
		}
	}
	slices.Sort(out)
	return out
}
