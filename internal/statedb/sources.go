package statedb

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"slices"

	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// Activation is what the user's settings mean for the store.
type Activation struct {
	Languages     language.Policy
	Sources       []media.SourceID
	IgnoredCodecs []string
}

// Activate puts all of a in force or none of it: a source that is no longer there
// goes with its titles, and what people made stays. Under other rules every title
// is counted anew before it returns.
func (s *Store) Activate(ctx context.Context, a Activation) error {
	seen := map[media.SourceID]bool{}
	for _, src := range a.Sources {
		if src == "" || seen[src] {
			return errtext.New("an activation names a source twice or with no name")
		}
		seen[src] = true
	}
	next := s.newRules(a.Languages, a.IgnoredCodecs)
	err := s.save(ctx, "put the settings in force", func(ctx context.Context, tx *sqlitestore.Tx) error {
		if err := next.put(ctx, tx); err != nil {
			return err
		}
		return putSources(ctx, tx, a.Sources)
	})
	if err != nil {
		return err
	}
	s.rules.Store(next)
	if err := s.Recount(ctx); err != nil {
		slog.Warn("the missing subtitles are not all counted under the new settings; the next start counts them", "error", errtext.Line(err), "error_type", errtext.Type(err))
	}
	return nil
}

func putSources(ctx context.Context, tx *sqlitestore.Tx, sources []media.SourceID) error {
	for _, src := range sources {
		if err := exec(ctx, tx, "insert into sources (id, entry, connection) values (?, x'', x'') on conflict do nothing", string(src)); err != nil {
			return err
		}
	}
	stored, err := sqlitestore.All(ctx, tx, scanText, "select id from sources")
	if err != nil {
		return err
	}
	for _, src := range stored {
		if slices.Contains(sources, media.SourceID(src)) {
			continue
		}
		if e := dropSource(ctx, tx, src); e != nil {
			return e
		}
	}
	return nil
}

// dropSource deletes src with its titles. All is counted anew after it.
func dropSource(ctx context.Context, tx *sqlitestore.Tx, src string) error {
	titles, err := sqlitestore.All(ctx, tx, scanInt, "select id from titles where source = ?", src)
	if err != nil {
		return err
	}
	for _, id := range titles {
		if _, err := dropTitle(ctx, tx, id); err != nil {
			return err
		}
	}
	if err := exec(ctx, tx, "update rules set counted = 0"); err != nil {
		return err
	}
	return exec(ctx, tx, "delete from sources where id = ?", src)
}

// ScopeChange is what an edit of a source's settings means for what is known of
// it.
type ScopeChange uint8

const (
	// ScopeKept says that nothing changed, or this is the source's first time.
	ScopeKept ScopeChange = iota
	// ScopeBumped says that it may list other titles, or the same at other paths, so the
	// next read is a whole one.
	ScopeBumped
	// ScopePending says that only the connection changed, and the next answer says whether
	// it is the same install.
	ScopePending
)

// ErrSourceInactive says that the source is not in the activation.
var ErrSourceInactive = errtext.New("the media source is not in the activation")

type sourceState struct {
	entry, connection []byte
	proof             string
	cursor, pending   bool
}

func readSource(ctx context.Context, tx *sqlitestore.Tx, src media.SourceID) (sourceState, error) {
	st, found, err := sqlitestore.One(ctx, tx, func(rs *sql.Rows) (sourceState, error) {
		var st sourceState
		err := rs.Scan(&st.entry, &st.connection, &st.proof, &st.cursor, &st.pending)
		return st, err
	}, "select entry, connection, coalesce(proof, ''), cursor is not null, pending from sources where id = ?", string(src))
	if err == nil && !found {
		err = errtext.Errorf("%w: %s", ErrSourceInactive, errtext.Own(string(src)))
	}
	return st, err
}

