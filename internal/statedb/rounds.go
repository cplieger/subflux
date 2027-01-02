package statedb

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"time"

	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
)

// Round is the searches that one full scan of a source brought into the line, or the
// settings when they have all of it searched anew. Its
// videos are Left, or left the line Searched, put off for Later, or Dropped by a
// person. Found, Refused and Unsaved are its tries.
type Round struct {
	Began, Last                    time.Time
	Source                         media.SourceID
	ID                             int64
	Searched, Later, Dropped, Left int
	Found, Refused, Unsaved        int
	Runs                           bool
}

// ErrNoRound is DropRound's refusal of a round there is not.
var ErrNoRound = errtext.New("no such round")

// roundOf is the round of r, made when this is the first to ask; null when r is no full
// scan. It is open until a person drops it.
func roundOf(ctx context.Context, tx *sqlitestore.Tx, r *Read) (id sql.Null[int64], open bool, err error) {
	if r == nil || r.began == 0 {
		return id, true, nil
	}
	open = true
	_, id.Valid, err = sqlitestore.One(ctx, tx, func(rs *sql.Rows) (struct{}, error) { return struct{}{}, rs.Scan(&id.V, &open) },
		"select id, closed = 0 from rounds where source = ? and began = ?", string(r.src), r.began)
	if err == nil && !id.Valid {
		id.V, id.Valid, err = sqlitestore.One(ctx, tx, scanInt, "insert into rounds (source, began, last) values (?1, ?2, ?2) returning id", string(r.src), r.began)
	}
	return id, open, err
}

// leaves counts w's video as one that leaves its round, in the column how, when w is
// still at its turn and has a round.
func (s *Store) leaves(ctx context.Context, tx *sqlitestore.Tx, w Work, how string) error {
	return exec(ctx, tx, "update rounds set "+how+" = "+how+" + 1, last = ? where id = (select round from queue where video = ? and turn = ?)", s.now().UnixMilli(), w.Inst, w.Gen)
}

// DropRound takes the videos of round id out of the line, but for those in keep, which
// are being searched.
func (s *Store) DropRound(ctx context.Context, id int64, keep []InstanceID) error {
	const rest = "queue where round = ?1 and video not in (select value from json_each(?2))"
	kept, err := listOf(keep)
	if err != nil {
		return err
	}
	return s.save(ctx, "drop a round", func(ctx context.Context, tx *sqlitestore.Tx) error {
		_, known, err := sqlitestore.One(ctx, tx, scanInt, "update rounds set closed = 1, dropped = dropped + (select count(*) from "+rest+"), last = case when exists (select 1 from "+rest+") then ?3 else last end where id = ?1 returning id",
			id, kept, s.now().UnixMilli())
		if err != nil {
			return err
		}
		if !known {
			return ErrNoRound
		}
		return exec(ctx, tx, "delete from "+rest, id, kept)
	})
}

// listOf is ids for json_each.
func listOf(ids []InstanceID) (string, error) {
	b, err := json.Marshal(ids)
	if err != nil {
		return "", errtext.Errorf("a list of videos does not encode: %w", err)
	}
	return orEmpty(b), nil
}

// roundsRun says of a row r of rounds that a source which is on has videos of it left.
const roundsRun = "exists (select 1 from queue where queue.round = r.id and " + served + ")"

// Rounds answers up to limit rounds that had something to search, the newest first.
func (s *Store) Rounds(ctx context.Context, from From, limit int) (Page[Round], error) {
	l := &list{from: "rounds r where (r.searched + r.later + r.dropped > 0 or exists (select 1 from queue where round = r.id))", order: []string{"r.id"}, desc: true}
	return pageOf(ctx, s, l, from, limit, func(ctx context.Context, tx *sqlitestore.Tx, places []string) ([]Round, error) {
		return eachPlace(places, func(id [1]int64) (Round, error) { return readRound(ctx, tx, id[0]) })
	})
}

