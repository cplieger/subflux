package statedb

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"time"

	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
)

// VideoStamp is which version of a video file was read.
type VideoStamp struct{ Size, MtimeNs int64 }

// EmbeddedTrack is one subtitle stream inside a video file.
type EmbeddedTrack struct {
	Codec, Title string
	Tag          language.Tag
	Index        int
	Flags        language.Flags
}

// VideoProbe is what reading a video file found; one that failed has a zero
// Stamp and says nothing of what is inside.
type VideoProbe struct {
	Tracks []EmbeddedTrack
	Stamp  VideoStamp
	FPS    float64
	Length time.Duration // 0 when the file does not say
	// Speechless says that every sound track of it is marked as one without
	// speech, so it misses no subtitle.
	Speechless bool
}

// LocalFile is a subtitle file beside a video that is not ours.
type LocalFile struct {
	Name  string
	Tag   language.Tag
	Flags language.Flags
}

// PutEmbedded stores what is inside inst. When it is another version of the video,
// what lies beside it has to be looked at again too, and with another size, or when
// inst is new, the sites that had nothing for its episodes may be asked at once.
func (s *Store) PutEmbedded(ctx context.Context, inst InstanceID, p VideoProbe) error {
	tracks, err := json.Marshal(p.Tracks)
	if err != nil {
		return errtext.Errorf("a video's tracks do not encode: %w", err)
	}
	return s.look(ctx, "store what is inside a video", inst, func(ctx context.Context, tx *sqlitestore.Tx) error {
		if err := exec(ctx, tx, `delete from waits where ?2 > 0 and not exists (select 1 from looks where video = ?1 and probed_size in (0, ?2))
			and (name, season, episode) in (select t.name, e.season, e.episode from entries e join titles t on t.id = e.title where e.video = ?1)`, inst, p.Stamp.Size); err != nil {
			return err
		}
		return exec(ctx, tx, `insert into looks (video, tracks, fps, length_ms, speechless, probed_size, probed_modified, probed_at, failed) values (?, ?, ?, ?, ?, ?, ?, ?, ?)
			on conflict (video) do update set folder_at = case when probed_at is null or probed_size = excluded.probed_size and probed_modified = excluded.probed_modified then folder_at end,
			tracks = excluded.tracks, fps = excluded.fps, length_ms = excluded.length_ms, speechless = excluded.speechless, probed_size = excluded.probed_size,
			probed_modified = excluded.probed_modified, probed_at = excluded.probed_at, failed = excluded.failed`,
			inst, string(tracks), p.FPS, p.Length.Milliseconds(), p.Speechless, p.Stamp.Size, p.Stamp.MtimeNs, s.now().UnixMilli(), p.Stamp == VideoStamp{})
	})
}

// Embedded answers what is stored of the inside of inst; false for nothing.
func (s *Store) Embedded(ctx context.Context, inst InstanceID) (p VideoProbe, found bool, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error {
		var rerr error
		p, found, rerr = sqlitestore.One(ctx, tx, func(rs *sql.Rows) (VideoProbe, error) {
			var p2 VideoProbe
			var tracks string
			var length int64
			if e := rs.Scan(&tracks, &p2.FPS, &length, &p2.Speechless, &p2.Stamp.Size, &p2.Stamp.MtimeNs); e != nil {
				return p2, e
			}
			p2.Length = time.Duration(length) * time.Millisecond
			e := json.Unmarshal([]byte(tracks), &p2.Tracks)
			return p2, e
		}, "select tracks, fps, length_ms, speechless, probed_size, probed_modified from looks where video = ? and probed_at is not null", inst)
		return rerr
	})
	return p, found, err
}

// PutExternal stores the subtitle files somebody else put beside inst, none
// included.
func (s *Store) PutExternal(ctx context.Context, inst InstanceID, files []LocalFile) error {
	seen := map[string]bool{}
	for _, f := range files {
		if f.Name == "" || seen[f.Name] {
			return errtext.Errorf("the external subtitles of instance %d list a file twice or with no name", inst)
		}
		seen[f.Name] = true
	}
	return s.look(ctx, "store what is beside a video", inst, func(ctx context.Context, tx *sqlitestore.Tx) error {
		if err := exec(ctx, tx, "insert into looks (video, folder_at) values (?, ?) on conflict (video) do update set folder_at = excluded.folder_at", inst, s.now().UnixMilli()); err != nil {
			return err
		}
		if err := exec(ctx, tx, "delete from beside where video = ?", inst); err != nil {
			return err
		}
		for _, f := range files {
			if err := exec(ctx, tx, "insert into beside (video, name, language, flags, size, modified) values (?, ?, ?, ?, 0, 0)", inst, f.Name, f.Tag.String(), flagBits(f.Flags)); err != nil {
				return err
			}
		}
		return nil
	})
}

