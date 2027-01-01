package statedb

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/cplieger/go/core/errcode"
	"github.com/cplieger/go/core/masked"
	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/go/sqlitestore/settings"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediasource"
)

// The refusals of a save of a source or a media server.
var (
	// ErrNoConnection says that there is none of this id.
	ErrNoConnection = errtext.New("there is no such source or media server")
	// ErrStaleConnection says that somebody else has saved it in the meantime.
	ErrStaleConnection = errtext.New("the source or media server was saved elsewhere in the meantime")
	// ErrConnectionsFull says that there are as many as there can be.
	ErrConnectionsFull = errtext.New("there are as many sources or media servers as there can be")
)

// FieldAddressFirst refuses other paths in the save that changes the address:
// what is known of the files under the old paths is then somebody else's.
const FieldAddressFirst errcode.Code = "address_first"

const (
	sourcesTable = "sources"
	serversTable = "media_servers"
)

// ChangedConnections is the kind of every change of a source or a media server.
const ChangedConnections = "connections"

// Stored is what the store says of a source or a media server beside its
// configuration.
type Stored struct {
	Tag string
	Key settings.SecretState
	// from is the tag its newest save started from, and attempt what tells that
	// save from every other.
	from, attempt string
}

// Seen is what whoever saves or deletes a thing, such as a source or the timing
// of a subtitle, has seen of it. The same Attempt with the same Tag is the same save, sent again after its
// answer was lost: it changes nothing. An empty one is never known again.
type Seen struct{ Tag, Attempt string }

// SourceRow is a media source as it is stored.
type SourceRow struct {
	mediasource.Config
	Stored
	// ReadWhole is when it was last read whole, zero when not since the last
	// change that asks for it.
	ReadWhole time.Time
	// Pending says that its connection has changed and nobody knows yet whether
	// it is still the same install.
	Pending bool
}

// ServerRow is a media server as it is stored.
type ServerRow struct {
	mediaserver.Config
	Stored
}

// Connections answers every media source and media server, by id, as tx sees
// them.
func (s *Store) Connections(ctx context.Context, tx *sqlitestore.Tx) ([]SourceRow, []ServerRow, error) {
	sources, err := s.sourceRows(ctx, tx, "")
	if err != nil {
		return nil, nil, err
	}
	servers, err := s.serverRows(ctx, tx, "")
	return sources, servers, err
}

// Sources answers every media source, by id.
func (s *Store) Sources(ctx context.Context) (out []SourceRow, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (rerr error) {
		out, rerr = s.sourceRows(ctx, tx, "")
		return rerr
	})
	return out, err
}

// MediaServers answers every media server, by id.
func (s *Store) MediaServers(ctx context.Context) (out []ServerRow, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (rerr error) {
		out, rerr = s.serverRows(ctx, tx, "")
		return rerr
	})
	return out, err
}

// connection is what the two tables have in common.
type connection struct {
	id, kind, url, tag string
	from, attempt      string
	paths              []byte
	key                sql.NullString
	keyNumber          int64
	enabled            bool
}

func (c *connection) open(s *Store, table string) (st Stored, key masked.Secret, paths []mediasource.PathMapping, err error) {
	if err = json.Unmarshal(c.paths, &paths); err != nil {
		return st, key, nil, corrupt("the paths of a source or media server", err)
	}
	st = Stored{Tag: c.tag, Key: settings.Again, from: c.from, attempt: c.attempt}
	if key, err = settings.OpenSealed(s.config.Keys, table, sealedFor(c.id, c.url), c.keyNumber, c.key.String); err == nil {
		st.Key = settings.Usable
	} else if !errors.Is(err, settings.ErrDoesNotOpen) {
		return st, key, nil, err
	}
	return st, key, paths, nil
}

