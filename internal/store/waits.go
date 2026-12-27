package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
)

// NoResult is how many searches of Provider for Key at the wish Tag found
// nothing, and when the next may run.
type NoResult struct {
	Next     time.Time
	Provider string
	Tag      language.Tag
	Key      media.Key
	Count    int
}

// placeOf is where what is made for k is kept.
func placeOf(k media.Key) place {
	p := place{name: k.Root().String(), season: noPlace, episode: noPlace}
	if season, episode := k.Place(); k.IsEpisode() {
		p.season, p.episode = season, episode
	}
	return p
}

// keyOf is placeOf's inverse; false for a name no key spells.
func keyOf(p place) (media.Key, bool) {
	root, err := media.ParseRootKey(p.name)
	if err != nil {
		return media.Key{}, false
	}
	return root.At(p.season, p.episode)
}

// NoResults answers what is stored for root's season, any for a film.
func (s *Store) NoResults(ctx context.Context, root media.RootKey, season uint16) (out []NoResult, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error {
		return sqlitestore.Each(ctx, tx, func(rs *sql.Rows) error {
			p := place{name: root.String()}
			var n NoResult
			var tag string
			var next int64
			if err := rs.Scan(&p.season, &p.episode, &n.Provider, &tag, &n.Count, &next); err != nil {
				return err
			}
			if k, ok := keyOf(p); ok {
				n.Key, n.Tag, n.Next = k, tagOf(tag), instant(next)
				out = append(out, n)
			}
			return nil
		}, "select season, episode, site, target, times, not_before from waits where name = ? and season in (?, ?) order by season, episode, target, site", root.String(), season, noPlace)
	})
	return out, err
}

// PutNoResults stores rows; one with Count 0 deletes the stored one.
func (s *Store) PutNoResults(ctx context.Context, rows []NoResult) error {
	for i := range rows {
		if rows[i].Count < 0 {
			return errtext.Errorf("the no-result count %d is negative", rows[i].Count)
		}
	}
	return s.save(ctx, "note what a site did not have", func(ctx context.Context, tx *sqlitestore.Tx) error {
		for i := range rows {
			n := &rows[i]
			p := placeOf(n.Key)
			q, args := "delete from waits where name = ? and season = ? and episode = ? and site = ? and target = ?", []any{p.name, p.season, p.episode, n.Provider, n.Tag.String()}
			if n.Count > 0 {
				q = `insert into waits (name, season, episode, site, target, times, not_before) values (?, ?, ?, ?, ?, ?, ?)
					on conflict (name, season, episode, site, target) do update set times = excluded.times, not_before = excluded.not_before`
				args = append(args, n.Count, n.Next.UnixMilli())
			}
			if err := exec(ctx, tx, q, args...); err != nil {
				return err
			}
		}
		return nil
	})
}

// CredentialDisable is a site's key it has refused: the key's fingerprint, why,
// and since when.
type CredentialDisable struct {
	At          time.Time
	Provider    string
	Fingerprint string
	Reason      string
}

// CredentialDisable answers provider's record; false for none.
func (s *Store) CredentialDisable(ctx context.Context, provider string) (d CredentialDisable, found bool, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (rerr error) {
		d, found, rerr = sqlitestore.One(ctx, tx, func(rs *sql.Rows) (CredentialDisable, error) {
			d := CredentialDisable{Provider: provider}
			var since int64
			err := rs.Scan(&since, &d.Reason, &d.Fingerprint)
			d.At = instant(since)
			return d, err
		}, "select off_since, off_reason, off_key from sites where site = ? and off_since is not null", provider)
		return rerr
	})
	return d, found, err
}

var errNoProvider = errtext.New("a credential-disable record names no provider")

// PutCredentialDisable switches d's site off until its key changes.
func (s *Store) PutCredentialDisable(ctx context.Context, d CredentialDisable) error {
	if d.Provider == "" {
		return errNoProvider
	}
	return s.save(ctx, "switch a site off", func(ctx context.Context, tx *sqlitestore.Tx) error {
		return exec(ctx, tx, `insert into sites (site, off_since, off_reason, off_key) values (?, ?, ?, ?)
			on conflict (site) do update set off_since = excluded.off_since, off_reason = excluded.off_reason, off_key = excluded.off_key`, d.Provider, d.At.UnixMilli(), d.Reason, d.Fingerprint)
	})
}

// DeleteCredentialDisable switches provider on again.
func (s *Store) DeleteCredentialDisable(ctx context.Context, provider string) error {
	if provider == "" {
		return errNoProvider
	}
	return s.save(ctx, "switch a site on", func(ctx context.Context, tx *sqlitestore.Tx) error {
		return exec(ctx, tx, "update sites set off_since = null, off_reason = '', off_key = '' where site = ?", provider)
	})
}
