package statedb

import (
	"context"
	"database/sql"

	"github.com/cplieger/go/callgate"
	"github.com/cplieger/go/sqlitestore"
)

// Disables are the keys that server refused three times.
func (s *Store) Disables(ctx context.Context, server string) (out []callgate.Record, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (rerr error) {
		out, rerr = sqlitestore.All(ctx, tx, func(rs *sql.Rows) (r callgate.Record, err error) {
			var since int64
			err = rs.Scan(&r.Fingerprint, &since, &r.Reason, &r.Status)
			r.At = instant(since)
			return r, err
		}, "select fingerprint, since, reason, status from refused_keys where server = ? order by since", server)
		return rerr
	})
	return out, err
}

// PutDisable keeps r, a key that server refused.
func (s *Store) PutDisable(ctx context.Context, server string, r callgate.Record) error {
	return s.save(ctx, "keep a refused key", func(ctx context.Context, tx *sqlitestore.Tx) error {
		return exec(ctx, tx, `insert into refused_keys (server, fingerprint, since, reason, status) values (?, ?, ?, ?, ?)
			on conflict (server, fingerprint) do update set since = excluded.since, reason = excluded.reason, status = excluded.status`, server, r.Fingerprint, r.At.UnixMilli(), int(r.Reason), r.Status)
	})
}

// DeleteDisable forgets the key of fingerprint.
func (s *Store) DeleteDisable(ctx context.Context, server, fingerprint string) error {
	return s.save(ctx, "forget a refused key", func(ctx context.Context, tx *sqlitestore.Tx) error {
		return exec(ctx, tx, "delete from refused_keys where server = ? and fingerprint = ?", server, fingerprint)
	})
}
