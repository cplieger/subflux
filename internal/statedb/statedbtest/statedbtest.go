// Package statedbtest opens stores for the tests of other packages.
package statedbtest

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/statedb"
)

// Open opens a new store that is closed when the test ends.
func Open(t testing.TB) *statedb.Store {
	t.Helper()
	return OpenAt(t, filepath.Join(t.TempDir(), "sqlite-live"))
}

// OpenAt is Open for the store in the folder dir, made where there is none.
func OpenAt(t testing.TB, dir string) *statedb.Store {
	t.Helper()
	return OpenWith(t, statedb.Config{Dir: dir, Version: "test"})
}

// OpenWith is OpenAt under a configuration of the test's own.
func OpenWith(t testing.TB, c statedb.Config) *statedb.Store {
	t.Helper()
	s, err := statedb.Open(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close(context.WithoutCancel(t.Context())) })
	return s
}

// ItemRow answers k in its first file; false when no source has it.
func ItemRow(ctx context.Context, s *statedb.Store, k media.Key) (row statedb.ItemRow, found bool, err error) {
	rows, err := s.Copies(ctx, k)
	if len(rows) == 0 {
		return row, false, err
	}
	return rows[0], true, err
}
