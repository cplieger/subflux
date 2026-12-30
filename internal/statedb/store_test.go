package statedb

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cplieger/go/core/sealed"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/sqlitestore/storetest"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	keys, err := sealed.OpenKeyFile(t.Context(), filepath.Join(t.TempDir(), "keys", "key"))
	if err == nil {
		err = keys.Create(t.Context())
	}
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(t.Context(), Config{Dir: filepath.Join(t.TempDir(), "live"), Version: "test", Keys: keys.Sealer()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = keys.Close()
		if err := s.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return s
}

func TestTables(t *testing.T) {
	storetest.Rules(t, part())
	s := newStore(t)
	storetest.Queries(t, s.db.DB, ".")
}

// TestWhatABackupHolds fills every column of every table with a value that each
// check and each reference takes.
func TestWhatABackupHolds(t *testing.T) {
	l := newLibrary(t)
	l.exec("delete from rules")
	l.exec("delete from connection_numbers")
	for _, table := range l.texts("select name from sqlite_schema where type = 'table' and name not like 'sqlite%' order by rowid") {
		var cols, values []string
		if err := l.db.Read(t.Context(), func(ctx context.Context, tx *sqlitestore.Tx) error {
			rs, err := tx.QueryContext(ctx, "select * from "+table)
			if err != nil {
				return err
			}
			defer rs.Close()
			types, err := rs.ColumnTypes()
			for _, c := range types {
				cols = append(cols, c.Name())
				values = append(values, map[string]string{"INTEGER": "1", "TEXT": "'{}'", "BLOB": "randomblob(32)", "REAL": "1.5"}[c.DatabaseTypeName()])
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		l.exec("insert into " + table + " (" + strings.Join(cols, ", ") + ") values (" + strings.Join(values, ", ") + ")")
	}
	storetest.Backup(t, l.db.DB, "testdata/backup.golden")
}
