package store

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/cplieger/go/sqlitestore/storetest"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := Create(t.Context(), Config{Dir: filepath.Join(t.TempDir(), "live"), Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return s
}

func TestTables(t *testing.T) {
	storetest.Rules(t, part())
	s := newStore(t)
	storetest.Queries(t, s.db, ".")
}
