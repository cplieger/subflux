package statedb

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"time"

	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// Scope is what a read of a source covers: Titles those alone, else every
// title of Kinds. A read stores nothing any more once the source has another
// number than Number, 0 for a read that belongs to none.
type Scope struct {
	Titles []mediasource.NativeRef
	Kinds  []media.Kind
	Number int64
	// NotBefore is from when on the files it brings are searched, zero for at once.
	NotBefore time.Time
}

// notBefore is NotBefore as queue holds it.
func (s *Scope) notBefore() int64 {
	if s.NotBefore.IsZero() {
		return 0
	}
	return s.NotBefore.UnixMilli()
}

// Read is one read of a source. It holds in memory what the source has listed,
// so a title it leaves out is known at its end; a kill begins it again.
type Read struct {
	s     *Store
	seen  map[mediasource.NativeRef]bool
	src   media.SourceID
	scope Scope
	// began names its round, 0 for a read of single titles, which has none, and lined are
	// the files it has put in line already.
	began int64
	lined []string
}

// BeginRead begins a read of src. Another one of src may run beside it: what
// either is told, both have seen.
func (s *Store) BeginRead(src media.SourceID, scope Scope) *Read {
	r := &Read{s: s, src: src, scope: scope, seen: map[mediasource.NativeRef]bool{}}
	if scope.Titles == nil {
		r.began = s.now().UnixMilli()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads[r] = true
	return r
}

// Report stores one title the source lists. The files of a read of single
// titles, which is how a new download is heard of, go to the head of the line.
func (r *Read) Report(ctx context.Context, root *mediasource.Root, items []mediasource.Item) (changed bool, err error) {
	cause := WorkCause(0)
	if r.scope.Titles != nil {
		cause = Import
	}
	if changed, err = r.s.report(ctx, r.src, r.scope.Number, root, items, cause, r); err != nil {
		return false, err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for other := range r.s.reads {
		if other.src == r.src {
			other.seen[root.Native] = true
		}
	}
	return changed, nil
}

// Unseen are the stored titles of kinds the read has not heard of yet.
func (r *Read) Unseen(ctx context.Context, kinds []media.Kind) (out []mediasource.NativeRef, err error) {
	err = r.s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error {
		var all []stored
		all, err = r.missed(ctx, tx, kinds)
		for _, t := range all {
			out = append(out, t.ref)
		}
		return err
	})
	return out, err
}

type stored struct {
	ref mediasource.NativeRef
	id  int64
}

func (r *Read) missed(ctx context.Context, tx *sqlitestore.Tx, kinds []media.Kind) ([]stored, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	var out []stored
	for _, k := range kinds {
		err := sqlitestore.Each(ctx, tx, func(rs *sql.Rows) error {
			t := stored{ref: mediasource.NativeRef{Kind: k}}
			if err := rs.Scan(&t.id, &t.ref.ID); err != nil {
				return err
			}
			if !r.seen[t.ref] && (r.scope.Titles == nil || slices.Contains(r.scope.Titles, t.ref)) {
				out = append(out, t)
			}
			return nil
		}, "select id, native from titles where source = ? and kind = ?", string(r.src), int(k))
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// End is how a read ended.
type End struct {
	// Unread are titles the source has and could not tell of; they stay.
	Unread []mediasource.NativeRef
	// Unfinished are kinds whose list broke off; none of their titles go.
	Unfinished []media.Kind
	// Cursor is where the next read of changes begins, nil to leave it.
	Cursor *Cursor
	// Whole says that every title of the scope was listed, so the others are gone.
	Whole bool
	// Shrunk accepts a list that has lost most of its titles.
	Shrunk bool
	// Asked says that a person wanted it, so what waits for an hour is searched now.
	Asked bool
}

// Cursor is a source's place in its own changes, read from the install Proof
// names, for Kinds. A zero Position asks for a whole read.
type Cursor struct {
	Proof    string
	Kinds    []media.Kind
	Position mediasource.Cursor
}

// ShrunkError is a source that suddenly lists less than half of what it did, as one
// does whose own database is new. Nothing was removed.
type ShrunkError struct{ Before, Gone int }

func (e *ShrunkError) Error() string {
	return errtext.Errorf("the media source no longer lists %d of its %d titles", e.Gone, e.Before).Error()
}

// fewTitles is how many titles may go at once without a question.
const fewTitles = 10

// End closes the read. After a whole one the titles it has not heard of go, with
// what is known of their files; what people made for them stays. After one of
// every title the source's files wait to be searched.
func (r *Read) End(ctx context.Context, end End) error {
	r.s.mu.Lock()
	delete(r.s.reads, r)
	r.s.mu.Unlock()
	kinds := r.scope.Kinds
	if kinds == nil {
		kinds = []media.Kind{media.Episode, media.Movie}
	}
	kinds = slices.DeleteFunc(slices.Clone(kinds), func(k media.Kind) bool { return slices.Contains(end.Unfinished, k) })
	err := r.s.saveOf(ctx, r.src, r.scope.Number, "end a read", func(ctx context.Context, tx *sqlitestore.Tx) error {
		if end.Whole {
			if err := r.finish(ctx, tx, kinds, &end); err != nil {
				return err
			}
		}
		return r.point(ctx, tx, end.Cursor)
	})
	if err == nil && end.Whole {
		r.s.wake()
	}
	return err
}

// finish drops what a whole read did not find.
func (r *Read) finish(ctx context.Context, tx *sqlitestore.Tx, kinds []media.Kind, end *End) error {
	if err := r.drop(ctx, tx, kinds, end); err != nil {
		return err
	}
	if err := r.line(ctx, tx, kinds); err != nil {
		return err
	}
	if end.Asked && r.scope.Titles == nil {
		if err := exec(ctx, tx, moveWaiting+" and exists (select 1 from entries e join titles t on t.id = e.title where e.video = queue.video and t.source = ?4)", 0, int(Import), r.s.now().UnixMilli(), string(r.src)); err != nil {
			return err
		}
	}
	if r.scope.Titles != nil || len(end.Unfinished) > 0 {
		return nil
	}
	return exec(ctx, tx, "update sources set read_whole = ? where id = ?", r.s.now().UnixMilli(), string(r.src))
}

// line puts every file of kinds a read of all titles covers into the queue.
func (r *Read) line(ctx context.Context, tx *sqlitestore.Tx, kinds []media.Kind) error {
	if r.scope.Titles != nil {
		return nil
	}
	round, open, err := roundOf(ctx, tx, r)
	if err != nil || !open {
		return err
	}
	lined, err := json.Marshal(r.lined)
	if err != nil {
		return errtext.Errorf("a list of files does not encode: %w", err)
	}
	for _, k := range kinds {
		if err := exec(ctx, tx, `insert into queue (video, cause, place, round) select distinct e.video, ?, ?, ?
			from titles t join entries e on e.title = t.id where t.source = ? and t.kind = ? and e.video is not null and e.video not in (select id from videos where path in (select value from json_each(?)))
			on conflict (video) do nothing`, int(Scan), r.s.now().UnixMilli(), round, string(r.src), int(k), orEmpty(lined)); err != nil {
			return err
		}
	}
	return nil
}

func (r *Read) drop(ctx context.Context, tx *sqlitestore.Tx, kinds []media.Kind, end *End) error {
	gone, err := r.missed(ctx, tx, kinds)
	if err != nil {
		return err
	}
	gone = slices.DeleteFunc(gone, func(t stored) bool { return slices.Contains(end.Unread, t.ref) })
	if r.scope.Titles == nil && !end.Shrunk && len(gone) > fewTitles {
		if err := r.believable(ctx, tx, kinds, len(gone)); err != nil {
			return err
		}
	}
	for _, t := range gone {
		name, err := dropTitle(ctx, tx, t.id)
		if err != nil {
			return err
		}
		if _, err := r.s.count(ctx, tx, name); err != nil {
			return err
		}
	}
	return nil
}

// believable refuses a list that has suddenly lost most of its titles.
func (r *Read) believable(ctx context.Context, tx *sqlitestore.Tx, kinds []media.Kind, gone int) error {
	before := 0
	for _, k := range kinds {
		n, _, err := sqlitestore.One(ctx, tx, scanInt, "select count(*) from titles where source = ? and kind = ?", string(r.src), int(k))
		if err != nil {
			return err
		}
		before += int(n)
	}
	if 2*gone > before {
		return &ShrunkError{Before: before, Gone: gone}
	}
	return nil
}

// dropTitle deletes the title id with what is known of its files and answers the
// public name it had.
func dropTitle(ctx context.Context, tx *sqlitestore.Tx, id int64) (string, error) {
	videos, verr := sqlitestore.All(ctx, tx, scanInt, "select distinct video from entries where title = ? and video is not null", id)
	if verr != nil {
		return "", verr
	}
	name, _, derr := sqlitestore.One(ctx, tx, scanText, "delete from titles where id = ? returning coalesce(name_last, '')", id)
	if derr != nil {
		return "", derr
	}
	for _, v := range videos {
		if err := exec(ctx, tx, "delete from videos where id = ? and not exists (select 1 from entries where video = videos.id)", v); err != nil {
			return "", err
		}
	}
	_, err := tx.Changed(ctx, changedLibrary, name)
	return name, err
}

// point stores c.
func (r *Read) point(ctx context.Context, tx *sqlitestore.Tx, c *Cursor) error {
	if c == nil {
		return nil
	}
	position, err := c.Position.MarshalBinary()
	if err != nil {
		return err
	}
	var kinds int
	for _, k := range c.Kinds {
		kinds |= 1 << k
	}
	return exec(ctx, tx, "update sources set cursor = nullif(?, x''), cursor_kinds = ?, proof = nullif(?, '') where id = ?", position, kinds, c.Proof, string(r.src))
}