// replaced says that src is instance now, "" for one that does not tell, and may
// have been another install: the numbers its titles were stored with say nothing,
// and until a whole read has ended it is asked for nothing by them.
func replaced(ctx context.Context, tx *sqlitestore.Tx, src media.SourceID, instance string) error {
	if err := exec(ctx, tx, "update sources set cursor = null, cursor_kinds = 0, proof = nullif(?, ''), pending = 0, read_whole = null where id = ?", instance, string(src)); err != nil {
		return err
	}
	return exec(ctx, tx, "update titles set other_install = 1 where source = ?", string(src))
}

// ReconcileScope compares fp, src's settings now, with those of last time, and
// stores fp. It runs before anything reads src under them, also at the start, so
// an edit made while subflux was stopped is seen.
func (s *Store) ReconcileScope(ctx context.Context, src media.SourceID, fp mediasource.Fingerprints) (change ScopeChange, err error) {
	err = s.save(ctx, "compare a source's settings", func(ctx context.Context, tx *sqlitestore.Tx) error {
		st, e := readSource(ctx, tx, src)
		if e != nil {
			return e
		}
		known := len(st.entry) > 0
		elsewhere := known && !bytes.Equal(st.connection, fp.Connection[:])
		pending := st.pending || elsewhere
		switch {
		case elsewhere && st.proof == "":
			change, pending = ScopeBumped, false
			e = replaced(ctx, tx, src, "")
		case known && !bytes.Equal(st.entry, fp.Entry[:]):
			change = ScopeBumped
			e = dropCursor(ctx, tx, src)
		case pending:
			change = ScopePending
		}
		if e != nil {
			return e
		}
		return exec(ctx, tx, "update sources set entry = ?, connection = ?, pending = ? where id = ?", fp.Entry[:], fp.Connection[:], pending, string(src))
	})
	return change, err
}

// ConfirmScope judges by instance, the id the source's install tells, whether it
// is still the one its titles were read from, and answers whether it is another.
func (s *Store) ConfirmScope(ctx context.Context, src media.SourceID, instance string) (bumped bool, err error) {
	err = s.save(ctx, "see which install a source is", func(ctx context.Context, tx *sqlitestore.Tx) error {
		st, e := readSource(ctx, tx, src)
		if e != nil {
			return e
		}
		if bumped = (st.cursor || st.proof != "") && st.proof != instance; bumped {
			return replaced(ctx, tx, src, instance)
		}
		return exec(ctx, tx, "update sources set pending = 0, proof = nullif(?1, '') where id = ?2 and (pending = 1 or proof is not nullif(?1, ''))", instance, string(src))
	})
	return bumped, err
}

// SourceCursor answers where src's next read of changes begins; false when it has
// to be a whole one.
func (s *Store) SourceCursor(ctx context.Context, src media.SourceID) (c Cursor, found bool, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (rerr error) {
		c, found, rerr = sqlitestore.One(ctx, tx, func(rs *sql.Rows) (Cursor, error) {
			var c2 Cursor
			var position []byte
			var kinds int
			if e := rs.Scan(&position, &kinds, &c2.Proof); e != nil {
				return c2, e
			}
			for _, k := range []media.Kind{media.Episode, media.Movie} {
				if kinds&(1<<k) != 0 {
					c2.Kinds = append(c2.Kinds, k)
				}
			}
			e := c2.Position.UnmarshalBinary(position)
			return c2, e
		}, "select cursor, cursor_kinds, coalesce(proof, '') from sources where id = ? and cursor is not null", string(src))
		return rerr
	})
	return c, found, err
}

// DropCursor makes src's next read a whole one.
func (s *Store) DropCursor(ctx context.Context, src media.SourceID) error {
	return s.save(ctx, "ask for a whole read", func(ctx context.Context, tx *sqlitestore.Tx) error { return dropCursor(ctx, tx, src) })
}

func dropCursor(ctx context.Context, tx *sqlitestore.Tx, src media.SourceID) error {
	return exec(ctx, tx, "update sources set cursor = null, cursor_kinds = 0 where id = ?", string(src))
}

// StoredConditions are the troubles of a source the store knows of: titles whose
// order could not be read, and how many numbers two of its titles have.
type StoredConditions struct {
	Preserved []PreservedRoot
	Conflicts int
}