// look runs put for inst, ends the locks that protect nothing any more and
// counts its titles.
func (s *Store) look(ctx context.Context, what string, inst InstanceID, put func(context.Context, *sqlitestore.Tx) error) error {
	return s.save(ctx, what, func(ctx context.Context, tx *sqlitestore.Tx) error {
		known, err := exists(ctx, tx, "select 1 from videos where id = ?", inst)
		if err != nil {
			return err
		}
		if !known {
			return errtext.Errorf("instance %d is unknown", inst)
		}
		if err := put(ctx, tx); err != nil {
			return err
		}
		return s.settle(ctx, tx, inst)
	})
}

// settle brings what is worked out from a video's subtitles up to date.
func (s *Store) settle(ctx context.Context, tx *sqlitestore.Tx, inst InstanceID) error {
	names, err := namesOf(ctx, tx, inst)
	if err != nil {
		return err
	}
	for _, name := range names {
		if err := s.endLocks(ctx, tx, name, inst); err != nil {
			return err
		}
		if _, err := tx.Changed(ctx, changedLibrary, name); err != nil {
			return err
		}
	}
	return s.countAll(ctx, tx, names...)
}

// namesOf are the public names of the titles that list inst.
func namesOf(ctx context.Context, tx *sqlitestore.Tx, inst InstanceID) ([]string, error) {
	return sqlitestore.All(ctx, tx, scanText, "select distinct t.name from entries e join titles t on t.id = e.title where e.video = ? and t.name is not null order by 1", inst)
}

// endLocks deletes the locks at inst's places in name that no copy of the
// episode has a subtitle for any more, once each has been looked at whole, with
// a line in the history. A lock no rule asks for sleeps.
func (s *Store) endLocks(ctx context.Context, tx *sqlitestore.Tx, name string, inst InstanceID) error {
	r := s.rules.Load()
	locks, err := locksOf(ctx, tx, name)
	if err != nil || r == nil || len(locks) == 0 {
		return err
	}
	all, err := seats(ctx, tx, name)
	if err != nil {
		return err
	}
	have, err := holding(ctx, tx, name, all, r.codecs)
	if err != nil {
		return err
	}
	for l := range locks {
		if r.idle(l, all, have, inst) {
			if err := s.endLock(ctx, tx, l); err != nil {
				return err
			}
		}
	}
	return nil
}

// idle reports whether l is at a place of inst where a rule asks for its pair
// and nothing serves it.
func (r *rules) idle(l lock, all []seat, have map[InstanceID][]held, inst InstanceID) bool {
	mine := false
	for i := range all {
		f := &all[i]
		if f.place != l.at {
			continue
		}
		wishes := r.wishes(f.asked, tagOf(f.original), tagsOf(f.spoken))
		w := slices.IndexFunc(wishes, func(w wish) bool { return w.pair() == l.pair })
		if w < 0 || !f.looked {
			return false
		}
		if _, serves := wishes[w].judge(r.policy, have[f.video]); serves {
			return false
		}
		mine = mine || f.video == inst
	}
	return mine
}

func (s *Store) endLock(ctx context.Context, tx *sqlitestore.Tx, l lock) error {
	if err := exec(ctx, tx, "delete from locks where name = ? and season = ? and episode = ? and target = ? and variant = ?",
		l.at.name, l.at.season, l.at.episode, l.tag.String(), int(l.variant)); err != nil {
		return err
	}
	id, _, err := sqlitestore.One(ctx, tx, scanInt, `insert into history (at, site, target, variant, state, facts) values (?, '', ?, ?, ?, '{}') returning id`,
		s.now().UnixMilli(), l.tag.String(), int(l.variant), stateLockEnded)
	if err != nil {
		return err
	}
	return exec(ctx, tx, "insert into history_episodes (name, season, episode, try) values (?, ?, ?, ?)", l.at.name, l.at.season, l.at.episode, id)
}

// The states of a line in the history.
const (
	stateRefused = iota + 2 // 1: asked, not answered yet
	stateDelivered
	stateLockEnded
	stateReplaced
	stateRetimed
)

// ErrNotLockable is SetLock's refusal: an unknown video, a pair no rule wants
// for it, or locking one nothing serves.
var ErrNotLockable = errtext.New("nothing to lock")

