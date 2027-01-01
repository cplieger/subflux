package statedb

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"slices"

	"github.com/cplieger/go/measure/v3"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
)

// Files are the names of the two databases, as what is wrong with one names it.
func Files() []string { return []string{file, accountsFile} }

// State is how the library's database is.
func (s *Store) State(ctx context.Context) (sqlitestore.State, error) {
	st, err := s.db.State(ctx)
	return st, said(err)
}

// Metrics are the figures of both databases.
func (s *Store) Metrics() *measure.Collector {
	return sqlitestore.Metrics(func() *sqlitestore.Set { return s.set })
}

// failed are the ends of a save that are the store's fault or the disk's.
var failed = []error{sqlitestore.ErrFull, sqlitestore.ErrUnknown, sqlitestore.ErrDamaged, sqlitestore.ErrBusy}

// notStored answers whether the store or the disk failed a save, and logs it.
func notStored(what string, err error) bool {
	for _, f := range failed {
		if errors.Is(err, f) {
			slog.Error("store.write.failed", "op", what, "error", errtext.Line(err), "", errtext.Detail(err))
			return true
		}
	}
	return false
}

// Stopped is closed when nobody can know any more what is stored: the program has
// to end, and its next start reads what is there.
func (s *Store) Stopped() <-chan struct{} { return s.db.Stopped() }

// TableStat is one table's number of rows.
type TableStat struct {
	Name string
	Rows int
}

// Inspection is how large the store is, and with Verified what a check found. It
// holds no name, value or secret.
type Inspection struct {
	Tables    []TableStat
	FileBytes int64
	FreeBytes int64
	LogBytes  int64
	// Miscounted are the titles whose number of gaps was wrong; the check has
	// counted them anew.
	Miscounted int
	// Damage is what SQLite found wrong in the file, none in a sound one.
	Damage   []string
	Verified bool
}

// Inspect answers it; with verify SQLite reads the whole file, and every title is
// counted anew.
func (s *Store) Inspect(ctx context.Context, verify bool) (in Inspection, err error) {
	if s.broken != nil {
		return in, s.broken
	}
	if verify {
		if in.Damage, err = s.db.Check(ctx); err != nil {
			return in, errtext.Errorf("could not check the state store: %w", err)
		}
		if in.Miscounted, err = s.recheck(ctx); err != nil {
			return in, err
		}
		in.Verified = true
	}
	st, err := s.db.State(ctx)
	if err != nil {
		return in, errtext.Errorf("could not read the state store's sizes: %w", err)
	}
	in.FileBytes, in.FreeBytes, in.LogBytes = st.Bytes, st.FreeBytes, st.LogBytes
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error {
		names, e := sqlitestore.All(ctx, tx, scanText, "select name from sqlite_schema where type = 'table' and name not like 'sqlite%' order by name")
		if e != nil {
			return e
		}
		for _, name := range names {
			n, _, e2 := sqlitestore.One(ctx, tx, scanInt, `select count(*) from "`+name+`"`)
			if e2 != nil {
				return e2
			}
			in.Tables = append(in.Tables, TableStat{Name: name, Rows: int(n)})
		}
		return nil
	})
	return in, err
}

// recheck counts every title anew and answers how many had other numbers.
func (s *Store) recheck(ctx context.Context) (wrong int, err error) {
	var names []string
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (rerr error) {
		names, rerr = sqlitestore.All(ctx, tx, scanText, "select name from titles where name is not null union select name from missing")
		return rerr
	})
	for len(names) > 0 && err == nil {
		some := names[:min(len(names), 200)]
		names = names[len(some):]
		err = s.save(ctx, "count the gaps", func(ctx context.Context, tx *sqlitestore.Tx) error {
			for _, name := range some {
				same, e := s.countAgain(ctx, tx, name)
				if e != nil {
					return e
				}
				if !same {
					wrong++
				}
			}
			return nil
		})
	}
	return wrong, err
}

