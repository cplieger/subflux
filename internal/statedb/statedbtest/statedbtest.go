// Package statedbtest opens stores for the tests of other packages.
package statedbtest

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/cplieger/go/masked"
	"github.com/cplieger/go/sealed/v2"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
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

// Keys seal with a key of the test's own.
func Keys(t testing.TB) *sealed.Sealer {
	t.Helper()
	keys, err := sealed.OpenKeyFile(t.Context(), filepath.Join(t.TempDir(), "keys", "key"))
	if err == nil {
		err = keys.Create(t.Context())
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = keys.Close() })
	return keys.Sealer()
}

// AddSources stores a source for each id that has none, or fails the test.
func AddSources(t testing.TB, s *statedb.Store, ids ...media.SourceID) {
	t.Helper()
	there, err := s.Sources(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ids = slices.DeleteFunc(ids, func(id media.SourceID) bool {
		return slices.ContainsFunc(there, func(r statedb.SourceRow) bool { return r.ID == id })
	})
	err = s.Change(t.Context(), "add the sources of a test", func(ctx context.Context, tx *sqlitestore.Tx) error {
		for _, id := range ids {
			if _, e := s.AddSource(ctx, tx, &mediasource.Config{ID: id, Type: "sonarr", URL: "http://" + string(id), APIKey: masked.NewSecret("key"), Enabled: true}); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// RemoveSource deletes id with its titles, or fails the test.
func RemoveSource(t testing.TB, s *statedb.Store, id media.SourceID) {
	t.Helper()
	all, err := s.Sources(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for i := range all {
		if all[i].ID != id {
			continue
		}
		if err := s.Change(t.Context(), "remove a source of a test", func(ctx context.Context, tx *sqlitestore.Tx) error {
			_, err := s.DeleteSource(ctx, tx, id, statedb.Seen{Tag: all[i].Tag})
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
}

// OpenWith is OpenAt under a configuration of the test's own.
func OpenWith(t testing.TB, c statedb.Config) *statedb.Store {
	t.Helper()
	if c.Keys == nil {
		c.Keys = Keys(t)
	}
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