// SetLock sets or ends the pair's lock on every episode inst holds, all or none;
// it counts for every copy of them.
func (s *Store) SetLock(ctx context.Context, inst InstanceID, tag language.Tag, v language.Variant, locked bool) error {
	r := s.rules.Load()
	if r == nil {
		return errNoRules
	}
	return s.save(ctx, "set a lock", func(ctx context.Context, tx *sqlitestore.Tx) error {
		return s.setLock(ctx, tx, r, inst, pair{tag, v}, locked)
	})
}

func (s *Store) setLock(ctx context.Context, tx *sqlitestore.Tx, r *rules, inst InstanceID, p pair, locked bool) error {
	names, err := namesOf(ctx, tx, inst)
	if err != nil {
		return err
	}
	at, serves, err := lockables(ctx, tx, r, names, inst, p)
	if err != nil {
		return err
	}
	if len(at) == 0 || locked && !serves {
		return errtext.Errorf("%w: %s %d of instance %d", ErrNotLockable, errtext.Own(p.tag.String()), p.variant, inst)
	}
	for _, to := range at {
		if locked {
			err = s.lock(ctx, tx, to, p.tag, p.variant)
		} else {
			err = exec(ctx, tx, "delete from locks where name = ? and season = ? and episode = ? and target = ? and variant = ?", to.name, to.season, to.episode, p.tag.String(), int(p.variant))
		}
		if err != nil {
			return err
		}
	}
	for _, name := range names {
		if _, err := tx.Changed(ctx, changedLibrary, name); err != nil {
			return err
		}
	}
	return s.countAll(ctx, tx, names...)
}

func lockables(ctx context.Context, tx *sqlitestore.Tx, r *rules, names []string, inst InstanceID, p pair) (at []place, serves bool, err error) {
	for _, name := range names {
		places, ok, e := lockable(ctx, tx, r, name, inst, p)
		if e != nil {
			return nil, false, e
		}
		at, serves = append(at, places...), serves || ok
	}
	return at, serves, nil
}

// lock stops the search for one language of one episode or film.
func (s *Store) lock(ctx context.Context, tx *sqlitestore.Tx, p place, tag language.Tag, v language.Variant) error {
	return exec(ctx, tx, "insert into locks (name, season, episode, target, variant, since) values (?, ?, ?, ?, ?, ?) on conflict do nothing",
		p.name, p.season, p.episode, tag.String(), int(v), s.now().UnixMilli())
}

var errNoRules = errtext.New("no language rules are in force yet")

// lockable are inst's places in name where a rule wants p, and whether something
// of inst serves it.
func lockable(ctx context.Context, tx *sqlitestore.Tx, r *rules, name string, inst InstanceID, p pair) (at []place, serves bool, err error) {
	all, err := seats(ctx, tx, name)
	if err != nil {
		return nil, false, err
	}
	have, err := holding(ctx, tx, name, all, r.codecs)
	if err != nil {
		return nil, false, err
	}
	for i := range all {
		f := &all[i]
		if f.video != inst {
			continue
		}
		wishes := r.wishes(f.asked, tagOf(f.original), tagsOf(f.spoken))
		if w := slices.IndexFunc(wishes, func(w wish) bool { return w.pair() == p }); w >= 0 {
			_, ok := wishes[w].judge(r.policy, have[inst])
			at, serves = append(at, f.place), serves || ok
		}
	}
	return at, serves, nil
}

// NoteRefusal stores why the last search of inst for the pair took nothing.
func (s *Store) NoteRefusal(ctx context.Context, inst InstanceID, tag language.Tag, v language.Variant, refusal string) error {
	if refusal == "" {
		return errtext.New("the refusal to note is empty")
	}
	return s.save(ctx, "note a refusal", func(ctx context.Context, tx *sqlitestore.Tx) error {
		res, err := tx.ExecContext(ctx, `insert into refusals (video, target, variant, refusal) select id, ?, ?, ? from videos where id = ?
			on conflict (video, target, variant) do update set refusal = excluded.refusal where refusal <> excluded.refusal`, tag.String(), int(v), refusal, inst)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n == 0 {
			return err
		}
		names, err := namesOf(ctx, tx, inst)
		for _, name := range names {
			if err == nil {
				_, err = tx.Changed(ctx, changedLibrary, name)
			}
		}
		return err
	})
}

func instant(ms int64) time.Time { return time.UnixMilli(ms).UTC() }