// countAgain counts one title anew and says whether the numbers stay.
func (s *Store) countAgain(ctx context.Context, tx *sqlitestore.Tx, name string) (same bool, err error) {
	const numbers = "select coalesce(group_concat(target || variant || ':' || counted || ',' || exact || ',' || close || ',' || lacking || ',' || unknown || ',' || locked, ' ' order by target, variant), '') from missing where name = ?"
	before, _, err := sqlitestore.One(ctx, tx, scanText, numbers, name)
	if err != nil {
		return false, err
	}
	if _, err = s.count(ctx, tx, name); err != nil {
		return false, err
	}
	after, _, err := sqlitestore.One(ctx, tx, scanText, numbers, name)
	return before == after, err
}

// OnListed calls do after each save that changed what the library or the history
// lists. It holds up no save, and does not call stop.
func (s *Store) OnListed(do func(library, history bool)) (stop func()) {
	return s.db.OnSaved(func(changes []sqlitestore.Change) {
		library := slices.ContainsFunc(changes, func(c sqlitestore.Change) bool { return c.Kind == changedLibrary || c.Kind == changedVideos })
		history := slices.ContainsFunc(changes, func(c sqlitestore.Change) bool { return c.Kind == changedHistory })
		if library || history {
			do(library, history)
		}
	})
}

// Announce says once more that the subtitles beside inst changed, as a write would.
func (s *Store) Announce(ctx context.Context, inst InstanceID) error {
	return s.save(ctx, "tell of a changed subtitle", func(ctx context.Context, tx *sqlitestore.Tx) error {
		path, found, err := sqlitestore.One(ctx, tx, scanText, "select path from videos where id = ?", inst)
		if err != nil || !found {
			return err
		}
		names, err := namesOf(ctx, tx, inst)
		if err != nil {
			return err
		}
		return changed(ctx, tx, inst, path, names)
	})
}

// changed says that the subtitles of inst at path are others now: to OnWritten, and to
// every media server that is on, until it is Told.
func changed(ctx context.Context, tx *sqlitestore.Tx, inst InstanceID, path string, names []string) error {
	if err := exec(ctx, tx, "insert or ignore into untold select id, ? from media_servers where enabled = 1", inst); err != nil {
		return err
	}
	_, err := tx.Changed(ctx, changedVideos, append([]string{path}, names...)...)
	return err
}

// Untold are the videos at which each media server still has to look.
func (s *Store) Untold(ctx context.Context) (videos map[string][]string, err error) {
	videos = map[string][]string{}
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, e := sqlitestore.All(ctx, tx, func(rs *sql.Rows) (struct{}, error) {
			var server, path string
			e := rs.Scan(&server, &path)
			videos[server] = append(videos[server], path)
			return struct{}{}, e
		}, "select u.server, v.path from untold u join videos v on v.id = u.video order by u.server, u.video")
		return e
	})
	return videos, err
}

// Told notes that server need not look at the video at path any more.
func (s *Store) Told(ctx context.Context, server, path string) error {
	return s.save(ctx, "note what a media server was told", func(ctx context.Context, tx *sqlitestore.Tx) error {
		return exec(ctx, tx, "delete from untold where server = ? and video = (select id from videos where path = ?)", server, path)
	})
}

// OnWritten calls do with the public names under which subtitles were written,
// retimed or deleted and the paths of their videos, once that is on the disk. do holds up no save, and does
// not call stop, which returns when the last call of do has.
func (s *Store) OnWritten(do func(roots []media.RootKey, videos []string)) (stop func()) {
	return s.db.OnSaved(func(changes []sqlitestore.Change) {
		var roots []media.RootKey
		var videos []string
		for _, c := range changes {
			if c.Kind != changedVideos {
				continue
			}
			videos = append(videos, c.Keys[0])
			c.Keys = c.Keys[1:]
			for _, name := range c.Keys {
				if r, err := media.ParseRootKey(name); err == nil && !slices.Contains(roots, r) {
					roots = append(roots, r)
				}
			}
		}
		if len(videos) > 0 {
			do(roots, slices.Compact(slices.Sorted(slices.Values(videos))))
		}
	})
}