// sourceRows are every source, or the one id names.
func (s *Store) sourceRows(ctx context.Context, tx *sqlitestore.Tx, id media.SourceID) ([]SourceRow, error) {
	return sqlitestore.All(ctx, tx, func(rs *sql.Rows) (SourceRow, error) {
		var c connection
		var r SourceRow
		var tags sql.NullString
		var whole sql.NullInt64
		if err := rs.Scan(&c.id, &c.kind, &c.url, &c.enabled, &c.paths, &c.key, &c.keyNumber, &c.tag, &c.from, &c.attempt, &r.PublicURL, &tags, &r.Number, &r.Pending, &whole); err != nil {
			return r, err
		}
		if tags.Valid {
			if err := json.Unmarshal([]byte(tags.String), &r.ExcludeTags); err != nil {
				return r, corrupt("the exclude tags of a source", err)
			}
		}
		if whole.Valid {
			r.ReadWhole = time.UnixMilli(whole.Int64)
		}
		r.ID, r.Type, r.URL, r.Enabled = media.SourceID(c.id), c.kind, c.url, c.enabled
		var err error
		r.Stored, r.APIKey, r.PathMappings, err = c.open(s, sourcesTable)
		return r, err
	}, `select id, kind, url, enabled, paths, api_key, key_number, tag, tag_from, attempt, public_url, exclude_tags, number, pending, read_whole
		from sources where ?1 in ('', id) order by id`, string(id))
}

func (s *Store) serverRows(ctx context.Context, tx *sqlitestore.Tx, id string) ([]ServerRow, error) {
	return sqlitestore.All(ctx, tx, func(rs *sql.Rows) (ServerRow, error) {
		var c connection
		var r ServerRow
		if err := rs.Scan(&c.id, &c.kind, &c.url, &c.enabled, &c.paths, &c.key, &c.keyNumber, &c.tag, &c.from, &c.attempt); err != nil {
			return r, err
		}
		r.ID, r.Type, r.URL, r.Enabled = c.id, c.kind, c.url, c.enabled
		var err error
		r.Stored, r.APIKey, r.PathMappings, err = c.open(s, serversTable)
		return r, err
	}, "select id, kind, url, enabled, paths, api_key, key_number, tag, tag_from, attempt from media_servers where ?1 in ('', id) order by id", id)
}

// seen is the row an id names, as by has seen it. repeated says that by's save
// was here already.
func seen[T any](rows []T, err error, by Seen, stored func(*T) *Stored) (row T, repeated bool, _ error) {
	if row, err = first(rows, err); err != nil {
		return row, false, err
	}
	switch st := stored(&row); {
	case st.Tag == by.Tag:
		return row, false, nil
	case by.Attempt != "" && st.attempt == by.Attempt && st.from == by.Tag:
		return row, true, nil
	}
	return row, false, ErrStaleConnection
}

func (s *Store) source(ctx context.Context, tx *sqlitestore.Tx, id media.SourceID, by Seen) (r SourceRow, repeated bool, err error) {
	rows, err := s.sourceRows(ctx, tx, id)
	return seen(rows, err, by, func(r *SourceRow) *Stored { return &r.Stored })
}

func (s *Store) server(ctx context.Context, tx *sqlitestore.Tx, id string, by Seen) (r ServerRow, repeated bool, err error) {
	rows, err := s.serverRows(ctx, tx, id)
	return seen(rows, err, by, func(r *ServerRow) *Stored { return &r.Stored })
}

func nextNumber(ctx context.Context, tx *sqlitestore.Tx) (int64, error) {
	n, _, err := sqlitestore.One(ctx, tx, scanInt, "update connection_numbers set last = last + 1 returning last")
	return n, err
}

// room refuses one more row in table, and an id it has already.
func room(ctx context.Context, tx *sqlitestore.Tx, table, id string, limit int64) error {
	ids, err := sqlitestore.All(ctx, tx, scanText, "select id from "+table)
	switch {
	case err != nil:
		return err
	case slices.Contains(ids, id):
		return errcode.FieldErrors{{Path: "id", Code: errcode.FieldDuplicate}}
	case int64(len(ids)) >= limit:
		return ErrConnectionsFull
	}
	return nil
}

// AddSource stores a checked source with its key.
func (s *Store) AddSource(ctx context.Context, tx *sqlitestore.Tx, c *mediasource.Config) (SourceRow, error) {
	if c.APIKey.IsZero() {
		return SourceRow{}, errNoKey()
	}
	return s.addSource(ctx, tx, c)
}

func errNoKey() error {
	return errcode.FieldErrors{{Path: "api_key", Code: errcode.FieldRequired}}
}