// PreservedRoot is a title whose record waits for its order to be read: Cause is
// why, and Scheme whose catalogue could not answer.
type PreservedRoot struct {
	Title  string
	Root   mediasource.NativeRef
	Cause  mediasource.Cause
	Scheme media.Scheme
}

// SourceConditions answers src's.
func (s *Store) SourceConditions(ctx context.Context, src media.SourceID) (out StoredConditions, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error {
		n, _, e := sqlitestore.One(ctx, tx, scanInt, "select count(*) from (select 1 from titles where source = ? and name is not null group by name having count(*) > 1)", string(src))
		if e != nil {
			return e
		}
		out.Conflicts = int(n)
		out.Preserved, e = sqlitestore.All(ctx, tx, func(rs *sql.Rows) (PreservedRoot, error) {
			var p PreservedRoot
			e2 := rs.Scan(&p.Root.Kind, &p.Root.ID, &p.Title, &p.Cause, &p.Scheme)
			return p, e2
		}, `select kind, native, title, json_extract(facts, '$.Preserved'), json_extract(facts, '$.PreservedBy') from titles
			where source = ? and json_extract(facts, '$.Preserved') > 0 order by kind, native`, string(src))
		return e
	})
	return out, err
}

// RereadRoots answers src's titles that a change to scheme's catalogue reads
// otherwise: those it could not answer, and those in one of its other orders.
func (s *Store) RereadRoots(ctx context.Context, src media.SourceID, scheme media.Scheme) (out []mediasource.NativeRef, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (rerr error) {
		out, rerr = sqlitestore.All(ctx, tx, func(rs *sql.Rows) (mediasource.NativeRef, error) {
			var r mediasource.NativeRef
			e := rs.Scan(&r.Kind, &r.ID)
			return r, e
		}, `select kind, native from titles where source = ?1 and (json_extract(facts, '$.PreservedBy') = ?2 and json_extract(facts, '$.Preserved') > 0
			or scheme = ?2 and not coalesce(json_extract(facts, '$.Order.KeyOrder'), 0) and coalesce(json_extract(facts, '$.Order.Catalogue'), '') <> '') order by kind, native`, string(src), int(scheme))
		return rerr
	})
	return out, err
}

// putOrders stores the episode lists root came with, or none.
func (r *reporting) putOrders(ctx context.Context, root *mediasource.Root) error {
	ev := root.Evidence
	if ev == nil {
		return exec(ctx, r.tx, "delete from orders where title = ?", r.id)
	}
	c := &ev.Bound.Catalogue
	if id, _ := root.External.Of(root.Scheme); c.Scheme != root.Scheme || c.ID != id {
		return errtext.Errorf("a root names %d in scheme %d, its evidence %d in scheme %d", id, root.Scheme, c.ID, c.Scheme)
	}
	b, err := json.Marshal(ev)
	if err != nil {
		return errtext.Errorf("a series' orders do not encode: %w", err)
	}
	return exec(ctx, r.tx, `insert into orders (title, reading, fetched) values (?, ?, ?)
		on conflict (title) do update set reading = excluded.reading, fetched = excluded.fetched where reading <> excluded.reading`, r.id, b, c.Fetched.UnixMilli())
}

// RootEvidence answers the episode lists src's last report of root came with.
func (s *Store) RootEvidence(ctx context.Context, src media.SourceID, root mediasource.NativeRef) (ev mediasource.RootEvidence, found bool, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error {
		b, ok, e := sqlitestore.One(ctx, tx, func(rs *sql.Rows) ([]byte, error) {
			var b []byte
			e := rs.Scan(&b)
			return slices.Clone(b), e
		}, "select o.reading from orders o join titles t on t.id = o.title where t.source = ? and t.kind = ? and t.native = ?", string(src), int(root.Kind), idText(root.ID))
		if e != nil || !ok {
			return e
		}
		if e2 := json.Unmarshal(b, &ev); e2 != nil {
			return corrupt("a series' orders", e2)
		}
		found = true
		return nil
	})
	return ev, found, err
}
