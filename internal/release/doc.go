// Package release reads a release or subtitle name with the patterns the
// arrs and TRaSH publish, imported as published by cmd/release-patterns into
// patterns_gen.go and run by netregex with .NET's match semantics.
package release

//go:generate go run ../../cmd/release-patterns generate
//go:generate env UPDATE_GOLDEN=1 go test -count=1 -run ^TestGoldenLabels$ .
