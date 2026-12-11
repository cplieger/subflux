// Package release reads a release or subtitle name with subflux's episode
// and movie release-name grammars: upstream parsers' patterns and TRaSH's
// streaming formats, which THIRD_PARTY_NOTICES.md attributes, imported as
// published by cmd/release-patterns into patterns_gen.go and run by netregex
// with .NET's match semantics.
package release

//go:generate go run ../../cmd/release-patterns generate
//go:generate env UPDATE_GOLDEN=1 go test -count=1 -run ^TestGoldenLabels$ .
