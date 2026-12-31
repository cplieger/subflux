package statedb

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cplieger/go/core/sealed"
	"github.com/cplieger/go/sqlitestore"
)

// TestBroken: a library that is damaged or gone leaves the accounts usable, and somebody
// who puts one of its files right is noticed.
func TestBroken(t *testing.T) {
	for name, hurt := range map[string]func(at string) error{
		"damaged": func(at string) error { return os.WriteFile(at, []byte(strings.Repeat("no database ", 1000)), 0o600) },
		"gone":    os.Remove,
	} {
		for file, right := range map[string]func(at string) error{
			"the file": func(at string) error { return os.WriteFile(at, []byte("another one"), 0o600) },
			"its log":  func(at string) error { return os.WriteFile(at+"-wal", []byte("a log"), 0o600) },
		} {
			t.Run(name+", "+file, func(t *testing.T) {
				c := Config{Dir: filepath.Join(t.TempDir(), "live"), Version: "test", Keys: sealed.NewEphemeral(), Accounts: []sqlitestore.Part{{Name: "people", Steps: []sqlitestore.Step{{SQL: "create table people (id integer primary key) strict;"}}}}}
				at := filepath.Join(c.Dir, "subflux.db")
				s, err := Open(t.Context(), c)
				if err == nil {
					err = errors.Join(s.Broken(), s.Close(t.Context()), hurt(at))
				}
				if err != nil {
					t.Fatal(err)
				}
				if s, err = Open(t.Context(), c); err != nil {
					t.Fatal(err)
				}
				defer func() { _ = s.Close(context.Background()) }()
				people, err := s.Accounts()
				if s.Broken() == nil || err != nil {
					t.Fatalf("broken = %v, accounts %v", s.Broken(), err)
				}
				if err := people.Save(t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) error {
					return exec(ctx, tx, "insert into people default values")
				}); err != nil {
					t.Errorf("somebody new: %v", err)
				}
				if _, err := s.Inspect(t.Context(), true); !errors.Is(err, s.Broken()) {
					t.Errorf("Inspect = %v, want what is wrong", err)
				}
				if s.PutRight() {
					t.Error("put right although nobody has touched it")
				}
				if err := right(at); err != nil {
					t.Fatal(err)
				}
				if !s.PutRight() {
					t.Error("nobody noticed the other file")
				}
			})
		}
	}
}
