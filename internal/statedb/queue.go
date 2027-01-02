package statedb

import (
	"context"
	"database/sql"
	"time"

	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
)

// WorkCause is why a video waits to be searched. The higher goes first.
type WorkCause int

// The causes.
const (
	// Scan is a whole read, or a file nobody has searched yet.
	Scan WorkCause = iota + 1
	// Import is a new download the source told of.
	Import
	// Item is a person's wish.
	Item
)

// Work is one waiting video at the turn NextWork read it.
type Work struct {
	Inst InstanceID
	// Round is the one that brought it, 0 for none.
	Round int64
	Gen   uint64
	Cause WorkCause
}

// served says of a row of queue that a source which is on has its video.
const served = "exists (select 1 from entries e join titles t on t.id = e.title join sources s on s.id = t.source where e.video = queue.video and s.enabled = 1)"

// maxWorkLimit bounds one NextWork answer.
const maxWorkLimit = 1000

// EnqueueWork puts each known video into the line once: one that waits already
// keeps its place, takes the higher cause, is due at once and gets a new turn, so
// that the end of a search begun before does not take it out.
func (s *Store) EnqueueWork(ctx context.Context, ids []InstanceID, cause WorkCause) error {
	if cause < Scan || cause > Item {
		return errtext.Errorf("work cause %d is not scan, import or item", cause)
	}
	err := s.save(ctx, "queue a search", func(ctx context.Context, tx *sqlitestore.Tx) error {
		for _, id := range ids {
			if err := exec(ctx, tx, `insert into queue (video, cause, place) select id, ?, ? from videos where id = ?
				on conflict (video) do update set round = case when excluded.cause > cause then null else round end, cause = max(cause, excluded.cause), not_before = 0, put_off = null, turn = turn + 1`, int(cause), s.now().UnixMilli(), id); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		s.wake()
	}
	return err
}

// EnqueueAll has every video searched, as a round of each source that is on: one that
// waits already keeps its cause, its place and its round, and is due at once.
func (s *Store) EnqueueAll(ctx context.Context) error {
	err := s.save(ctx, "queue the library", func(ctx context.Context, tx *sqlitestore.Tx) error {
		now := s.now().UnixMilli()
		sources, err := sqlitestore.All(ctx, tx, scanText, "select id from sources where enabled = 1 order by id")
		if err != nil {
			return err
		}
		for _, src := range sources {
			round, _, err := roundOf(ctx, tx, &Read{src: media.SourceID(src), began: now})
			if err != nil {
				return err
			}
			if err := exec(ctx, tx, `insert into queue (video, cause, place, round) select distinct e.video, ?, ?, ? from titles t join entries e on e.title = t.id where t.source = ? and e.video is not null
				on conflict (video) do update set round = case when cause = ?1 then coalesce(round, excluded.round) else round end`, int(Scan), now, round, src); err != nil {
				return err
			}
		}
		return exec(ctx, tx, "insert into queue (video, cause, place) select id, ?, ? from videos where true on conflict (video) do update set not_before = 0, put_off = null, turn = turn + 1", int(Scan), now)
	})
	if err == nil {
		s.wake()
	}
	return err
}

// NextWork answers up to limit videos that are due, the higher cause first and
// each cause oldest first. One that only switched off sources have waits, and while the
// searches are halted each that no person asked for.
func (s *Store) NextWork(ctx context.Context, limit int) (out []Work, err error) {
	if limit < 1 || limit > maxWorkLimit {
		return nil, errtext.Errorf("the work limit %d is outside 1 to %d", limit, maxWorkLimit)
	}
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (rerr error) {
		out, rerr = sqlitestore.All(ctx, tx, func(rs *sql.Rows) (Work, error) {
			var w Work
			e := rs.Scan(&w.Inst, &w.Gen, &w.Cause, &w.Round)
			return w, e
		}, `select video, turn, cause, coalesce(round, 0) from queue where not_before <= ?
			and (cause = ? or not exists (select 1 from paused)) and `+served+` order by cause desc, place, video limit ?`, s.now().UnixMilli(), int(Item), limit)
		return rerr
	})
	return out, err
}

// AckWork takes out each video still at the turn its Work names.
func (s *Store) AckWork(ctx context.Context, ws []Work) error {
	return s.save(ctx, "end a search", func(ctx context.Context, tx *sqlitestore.Tx) error {
		for _, w := range ws {
			if err := s.leaves(ctx, tx, w, "searched"); err != nil {
				return err
			}
			if err := exec(ctx, tx, "delete from queue where video = ? and turn = ?", w.Inst, w.Gen); err != nil {
				return err
			}
		}
		return nil
	})
}

// RepeatWork is AckWork for a search to repeat: a video still at w's turn waits
// anew, as a scan does, until at.
func (s *Store) RepeatWork(ctx context.Context, w Work, at time.Time) error {
	return s.save(ctx, "repeat a search", func(ctx context.Context, tx *sqlitestore.Tx) error {
		if err := s.leaves(ctx, tx, w, "searched"); err != nil {
			return err
		}
		return exec(ctx, tx, "update queue set round = null, turn = turn + 1, cause = ?, not_before = ?, put_off = null where video = ? and turn = ?", int(Scan), at.UnixMilli(), w.Inst, w.Gen)
	})
}

// DeferWork puts w off until notBefore while it is still at its turn, and answers
// when it was first put off; false when it is not.
func (s *Store) DeferWork(ctx context.Context, w Work, notBefore time.Time) (first time.Time, deferred bool, err error) {
	err = s.save(ctx, "put a search off", func(ctx context.Context, tx *sqlitestore.Tx) error {
		if e := s.leaves(ctx, tx, w, "later"); e != nil {
			return e
		}
		ms, found, e := sqlitestore.One(ctx, tx, scanInt, "update queue set round = null, not_before = ?, put_off = coalesce(put_off, ?) where video = ? and turn = ? returning put_off",
			notBefore.UnixMilli(), s.now().UnixMilli(), w.Inst, w.Gen)
		if found {
			first, deferred = instant(ms), true
		}
		return e
	})
	return first, deferred, err
}

// WorkReady is signalled after each save that put videos into the line, and once
// at the start. It holds one wake, for one reader, who asks NextWork until it
// answers none.
func (s *Store) WorkReady() <-chan struct{} { return s.ready }

func (s *Store) wake() {
	select {
	case s.ready <- struct{}{}:
	default:
	}
}

// moveWaiting has the new downloads that wait for an hour wait until ?1. A search that was
// put off for another reason has put_off, and one that is to be repeated another cause.
const moveWaiting = "update queue set not_before = ?1 where cause = ?2 and put_off is null and not_before > ?3"

// MoveWaiting has the new downloads that wait for an hour wait until then instead, zero
// for no longer.
func (s *Store) MoveWaiting(ctx context.Context, until time.Time) error {
	to := (&Scope{NotBefore: until}).notBefore()
	err := s.save(ctx, "move the new downloads", func(ctx context.Context, tx *sqlitestore.Tx) error {
		return exec(ctx, tx, moveWaiting, to, int(Import), s.now().UnixMilli())
	})
	if err == nil {
		s.wake()
	}
	return err
}