func readRound(ctx context.Context, tx *sqlitestore.Tx, id int64) (Round, error) {
	r, _, err := sqlitestore.One(ctx, tx, func(rs *sql.Rows) (Round, error) {
		r := Round{ID: id}
		var began, last int64
		err := rs.Scan(&r.Source, &began, &last, &r.Searched, &r.Later, &r.Dropped, &r.Left, &r.Runs, &r.Found, &r.Unsaved, &r.Refused)
		r.Began, r.Last = instant(began), instant(last)
		return r, err
	}, `select source, began, last, searched, later, dropped, (select count(*) from queue where round = r.id), `+roundsRun+`,
		(select count(*) from history where round = r.id and state in (?1, ?2)),
		(select count(*) from history where round = r.id and state = ?3 and refusal = ?4),
		(select count(*) from history where round = r.id and state = ?3 and refusal <> ?4)
		from rounds r where id = ?5`, stateDelivered, stateReplaced, stateRefused, writeFailed, id)
	return r, err
}

// Running are the rounds with videos left, the oldest first.
func (s *Store) Running(ctx context.Context) (out []Round, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error {
		ids, e := sqlitestore.All(ctx, tx, scanInt, "select id from rounds r where "+roundsRun+" order by id")
		if e != nil {
			return e
		}
		for _, id := range ids {
			r, e := readRound(ctx, tx, id)
			if e != nil {
				return e
			}
			out = append(out, r)
		}
		return nil
	})
	return out, err
}

type pause struct{ since, account int64 }

func scanPause(rs *sql.Rows) (p pause, err error) { return p, rs.Scan(&p.since, &p.account) }

// Pause halts every search that no person asked for, until Resume. account is that of
// who does it.
func (s *Store) Pause(ctx context.Context, account int64) error {
	return s.save(ctx, "halt the searches", func(ctx context.Context, tx *sqlitestore.Tx) error {
		return exec(ctx, tx, "insert into paused (one, since, account) values (1, ?, ?) on conflict (one) do nothing", s.now().UnixMilli(), account)
	})
}

// PausedSince is since when the searches are halted, zero while they are not.
func (s *Store) PausedSince(ctx context.Context) (since time.Time, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error {
		p, halted, e := sqlitestore.One(ctx, tx, scanPause, "select since, account from paused")
		if halted {
			since = instant(p.since)
		}
		return e
	})
	return since, err
}

// Resume ends Pause.
func (s *Store) Resume(ctx context.Context) error {
	err := s.save(ctx, "let the searches go on", func(ctx context.Context, tx *sqlitestore.Tx) error { return exec(ctx, tx, "delete from paused") })
	if err == nil {
		s.wake()
	}
	return err
}

// Waiting is a video in the line of searches, or one being searched.
type Waiting struct {
	Title string
	Item  media.Key
	Inst  InstanceID
	Year  int
	Cause WorkCause
}

// Line is the searches as they stand.
type Line struct {
	// PausedSince is zero while they are not halted.
	PausedSince time.Time
	// Now are the videos being searched, and Next the first of those that are due.
	Now, Next []Waiting
	// Left is how many are due, without Now.
	Left int
}

// Line answers how the searches stand while running are being searched, with up to
// limit of those that come next.
func (s *Store) Line(ctx context.Context, running []InstanceID, limit int) (l Line, err error) {
	busy, err := listOf(running)
	if err != nil {
		return l, err
	}
	const due = "from queue where not_before <= ?1 and video not in (select value from json_each(?2)) and "
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error {
		p, halted, e := sqlitestore.One(ctx, tx, scanPause, "select since, account from paused")
		if e != nil {
			return e
		}
		if halted {
			l.PausedSince = instant(p.since)
		}
		scan := func(rs *sql.Rows) (w Waiting, err error) { return w, rs.Scan(&w.Inst, &w.Cause) }
		now, e := sqlitestore.All(ctx, tx, scan, "select j.value, coalesce(q.cause, 0) from json_each(?) j left join queue q on q.video = j.value order by j.key", busy)
		if e != nil {
			return e
		}
		next, e := sqlitestore.All(ctx, tx, scan, "select video, cause "+due+served+" and exists (select 1 from entries e join titles t on t.id = e.title join sources s on s.id = t.source where e.video = queue.video and "+nameable+") order by cause desc, place, video limit ?3", s.now().UnixMilli(), busy, limit)
		if e != nil {
			return e
		}
		left, _, e := sqlitestore.One(ctx, tx, scanInt, "select count(*) "+due+"(not exists (select 1 from sources where enabled = 0) or "+served+")", s.now().UnixMilli(), busy)
		if e != nil {
			return e
		}
		l.Left = int(left)
		if l.Now, e = named(ctx, tx, now); e != nil {
			return e
		}
		l.Next, e = named(ctx, tx, next)
		return e
	})
	return l, err
}

