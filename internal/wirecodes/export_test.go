package wirecodes

import (
	"maps"
	"slices"

	"github.com/cplieger/go/core/errcode"
)

// Own answers the codes subflux adds to the catalog, sorted.
func Own() []errcode.Code {
	return slices.Sorted(maps.Keys(codes))
}