// addSource is AddSource also for one without a key, which waits for it.
func (s *Store) addSource(ctx context.Context, tx *sqlitestore.Tx, c *mediasource.Config) (SourceRow, error) {
	if err := room(ctx, tx, sourcesTable, string(c.ID), mediasource.MaxSources); err != nil {
		return SourceRow{}, err
	}
	n, err := nextNumber(ctx, tx)
	if err != nil {
		return SourceRow{}, err
	}
	key, paths, err := s.seal(sourcesTable, string(c.ID), c.URL, n, c.APIKey, c.PathMappings)
	if err != nil {
		return SourceRow{}, err
	}
	tags, err := tagsText(c.ExcludeTags)
	if err != nil {
		return SourceRow{}, err
	}
	tag := rand.Text()
	err = exec(ctx, tx, `insert into sources (id, kind, url, public_url, enabled, paths, exclude_tags, api_key, key_number, tag, number)
		values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, string(c.ID), c.Type, c.URL, c.PublicURL, c.Enabled, paths, tags, key, n, tag, n)
	if err != nil {
		return SourceRow{}, err
	}
	r, _, err := s.source(ctx, tx, c.ID, Seen{Tag: tag})
	return r, err
}

// AddMediaServer stores a checked media server with its key.
func (s *Store) AddMediaServer(ctx context.Context, tx *sqlitestore.Tx, c *mediaserver.Config) (ServerRow, error) {
	if c.APIKey.IsZero() {
		return ServerRow{}, errNoKey()
	}
	return s.addServer(ctx, tx, c)
}

func (s *Store) addServer(ctx context.Context, tx *sqlitestore.Tx, c *mediaserver.Config) (ServerRow, error) {
	if err := room(ctx, tx, serversTable, c.ID, mediaserver.MaxServers); err != nil {
		return ServerRow{}, err
	}
	n, err := nextNumber(ctx, tx)
	if err != nil {
		return ServerRow{}, err
	}
	key, paths, err := s.seal(serversTable, c.ID, c.URL, n, c.APIKey, c.PathMappings)
	if err != nil {
		return ServerRow{}, err
	}
	tag := rand.Text()
	err = exec(ctx, tx, "insert into media_servers (id, kind, url, enabled, paths, api_key, key_number, tag) values (?, ?, ?, ?, ?, ?, ?, ?)",
		c.ID, c.Type, c.URL, c.Enabled, paths, key, n, tag)
	if err != nil {
		return ServerRow{}, err
	}
	r, _, err := s.server(ctx, tx, c.ID, Seen{Tag: tag})
	return r, err
}

// sealedFor is what a key is sealed for, so that it opens nowhere else: who it is of, and the
// address it is sent to.
func sealedFor(id, url string) string { return id + " at " + url }

func (s *Store) seal(table, id, url string, number int64, key masked.Secret, ms []mediasource.PathMapping) (sealed sql.NullString, paths string, err error) {
	if !key.IsZero() {
		sealed.Valid = true
		sealed.String, err = settings.Seal(s.config.Keys, table, sealedFor(id, url), number, key)
	}
	if err != nil {
		return sealed, "", err
	}
	paths, err = pathsText(ms)
	return sealed, paths, err
}

func pathsText(ms []mediasource.PathMapping) (string, error) {
	if ms == nil {
		ms = []mediasource.PathMapping{}
	}
	b, err := json.Marshal(ms)
	return string(b), err
}

func tagsText(tags []string) (sql.NullString, error) {
	if tags == nil {
		return sql.NullString{}, nil
	}
	b, err := json.Marshal(tags)
	return sql.NullString{String: string(b), Valid: true}, err
}

// SaveSource stores c, checked, in the place of the source of its id, which
// keeps its key when c has none. Before the key goes to another address mayMove is
// asked, and what it refuses with is the answer.
//
// Under another address or key it may be another install: while nobody knows,
// nothing is written for its titles, and where it never told which one it is,
// it counts as another. Other paths or tags ask for a whole read.
func (s *Store) SaveSource(ctx context.Context, tx *sqlitestore.Tx, by Seen, c *mediasource.Config, mayMove func() error) (r SourceRow, only int, err error) {
	was, repeated, err := s.source(ctx, tx, c.ID, by)
	if err != nil {
		return was, 0, err
	}
	if only, err = onlyHere(ctx, tx, c.ID); err != nil || repeated {
		return was, only, err
	}
	next, moved := *c, c.URL != was.URL
	switch {
	case next.Type != was.Type:
		return was, only, errcode.FieldErrors{{Path: "type", Code: errcode.FieldEnum}}
	case moved && !slices.Equal(next.PathMappings, was.PathMappings):
		return was, only, errcode.FieldErrors{{Path: "path_mappings", Code: FieldAddressFirst}}
	}
	if next.APIKey, err = keyFor(c.APIKey, was.APIKey, moved, mayMove); err != nil {
		return was, only, err
	}
	err = s.putSource(ctx, tx, by, &was, &next, mediasource.Compare(&was.Config, &next))
	if err != nil {
		return was, only, err
	}
	r, err = first(s.sourceRows(ctx, tx, c.ID))
	return r, only, err
}

// keyFor is the key of a connection after a save: given, or the stored one where that may
// go to the address.
func keyFor(given, stored masked.Secret, moved bool, mayMove func() error) (masked.Secret, error) {
	if !given.IsZero() || stored.IsZero() {
		return given, nil
	}
	if moved {
		if err := mayMove(); err != nil {
			return given, err
		}
	}
	return stored, nil
}

func (s *Store) putSource(ctx context.Context, tx *sqlitestore.Tx, by Seen, was *SourceRow, next *mediasource.Config, edit mediasource.Edit) error {
	id, number := string(next.ID), was.Number
	if edit > mediasource.EditLink || next.Enabled != was.Enabled {
		n, err := nextNumber(ctx, tx)
		if err != nil {
			return err
		}
		number = n
	}
	paths, perr := pathsText(next.PathMappings)
	tags, terr := tagsText(next.ExcludeTags)
	err := errors.Join(perr, terr)
	if err == nil {
		err = exec(ctx, tx, "update sources set url = ?, public_url = ?, enabled = ?, paths = ?, exclude_tags = ?, tag = ?, tag_from = ?, attempt = ?, number = ? where id = ?",
			next.URL, next.PublicURL, next.Enabled, paths, tags, rand.Text(), by.Tag, by.Attempt, number, id)
	}
	newKey, moved := !next.APIKey.Equal(was.APIKey), next.URL != was.URL
	if err == nil && (newKey || moved) && !next.APIKey.IsZero() {
		err = s.putKey(ctx, tx, sourcesTable, id, next.URL, number, next.APIKey)
	}
	if err == nil && edit == mediasource.EditContent {
		err = dropCursor(ctx, tx, next.ID)
	}
	if err == nil && (newKey || moved) {
		err = doubt(ctx, tx, next.ID)
	}
	return err
}

// doubt says that src may be another install from now on. It is one for sure
// where it has never told which one it is.
func doubt(ctx context.Context, tx *sqlitestore.Tx, src media.SourceID) error {
	told, err := exists(ctx, tx, "select 1 from sources where id = ? and proof is not null", string(src))
	if err != nil {
		return err
	}
	if !told {
		return replaced(ctx, tx, src, "")
	}
	return exec(ctx, tx, "update sources set pending = 1 where id = ?", string(src))
}

func (s *Store) putKey(ctx context.Context, tx *sqlitestore.Tx, table, id, url string, number int64, key masked.Secret) error {
	sealed, err := settings.Seal(s.config.Keys, table, sealedFor(id, url), number, key)
	if err != nil {
		return err
	}
	return exec(ctx, tx, "update "+table+" set api_key = ?, key_number = ? where id = ?", sealed, number, id)
}

// SaveMediaServer stores c, checked, in the place of the media server of its
// id, which keeps its key when c has none. mayMove is as for a source.
func (s *Store) SaveMediaServer(ctx context.Context, tx *sqlitestore.Tx, by Seen, c *mediaserver.Config, mayMove func() error) (ServerRow, error) {
	was, repeated, err := s.server(ctx, tx, c.ID, by)
	if err != nil || repeated {
		return was, err
	}
	if c.Type != was.Type {
		return was, errcode.FieldErrors{{Path: "type", Code: errcode.FieldEnum}}
	}
	moved := c.URL != was.URL
	key, err := keyFor(c.APIKey, was.APIKey, moved, mayMove)
	if err != nil {
		return was, err
	}
	paths, err := pathsText(c.PathMappings)
	if err != nil {
		return was, err
	}
	next := rand.Text()
	err = exec(ctx, tx, "update media_servers set url = ?, enabled = ?, paths = ?, tag = ?, tag_from = ?, attempt = ? where id = ?", c.URL, c.Enabled, paths, next, by.Tag, by.Attempt, c.ID)
	if err != nil {
		return was, err
	}
	if !key.IsZero() && (moved || !key.Equal(was.APIKey)) {
		n, nerr := nextNumber(ctx, tx)
		if nerr != nil {
			return was, nerr
		}
		err = s.putKey(ctx, tx, serversTable, c.ID, c.URL, n, key)
		if err != nil {
			return was, err
		}
	}
	r, _, err := s.server(ctx, tx, c.ID, Seen{Tag: next})
	return r, err
}

// DeleteSource deletes the source with its titles. Their files stay, and so does
// what people made for them. A Recount has to follow.
func (s *Store) DeleteSource(ctx context.Context, tx *sqlitestore.Tx, id media.SourceID, by Seen) error {
	if _, _, err := s.source(ctx, tx, id, by); err != nil {
		return err
	}
	return dropSource(ctx, tx, string(id))
}

// Source answers the source of id, and how many of its titles no other source
// lists.
func (s *Store) Source(ctx context.Context, id media.SourceID) (r SourceRow, only int, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (rerr error) {
		if r, rerr = first(s.sourceRows(ctx, tx, id)); rerr == nil {
			only, rerr = onlyHere(ctx, tx, id)
		}
		return rerr
	})
	return r, only, err
}

// MediaServer answers the media server of id.
func (s *Store) MediaServer(ctx context.Context, id string) (r ServerRow, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (rerr error) {
		r, rerr = first(s.serverRows(ctx, tx, id))
		return rerr
	})
	return r, err
}

func first[T any](rows []T, err error) (row T, _ error) {
	switch {
	case err != nil:
		return row, err
	case len(rows) == 0:
		return row, ErrNoConnection
	}
	return rows[0], nil
}

func onlyHere(ctx context.Context, tx *sqlitestore.Tx, id media.SourceID) (int, error) {
	n, _, err := sqlitestore.One(ctx, tx, scanInt, `select count(*) from titles t where t.source = ?1
		and (t.name is null or not exists (select 1 from titles o where o.name = t.name and o.source <> ?1))`, string(id))
	return int(n), err
}

// DeleteMediaServer deletes it.
func (s *Store) DeleteMediaServer(ctx context.Context, tx *sqlitestore.Tx, id string, by Seen) error {
	if _, _, err := s.server(ctx, tx, id, by); err != nil {
		return err
	}
	return exec(ctx, tx, "delete from media_servers where id = ?", id)
}

// Change runs do as one save of sources or media servers; what names it for the
// log.
func (s *Store) Change(ctx context.Context, what string, do func(context.Context, *sqlitestore.Tx) error) error {
	return s.save(ctx, what, func(ctx context.Context, tx *sqlitestore.Tx) error {
		if err := do(ctx, tx); err != nil {
			return err
		}
		_, err := tx.Changed(ctx, ChangedConnections)
		return err
	})
}

// keysOf gives the connections tx has back the keys of today, where today has
// the same one at the same address; the others wait for a person. Each source
// gets a number today never gave.
func keysOf(ctx context.Context, today, tx *sqlitestore.Tx) error {
	last, _, err := sqlitestore.One(ctx, today, scanInt, "select last from connection_numbers")
	if err != nil {
		return err
	}
	if err := exec(ctx, tx, "update connection_numbers set last = max(last, ?)", last); err != nil {
		return err
	}
	type key struct {
		id, kind, url string
		text          sql.NullString
		number        int64
	}
	for _, table := range []string{sourcesTable, serversTable} {
		keys, err := sqlitestore.All(ctx, today, func(rs *sql.Rows) (key, error) {
			var k key
			err := rs.Scan(&k.id, &k.kind, &k.url, &k.text, &k.number)
			return k, err
		}, "select id, kind, url, api_key, key_number from "+table)
		if err != nil {
			return err
		}
		for _, k := range keys {
			if err := exec(ctx, tx, "update "+table+" set api_key = ?, key_number = ? where id = ? and kind = ? and url = ?", k.text, k.number, k.id, k.kind, k.url); err != nil {
				return err
			}
		}
	}
	return nil
}

// renumber gives every source a new number and all of them new tags, so nothing
// that began before may end.
func renumber(ctx context.Context, tx *sqlitestore.Tx) error {
	for _, q := range []string{
		"update sources set number = (select last from connection_numbers) + (select count(*) from sources o where o.id <= sources.id), tag = lower(hex(randomblob(16)))",
		"update connection_numbers set last = last + (select count(*) from sources)",
		"update media_servers set tag = lower(hex(randomblob(16)))",
	} {
		if err := exec(ctx, tx, q); err != nil {
			return err
		}
	}
	return nil
}
