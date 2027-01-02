package statedb

import (
	"context"
	"database/sql"
	"errors"

	"github.com/cplieger/go/sqlitestore"
)

// earlier runs after an older state took the place of the file, a backup or the one
// before an update, and before anything reads it. today is what was there, nil when
// this version cannot read that.
//
//   - Unfinished writes of the older day are long over, one way or the other; a
//     person's text in one is kept.
//   - What is known of a site is today's, so that one which has switched a key off
//     is not asked with it again, and what was used up of a day stays used.
//   - The text a person's file had before we timed it exists here alone, also
//     while the timing is under way, so it is kept, though the file counts as
//     theirs now.
//   - A source or media server keeps the key of today where it is the same one at
//     the same address. The others wait for a person.
//   - What the media servers were not told yet is today's, since the files are.
//   - Searches a person has halted stay halted.
//   - Each source is read whole.
func earlier(ctx context.Context, today, tx *sqlitestore.Tx) error {
	for _, q := range []string{
		"insert into originals (folder, name, saved_at, body) select folder, name, made_at, original from plans where act = 2 and original is not null",
		"delete from plan_episodes",
		"delete from plans",
		"update sources set cursor = null, cursor_kinds = 0, read_whole = null",
		"update rules set counted = 0",
	} {
		if err := exec(ctx, tx, q); err != nil {
			return err
		}
	}
	if today == nil {
		return renumber(ctx, tx)
	}
	if err := keysOf(ctx, today, tx); err != nil {
		return err
	}
	if err := renumber(ctx, tx); err != nil {
		return err
	}
	if err := sitesOf(ctx, today, tx); err != nil {
		return err
	}
	if err := errors.Join(refusedOf(ctx, today, tx), untoldOf(ctx, today, tx), pausedOf(ctx, today, tx)); err != nil {
		return err
	}
	kept, err := sqlitestore.All(ctx, today, scanOriginal, `select folder, name, saved_at, body from originals
		union all select folder, name, made_at, original from plans where act = 2 and original is not null`)
	if err != nil {
		return err
	}
	for _, o := range kept {
		if err := exec(ctx, tx, `insert into originals (folder, name, saved_at, body) select ?1, ?2, ?3, ?4
			where not exists (select 1 from originals where folder = ?1 and name = ?2 and body = ?4)`, o.folder, o.name, o.savedAt, o.body); err != nil {
			return err
		}
	}
	return nil
}

type original struct {
	folder, name string
	savedAt      int64
	body         []byte
}

func scanOriginal(rs *sql.Rows) (original, error) {
	var o original
	err := rs.Scan(&o.folder, &o.name, &o.savedAt, &o.body)
	return o, err
}

// untoldOf keeps today's notices for the media servers and videos that tx knows.
func untoldOf(ctx context.Context, today, tx *sqlitestore.Tx) error {
	type notice struct{ server, path string }
	all, err := sqlitestore.All(ctx, today, func(rs *sql.Rows) (n notice, err error) { return n, rs.Scan(&n.server, &n.path) },
		"select u.server, v.path from untold u join videos v on v.id = u.video order by u.id")
	if err != nil {
		return err
	}
	for _, n := range all {
		if err := exec(ctx, tx, "insert or ignore into untold (server, video) select m.id, v.id from media_servers m, videos v where m.id = ? and v.path = ?", n.server, n.path); err != nil {
			return err
		}
	}
	return nil
}

// refusedOf puts today's refused keys in the place of what tx knows, since today's keys
// stay too.
func refusedOf(ctx context.Context, today, tx *sqlitestore.Tx) error {
	type refused struct {
		server, fingerprint   string
		since, reason, status int64
	}
	keys, err := sqlitestore.All(ctx, today, func(rs *sql.Rows) (r refused, err error) {
		return r, rs.Scan(&r.server, &r.fingerprint, &r.since, &r.reason, &r.status)
	}, "select server, fingerprint, since, reason, status from refused_keys")
	if err != nil {
		return err
	}
	if err := exec(ctx, tx, "delete from refused_keys"); err != nil {
		return err
	}
	for _, r := range keys {
		if err := exec(ctx, tx, "insert into refused_keys (server, fingerprint, since, reason, status) values (?, ?, ?, ?, ?)", r.server, r.fingerprint, r.since, r.reason, r.status); err != nil {
			return err
		}
	}
	return nil
}

// pausedOf keeps the searches halted that are.
func pausedOf(ctx context.Context, today, tx *sqlitestore.Tx) error {
	p, halted, err := sqlitestore.One(ctx, today, scanPause, "select since, account from paused")
	if err == nil {
		err = exec(ctx, tx, "delete from paused")
	}
	if err != nil || !halted {
		return err
	}
	return exec(ctx, tx, "insert into paused (one, since, account) values (1, ?, ?)", p.since, p.account)
}

// sitesOf puts what today knows of the sites in the place of what tx does.
func sitesOf(ctx context.Context, today, tx *sqlitestore.Tx) error {
	type site struct {
		name, reason, key, day string
		off, paused            sql.Null[int64]
		used                   int64
	}
	sites, err := sqlitestore.All(ctx, today, func(rs *sql.Rows) (site, error) {
		var s site
		err := rs.Scan(&s.name, &s.off, &s.reason, &s.key, &s.used, &s.day, &s.paused)
		return s, err
	}, "select site, off_since, off_reason, off_key, used, used_day, paused_until from sites")
	if err != nil {
		return err
	}
	if err := exec(ctx, tx, "delete from sites"); err != nil {
		return err
	}
	for _, s := range sites {
		if err := exec(ctx, tx, "insert into sites (site, off_since, off_reason, off_key, used, used_day, paused_until) values (?, ?, ?, ?, ?, ?, ?)",
			s.name, s.off, s.reason, s.key, s.used, s.day, s.paused); err != nil {
			return err
		}
	}
	return nil
}
