package statedb

import (
	"context"
	"database/sql"
	"path/filepath"
	"time"

	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
)

var (
	// ErrNotFetched means that subflux has fetched no such subtitle from a site.
	ErrNotFetched = errtext.New("subflux did not fetch this subtitle from a site")
	// ErrNotBarred means that no subtitle with this number is barred there.
	ErrNotBarred = errtext.New("no such subtitle is barred for this item")
	// ErrBarred is an automatic save of a subtitle barred since its search began.
	ErrBarred = errtext.New("a person never wants this subtitle again")
)

// Barred is a subtitle a person never wants again for an episode or film.
type Barred struct {
	Since     time.Time
	Provider  string
	Release   string
	Target    language.Tag
	Candidate [32]byte
	ID        int64
}

// Pardoned is a subtitle that was barred until At.
type Pardoned struct {
	At        time.Time
	Candidate [32]byte
}

// Bar has no search take the subtitle again that subflux saved as name beside inst, for
// any episode inst holds, until Unbar.
func (s *Store) Bar(ctx context.Context, inst InstanceID, name string) error {
	return s.save(ctx, "bar a subtitle", func(ctx context.Context, tx *sqlitestore.Tx) error {
		video, _, err := sqlitestore.One(ctx, tx, scanText, "select path from videos where id = ?", inst)
		if err != nil {
			return err
		}
		n, err := sqlitestore.All(ctx, tx, scanText, `insert into never_again (name, season, episode, site, candidate, release, target, since)
			select distinct t.name, e.season, e.episode, s.site, s.candidate, s.release, s.target, ? from subtitles s, entries e join titles t on t.id = e.title
				where s.folder = ? and s.name = ? and s.video = ? and s.site <> '' and s.candidate is not null and e.video = ? and t.name is not null and (e.season >= 0 or t.kind = 2)
			on conflict (name, season, episode, candidate) do update set since = case when taken_back is null then since else excluded.since end, taken_back = null returning name`, s.now().UnixMilli(), filepath.Dir(video), name, video, inst)
		if err != nil {
			return err
		}
		if len(n) == 0 {
			return ErrNotFetched
		}
		for _, title := range n {
			if _, err := tx.Changed(ctx, changedLibrary, title); err != nil {
				return err
			}
		}
		return nil
	})
}

// Barred answers what is barred for k, the newest first.
func (s *Store) Barred(ctx context.Context, k media.Key) (out []Barred, err error) {
	at := placeOf(k)
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (rerr error) {
		out, rerr = sqlitestore.All(ctx, tx, func(rs *sql.Rows) (b Barred, err error) {
			var target string
			var since int64
			var candidate []byte
			if err := rs.Scan(&b.ID, &b.Provider, &candidate, &b.Release, &target, &since); err != nil {
				return b, err
			}
			b.Target, b.Since = tagOf(target), instant(since)
			return b, candidateOf(&b.Candidate, candidate)
		}, "select id, site, candidate, release, target, since from never_again where name = ? and season = ? and episode = ? and taken_back is null order by id desc", at.name, at.season, at.episode)
		return rerr
	})
	return out, err
}

func candidateOf(to *[32]byte, stored []byte) error {
	if copy(to[:], stored) != len(to) {
		return corrupt("a barred subtitle", errtext.New("its key has another length"))
	}
	return nil
}

// Pardoned answers what was barred for k once and is no more.
func (s *Store) Pardoned(ctx context.Context, k media.Key) (out []Pardoned, err error) {
	at := placeOf(k)
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (rerr error) {
		out, rerr = sqlitestore.All(ctx, tx, func(rs *sql.Rows) (p Pardoned, err error) {
			var candidate []byte
			var ms int64
			if err := rs.Scan(&candidate, &ms); err != nil {
				return p, err
			}
			p.At = instant(ms)
			return p, candidateOf(&p.Candidate, candidate)
		}, "select candidate, taken_back from never_again where name = ? and season = ? and episode = ? and taken_back is not null", at.name, at.season, at.episode)
		return rerr
	})
	return out, err
}

// barred refuses an automatic try of a subtitle that is barred for one of its episodes.
func barred(ctx context.Context, tx *sqlitestore.Tx, d *Download) error {
	if d.Provenance.Manual {
		return nil
	}
	for _, k := range d.Items {
		at := placeOf(k)
		no, err := exists(ctx, tx, "select 1 from never_again where name = ? and season = ? and episode = ? and candidate = ? and taken_back is null", at.name, at.season, at.episode, d.Candidate[:])
		switch {
		case err != nil:
			return err
		case no:
			return ErrBarred
		}
	}
	return nil
}

// Unbar takes the bar id of k back, and has k's videos searched.
func (s *Store) Unbar(ctx context.Context, k media.Key, id int64) error {
	at := placeOf(k)
	err := s.save(ctx, "take a bar back", func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, there, err := sqlitestore.One(ctx, tx, scanInt, "update never_again set taken_back = ? where id = ? and name = ? and season = ? and episode = ? and taken_back is null returning id", s.now().UnixMilli(), id, at.name, at.season, at.episode)
		switch {
		case err != nil:
			return err
		case !there:
			return ErrNotBarred
		}
		if _, err := tx.Changed(ctx, changedLibrary, at.name); err != nil {
			return err
		}
		return exec(ctx, tx, `insert into queue (video, cause, place) select distinct e.video, ?, ? from titles t join entries e on e.title = t.id
				where t.name = ? and e.season = ? and e.episode = ? and e.video is not null
			on conflict (video) do update set round = case when excluded.cause > cause then null else round end, cause = max(cause, excluded.cause), not_before = 0, put_off = null, turn = turn + 1`, int(Item), s.now().UnixMilli(), at.name, at.season, at.episode)
	})
	if err == nil {
		s.wake()
	}
	return err
}