// named are ws with the title and the first episode each has, without those that no
// source which is on lists under a known number.
func named(ctx context.Context, tx *sqlitestore.Tx, ws []Waiting) (out []Waiting, err error) {
	for i := range ws {
		w, known, err := waiting(ctx, tx, ws[i])
		if err != nil {
			return nil, err
		}
		if known {
			out = append(out, w)
		}
	}
	return out, nil
}

// nameable says of an entry e of a title t from a source s that it can be told by title
// and number.
const nameable = "s.enabled = 1 and t.name is not null and (e.season >= 0 or t.kind = 2)"

// waiting is w with the title its video has and the first episode in it; false when no
// source that is on lists it under a known number.
func waiting(ctx context.Context, tx *sqlitestore.Tx, w Waiting) (Waiting, bool, error) {
	var p place
	_, found, err := sqlitestore.One(ctx, tx, func(rs *sql.Rows) (struct{}, error) {
		return struct{}{}, rs.Scan(&w.Title, &w.Year, &p.name, &p.season, &p.episode)
	}, `select t.title, t.year, t.name, e.season, e.episode from entries e join titles t on t.id = e.title join sources s on s.id = t.source
		where e.video = ? and `+nameable+` order by t.id, e.season, e.episode limit 1`, w.Inst)
	if err != nil || !found {
		return w, false, err
	}
	var ok bool
	w.Item, ok = keyOf(p)
	return w, ok, nil
}

// Tally is what came of the tries of one day or from one site.
type Tally struct {
	// Day is when the day begins, and Site the site: one of the two is set.
	Day                               time.Time
	Site                              string
	Added, Replaced, Refused, Retimed int
}

func (t *Tally) add(state int) {
	switch state {
	case stateDelivered:
		t.Added++
	case stateReplaced:
		t.Replaced++
	case stateRefused:
		t.Refused++
	case stateRetimed:
		t.Retimed++
	}
}

// Tallies counts the tries f chooses for each day between two of starts, which rise,
// and for each site over all of them, the one that brought the most first.
func (s *Store) Tallies(ctx context.Context, f HistoryFilter, starts []time.Time) (days, sites []Tally, err error) {
	if len(starts) < 2 {
		return nil, nil, nil
	}
	for _, at := range starts[:len(starts)-1] {
		days = append(days, Tally{Day: at})
	}
	l, of := f.list(), map[string]*Tally{}
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error {
		return sqlitestore.Each(ctx, tx, func(rs *sql.Rows) error {
			var at int64
			var state int
			var site string
			if e := rs.Scan(&at, &state, &site); e != nil {
				return e
			}
			i, found := slices.BinarySearchFunc(days, at, func(d Tally, at int64) int { return cmp.Compare(d.Day.UnixMilli(), at) })
			if !found {
				i--
			}
			days[i].add(state)
			if of[site] == nil {
				of[site] = &Tally{Site: site}
			}
			of[site].add(state)
			return nil
		}, "select h.at, h.state, h.site from "+l.from+" and h.at >= ? and h.at < ?", append(l.args, starts[0].UnixMilli(), starts[len(starts)-1].UnixMilli())...)
	})
	for _, t := range of {
		sites = append(sites, *t)
	}
	slices.SortFunc(sites, func(a, b Tally) int {
		return cmp.Or(cmp.Compare(b.Added+b.Replaced, a.Added+a.Replaced), cmp.Compare(a.Site, b.Site))
	})
	return days, sites, err
}
