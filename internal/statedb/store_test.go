package statedb

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/core/sealed"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/sqlitestore/storetest"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediasource"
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

// TestStoreErrorsInOwnWords: what a person reads of a store that cannot read or save says in
// subflux's words what is wrong, and nothing the database, a path or a key has said.
func TestStoreErrorsInOwnWords(t *testing.T) {
	ctx := t.Context()
	raw := func(err error) error { return fmt.Errorf("/made-up/raw words: %w", err) }
	says := func(what string, err error, want string) {
		t.Helper()
		line := errtext.Line(err)
		if err == nil || !strings.Contains(line, want) || strings.Contains(line, "made-up") || strings.Contains(line, "sqlite") {
			t.Errorf("%s says %q, want %q and nothing of the database's own", what, line, want)
		}
	}
	l := writing(t)
	for err, want := range map[error]string{
		sqlitestore.ErrFull: "the disk is full", sqlitestore.ErrBusy: "the database is busy",
		sqlitestore.ErrDamaged: "the database is damaged", sqlitestore.ErrUnknown: "nobody knows whether the database stored this",
		sqlitestore.ErrDisk: "the disk refuses to save", sqlitestore.ErrGone: "the data folder is not in its place",
		errors.New("disk I/O error (made-up)"): "an unexpected error",
	} {
		undo := storetest.RefuseSaves(t, l.db.DB, raw(err))
		serr := l.DropCursor(ctx, "sonarr")
		says("a save", serr, want)
		if named := want != "an unexpected error"; errors.Is(serr, ErrCommit) != named {
			t.Errorf("a save that ends with %q counts as one the store failed: %v, want %v", want, !named, named)
		}
		undo()
		undo = storetest.FailReads(t, l.db.DB, raw(err))
		_, rerr := l.Sources(ctx)
		says("a read", rerr, want)
		undo()
	}
	l.must(l.Close(ctx))
	_, err := l.Sources(ctx)
	says("a read of a closed store", err, "the database is closed")
	says("a save to a closed store", l.DropCursor(ctx, "sonarr"), "the database is closed")
	files, err := filepath.Glob(filepath.Join(l.config.Dir, file+"*"))
	l.must(err)
	for _, name := range files {
		if st, err := os.Stat(name); err == nil && st.Mode().IsRegular() && st.Size() > 0 {
			l.must(os.WriteFile(name, []byte(strings.Repeat("made-up bytes ", 1000)), 0o600))
		}
	}
	_, err = Open(ctx, l.config)
	says("a start on a broken file", err, "the database is damaged")
	if strings.Contains(errtext.Line(err), l.config.Dir) {
		t.Errorf("a start on a broken file says where it lies: %v", err)
	}
}

// TestInspectHoldsNoSecret: the sizes and counts of a store that holds a key, a name and a
// path say none of them.
func TestInspectHoldsNoSecret(t *testing.T) {
	l := writing(t)
	l.must(l.edit("sonarr", func(c *mediasource.Config) {
		c.APIKey, c.PublicURL = masked.NewSecret("made-up-key"), "http://made-up.example"
	}))
	l.report("sonarr", series("made-up", 5), ep("9", 1, "/tv/made-up.mkv"))
	in, err := l.Inspect(t.Context(), true)
	if err != nil || len(in.Tables) == 0 {
		t.Fatalf("%+v, %v", in, err)
	}
	sealed := l.texts("select api_key from sources where id = 'sonarr'")[0]
	if said := fmt.Sprintf("%+v", in); strings.Contains(said, "made-up") || strings.Contains(said, sealed) || strings.Contains(said, "/tv/") {
		t.Errorf("it says %s", said)
	}
}
