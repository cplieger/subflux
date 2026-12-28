package accountdb

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/cplieger/bolttable"
)

var errInjected = errors.New("injected")

func tempPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "accounts.db")
}

func mustOpen(t *testing.T, path string, opts bolttable.Options) *Store {
	t.Helper()
	s, err := open(path, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func headRev(t testing.TB, s *Store) uint64 {
	t.Helper()
	var rev uint64
	if err := s.db.view(t.Context(), func(r *bolttable.ReadTx) (err error) {
		rev, err = r.Rev()
		return err
	}); err != nil {
		t.Fatalf("Rev: %v", err)
	}
	return rev
}

func getRow[K, V any](t *testing.T, s *Store, tb *bolttable.Table[K, V], k K) (V, bool) {
	t.Helper()
	var v V
	var found bool
	if err := s.db.view(t.Context(), func(r *bolttable.ReadTx) (err error) {
		v, found, err = tb.Get(r, k)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return v, found
}

func countRows[K, V any](t *testing.T, s *Store, tb *bolttable.Table[K, V], prefix []byte) int {
	t.Helper()
	n := 0
	if err := s.db.view(t.Context(), func(r *bolttable.ReadTx) error {
		return tb.Scan(r, bolttable.Range{Prefix: prefix}, func(K, *V) (bool, error) { n++; return true, nil })
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

func markFailing(ctx context.Context) context.Context {
	return context.WithValue(ctx, failThis{}, true)
}

func newStore(t *testing.T) *Store {
	t.Helper()
	return mustOpen(t, tempPath(t), options())
}

// failThis marks a call whose commit a fault below refuses.
type failThis struct{}

func faultyStore(t *testing.T, err error) *Store {
	t.Helper()
	opts := options()
	opts.CommitFault = func(ctx context.Context) error {
		if ctx.Value(failThis{}) == nil {
			return nil
		}
		return err
	}
	return mustOpen(t, tempPath(t), opts)
}
