package store

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cplieger/bolttable/v2"
)

var (
	// ErrUnknownVideo is a path no source lists.
	ErrUnknownVideo = errors.New("no source lists this video")
	// ErrResting is a video whose title has no public number now, so nobody
	// can say what it is.
	ErrResting = errors.New("the title of this video has no number")
	// ErrClash is a video that sources call different episodes.
	ErrClash = errors.New("the sources do not agree what this video is")
	// ErrOtherEpisode is a save for an episode the video does not hold.
	ErrOtherEpisode = errors.New("the video does not hold this episode")
	// ErrBusy is a file for which another change has not ended.
	ErrBusy = errors.New("another change of this subtitle has not ended")
	// ErrNotOurs is a change of a subtitle that is not the one in the record.
	ErrNotOurs = errors.New("the subtitle is not the one subflux wrote")
	// ErrPlanGone is a plan that has ended already.
	ErrPlanGone = errors.New("this change has ended")
)

// Version tells one video from another under the same name.
type Version struct {
	Modified time.Time `json:"modified,omitzero"` // as the disk says
	// Number is a source and its own number of the file, such as "radarr/12".
	Number string `json:"number,omitempty"`
	Size   int64  `json:"size,omitempty"`
}

// Same reports the same version. The numbers of two sources say nothing about
// each other.
func (v Version) Same(o Version) bool {
	source, _, _ := strings.Cut(v.Number, "/")
	other, _, _ := strings.Cut(o.Number, "/")
	return v.Size == o.Size && v.Modified.Equal(o.Modified) && (source != other || v.Number == o.Number)
}

// Shift is how a subtitle was moved against its original.
type Shift struct {
	// Early are the times of the lines the shift pushed to the start or before
	// it, which the file no longer tells.
	Early  []time.Duration `json:"early,omitempty"`
	Offset time.Duration   `json:"offset,omitempty"`
	Rate   float64         `json:"rate,omitempty"` // of the video by that of the original; 0 is 1
}

// Subtitle is one that subflux wrote or that somebody handed to it.
type Subtitle struct {
	Saved time.Time `json:"saved"`
	// Modified is the time of its file when that was last read and found right.
	Modified time.Time `json:"modified,omitzero"`
	Version  Version   `json:"version"` // of the video it was timed to
	Speech
	Path    string `json:"path"`
	Video   string `json:"video"`
	Site    string `json:"site,omitempty"`
	Release string `json:"release,omitempty"`
	SHA256  string `json:"sha256"`
	// Original is the file as somebody made it, kept only where they timed one
	// of their own, for the way back.
	Original []byte `json:"original,omitempty"`
	Shift    Shift  `json:"shift,omitzero"`
	Size     int64  `json:"size"`
	Written  int    `json:"written"` // how often its file was written
	ByHand   bool   `json:"by_hand,omitempty"`
	Doubtful bool   `json:"doubtful,omitempty"` // saved without a check of its timing
	// Lost says that the file is not at Path and it is not certain where it is.
	Lost bool `json:"lost,omitempty"`
}

// Job is what a plan does.
type Job string

// The three jobs of a plan.
const (
	Save   Job = "save"
	Retime Job = "retime"
	Delete Job = "delete"
)

// Must is a file that must still have this content when it is touched.
type Must struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// Plan is a change of a subtitle's file, written down before the file is
// touched, so that the next start can finish it or take it back.
type Plan struct {
	At time.Time `json:"at"`
	Must
	Job   Job    `json:"job"`
	Video string `json:"video"`
	// Token is this plan's own, set by Begin: a later plan for the same file is
	// another one.
	Token string `json:"token"`
	// After is the record once it is done, nil for a delete.
	After *Subtitle `json:"after,omitempty"`
	// Text is what the file will hold. A download is paid for, so it lies here
	// until the file does.
	Text []byte `json:"text,omitempty"`
	// For are the episodes a save is meant for, by what they were when it was
	// chosen.
	For []Of `json:"for,omitempty"`
	// Removes are other files that go when it is done, each only as it was.
	Removes []Must `json:"removes,omitempty"`
	// Tell are the lines of the history, Failed those if it is not done.
	Tell   []Event `json:"tell,omitempty"`
	Failed []Event `json:"failed,omitempty"`
	// LockBy sets a lock in this name on every episode of For when it is done,
	// for the language and kind Lock: what was asked for, which the subtitle need
	// not be to the letter.
	LockBy string `json:"lock_by,omitempty"`
	Lock   Speech `json:"lock,omitzero"`
	// Inform are the names of those who have to be told when it is done.
	Inform []string `json:"inform,omitempty"`
}

var (
	subtitles = bolttable.Must(bolttable.DefineTable(kept, "subtitles", bolttable.StringKey{}, bolttable.JSON[Subtitle](),
		bolttable.TableOptions{ID: "subflux.subtitles"}))
	subtitlesByVideo = bolttable.Must(bolttable.DefineIndex(subtitles, "video", bolttable.IndexOptions{},
		func(_ string, s *Subtitle) ([]bolttable.Entry, error) {
			return []bolttable.Entry{{Key: []byte(s.Video)}}, nil
		}))
	subtitlesByFolder = bolttable.Must(bolttable.DefineIndex(subtitles, "folder", bolttable.IndexOptions{},
		func(path string, _ *Subtitle) ([]bolttable.Entry, error) {
			return []bolttable.Entry{{Key: []byte(filepath.Dir(path))}}, nil
		}))
	subtitlesLost = bolttable.Must(bolttable.DefineIndex(subtitles, "lost", bolttable.IndexOptions{},
		func(_ string, s *Subtitle) ([]bolttable.Entry, error) {
			if !s.Lost {
				return nil, nil
			}
			return []bolttable.Entry{{Key: []byte("lost")}}, nil
		}))
	plans = bolttable.Must(bolttable.DefineTable(kept, "plans", bolttable.StringKey{}, bolttable.JSON[Plan](),
		bolttable.TableOptions{ID: "subflux.plans"}))
)

// Holds reads which episodes the video at path holds. Two sources with one file
// and one opinion are one video.
func (s *Store) Holds(ctx context.Context, path string) ([]Of, error) {
	var out []Of
	err := s.db.View(ctx, func(r *bolttable.ReadTx) error {
		var err error
		out, err = holds(r, path)
		return err
	})
	return out, err
}

func holds(r *bolttable.ReadTx, path string) ([]Of, error) {
	var first []Of
	known, clash := false, false
	err := titlesByPath.Scan(r, bolttable.Exact([]byte(path)), func(h bolttable.IndexHit[string]) (bool, error) {
		t, found, err := titlesByPath.Row(r, h)
		if err != nil || !found {
			return err == nil, err
		}
		of := t.At(path)
		clash = clash || known && !slices.Equal(first, of)
		first, known = of, true
		return true, nil
	})
	switch {
	case err != nil:
		return nil, err
	case !known:
		return nil, ErrUnknownVideo
	case clash:
		return nil, ErrClash
	case len(first) == 0 || first[0].Title == "":
		return nil, ErrResting
	}
	return first, nil
}

// At are the episodes of t in the file at path, in order.
func (t *Title) At(path string) []Of {
	var out []Of
	for _, e := range t.Episodes {
		if e.File != "" && t.Files[e.File].Path == path {
			out = append(out, Of{Title: t.ID, Episode: e.Episode, TVDB: e.TVDB})
		}
	}
	slices.SortFunc(out, func(a, b Of) int { return bytes.Compare(a.key(), b.key()) })
	return out
}

// Begin writes p down. It refuses, and writes nothing, when another change of
// one of its files has not ended, when a save is for an episode the video does
// not hold now, and when a retime or delete is of a record that says otherwise.
func (s *Store) Begin(ctx context.Context, p *Plan) error {
	return s.db.Update(ctx, func(tx *bolttable.Tx) error {
		if err := p.free(tx.Read()); err != nil {
			return err
		}
		if err := p.allowed(tx.Read()); err != nil {
			return err
		}
		p.Token = rand.Text()
		return plans.Put(tx, p.Path, p)
	})
}

// free refuses while another plan touches one of p's files.
func (p *Plan) free(r *bolttable.ReadTx) error {
	busy := map[string]bool{}
	err := plans.Scan(r, bolttable.Range{}, func(k string, o *Plan) (bool, error) {
		busy[k] = true
		for _, m := range o.Removes {
			busy[m.Path] = true
		}
		return true, nil
	})
	if err != nil {
		return err
	}
	if busy[p.Path] || slices.ContainsFunc(p.Removes, func(m Must) bool { return busy[m.Path] }) {
		return ErrBusy
	}
	return nil
}

func (p *Plan) allowed(r *bolttable.ReadTx) error {
	if p.Job == Save {
		return heldNow(r, p)
	}
	old, found, err := subtitles.Get(r, p.Path)
	if err == nil && found && old.SHA256 != p.SHA256 {
		return ErrNotOurs
	}
	return err
}

// StillHeld reports whether the episodes p is for are still in its video, for
// the look just before the file is written.
func (s *Store) StillHeld(ctx context.Context, p *Plan) error {
	return s.db.View(ctx, func(r *bolttable.ReadTx) error { return heldNow(r, p) })
}

func heldNow(r *bolttable.ReadTx, p *Plan) error {
	now, err := holds(r, p.Video)
	if err != nil {
		return err
	}
	if len(p.For) == 0 { // nobody said what it is for
		return ErrOtherEpisode
	}
	for _, o := range p.For {
		if !slices.ContainsFunc(now, func(n Of) bool {
			return n.Place == o.Place && (n.TVDB == o.TVDB || n.TVDB == 0 || o.TVDB == 0)
		}) {
			return ErrOtherEpisode
		}
	}
	return nil
}

// Plans reads every plan that has not ended, without its text.
func (s *Store) Plans(ctx context.Context) ([]Plan, error) {
	list, err := all(ctx, s.db, plans)
	for i := range list {
		list[i].Text = nil
	}
	return list, err
}

// PlanFor reads one plan whole.
func (s *Store) PlanFor(ctx context.Context, path string) (Plan, error) {
	p, found, err := one(ctx, s.db, plans, path)
	if err == nil && !found {
		err = ErrPlanGone
	}
	return p, err
}

// End ends the plan done, as Begin wrote it or Plans and PlanFor read it, by
// success or not. All of it is one save: the record, those of the files that
// went, the locks and the lines of the history. What a title or an episode is
// called now counts, not what it was called when the plan was made.
func (s *Store) End(ctx context.Context, plan *Plan, done bool) error {
	return s.db.Update(ctx, func(tx *bolttable.Tx) error {
		p, found, err := plans.Get(tx.Read(), plan.Path)
		if err != nil {
			return err
		}
		if !found || p.Token != plan.Token {
			return ErrPlanGone
		}
		if _, err := plans.Delete(tx, p.Path); err != nil {
			return err
		}
		if !done {
			return tellAll(tx, p.Failed)
		}
		return errors.Join(p.settle(tx), p.inform(tx), tellAll(tx, p.Tell))
	})
}

func (p *Plan) inform(tx *bolttable.Tx) error {
	for _, who := range p.Inform {
		n := News{Who: who, Video: p.Video, Since: time.Now().UTC()}
		if err := news.Put(tx, n.key(), &n); err != nil {
			return err
		}
	}
	return nil
}

func (p *Plan) settle(tx *bolttable.Tx) error {
	gone := p.Removes
	if p.Job == Delete {
		gone = append(gone, p.Must)
	}
	for _, m := range gone {
		if _, err := subtitles.Delete(tx, m.Path); err != nil {
			return err
		}
	}
	if p.After != nil {
		old, _, err := subtitles.Get(tx.Read(), p.Path)
		if err != nil {
			return err
		}
		after := *p.After
		after.Written = old.Written + 1
		if err := subtitles.Put(tx, p.Path, &after); err != nil {
			return err
		}
	}
	if p.LockBy == "" || p.After == nil {
		return nil
	}
	for _, o := range p.For {
		l := Lock{At: p.At, Of: o, Speech: p.Lock, By: p.LockBy}
		if err := locks.Put(tx, l.key(), &l); err != nil {
			return err
		}
	}
	return nil
}

func tellAll(tx *bolttable.Tx, list []Event) error {
	for i := range list {
		if err := tell(tx, &list[i]); err != nil {
			return err
		}
	}
	return nil
}

// SubtitlesOf reads our records of a video, by path.
func (s *Store) SubtitlesOf(ctx context.Context, video string) ([]Subtitle, error) {
	return s.subtitlesBy(ctx, subtitlesByVideo, video)
}

// SubtitlesIn reads our records of the files in a folder, by path.
func (s *Store) SubtitlesIn(ctx context.Context, folder string) ([]Subtitle, error) {
	return s.subtitlesBy(ctx, subtitlesByFolder, folder)
}

// SubtitleFolders are all folders with a file of ours, by the records.
func (s *Store) SubtitleFolders(ctx context.Context) ([]string, error) {
	seen := map[string]bool{}
	err := s.db.View(ctx, func(r *bolttable.ReadTx) error {
		return subtitles.Scan(r, bolttable.Range{}, func(path string, _ *Subtitle) (bool, error) {
			seen[filepath.Dir(path)] = true
			return true, nil
		})
	})
	return slices.Sorted(maps.Keys(seen)), err
}

// LostSubtitles reads the records whose files are lost, by path.
func (s *Store) LostSubtitles(ctx context.Context) ([]Subtitle, error) {
	return s.subtitlesBy(ctx, subtitlesLost, "lost")
}

func (s *Store) subtitlesBy(ctx context.Context, index *bolttable.Index[string, Subtitle], key string) ([]Subtitle, error) {
	var out []Subtitle
	err := s.db.View(ctx, func(r *bolttable.ReadTx) error {
		return index.Scan(r, bolttable.Exact([]byte(key)), func(h bolttable.IndexHit[string]) (bool, error) {
			sub, found, err := index.Row(r, h)
			if err == nil && found {
				out = append(out, sub)
			}
			return err == nil, err
		})
	})
	return out, err
}

// Followed says where the file of a record was found: under another name, or
// not for certain anywhere when To is empty. Then the record stays, marked.
type Followed struct {
	Modified time.Time // of the file, which was read and is the one
	From     Must
	To       string
	Video    string
	Lost     bool // the record was marked, and must still be
}

// Follow brings records to the new names of their files, or to the same ones
// with what changed around them, all or none, so two files can have changed
// names. It refuses with ErrNotOurs when a record changed since the look or a
// new name has one that stays, and with ErrBusy while a plan is open for a name.
func (s *Store) Follow(ctx context.Context, list ...Followed) error {
	return s.db.Update(ctx, func(tx *bolttable.Tx) error {
		subs, err := followed(tx.Read(), list)
		if err != nil {
			return err
		}
		for i := range list { // all leave before one arrives
			if _, err := subtitles.Delete(tx, list[i].From.Path); err != nil {
				return err
			}
		}
		return putAll(tx, subtitles, subs, func(sub *Subtitle) string { return sub.Path })
	})
}

// followed are the records of list as they will be.
func followed(r *bolttable.ReadTx, list []Followed) ([]Subtitle, error) {
	leaves := map[string]bool{}
	for i := range list {
		leaves[list[i].From.Path] = list[i].To != ""
	}
	subs := make([]Subtitle, len(list))
	for i, f := range list {
		sub, err := f.record(r, leaves)
		if err != nil {
			return nil, err
		}
		if f.To == "" {
			sub.Lost = true
		} else {
			sub.Path, sub.Video, sub.Modified, sub.Lost = f.To, f.Video, f.Modified, false
		}
		subs[i] = sub
	}
	return subs, nil
}

// Forget drops the record of a file that is gone or that somebody changed, with
// the line what in the history. It refuses like Follow.
func (s *Store) Forget(ctx context.Context, m Must, what string) error {
	return s.db.Update(ctx, func(tx *bolttable.Tx) error {
		sub, err := (&Followed{From: m}).record(tx.Read(), nil)
		if err != nil {
			return err
		}
		if _, err = subtitles.Delete(tx, sub.Path); err != nil {
			return err
		}
		of, err := holds(tx.Read(), sub.Video)
		switch {
		case errors.Is(err, ErrUnknownVideo), errors.Is(err, ErrResting), errors.Is(err, ErrClash):
			return nil // nobody can say whose history it is
		case err != nil:
			return err
		}
		return tell(tx, &Event{At: time.Now().UTC(), Speech: sub.Speech, What: what, Path: sub.Path, Site: sub.Site, Release: sub.Release, Of: of})
	})
}

// record is the record that may move, to a name whose own record leaves too or
// that has none.
func (f *Followed) record(r *bolttable.ReadTx, leaves map[string]bool) (Subtitle, error) {
	sub, found, err := subtitles.Get(r, f.From.Path)
	if err != nil {
		return sub, err
	}
	if !found || sub.SHA256 != f.From.SHA256 || f.Lost && !sub.Lost {
		return sub, ErrNotOurs
	}
	move := Plan{Must: f.From}
	if f.To != "" && f.To != f.From.Path {
		move.Removes = []Must{{Path: f.To}}
		if _, taken, err := subtitles.Get(r, f.To); err != nil {
			return sub, err
		} else if taken && !leaves[f.To] {
			return sub, ErrNotOurs
		}
	}
	return sub, move.free(r)
}

// Remap moves everything named by a path below from to the same place below
// to, after a person changed how a source's paths are read. It is refused with
// [ErrBusy] until every change has ended.
func (s *Store) Remap(ctx context.Context, source, from, to string) error {
	from, to = strings.TrimSuffix(from, "/")+"/", strings.TrimSuffix(to, "/")+"/"
	return s.db.Update(ctx, func(tx *bolttable.Tx) error {
		if err := plans.Scan(tx.Read(), bolttable.Range{}, func(string, *Plan) (bool, error) { return false, ErrBusy }); err != nil {
			return err
		}
		err := rekey(tx, subtitles, func(v *Subtitle) (string, bool) {
			var moved bool
			v.Path, moved = below(v.Path, from, to)
			v.Video, _ = below(v.Video, from, to)
			return v.Path, moved
		})
		if err != nil {
			return err
		}
		return rekey(tx, homes, func(h *Home) (string, bool) {
			var moved bool
			h.Folder, moved = below(h.Folder, from, to)
			return h.key(), moved && h.Source == source
		})
	})
}

func below(path, from, to string) (string, bool) {
	rest, ok := strings.CutPrefix(path, from)
	if !ok {
		return path, false
	}
	return to + rest, true
}

// rekey stores the records that change says move under their new key. One whose
// new key belongs to a record that stays there stays too.
func rekey[V any](tx *bolttable.Tx, t *bolttable.Table[string, V], change func(*V) (key string, moves bool)) error {
	records := map[string]V{}
	err := t.Scan(tx.Read(), bolttable.Range{}, func(k string, v *V) (bool, error) {
		records[k] = *v
		return true, nil
	})
	if err != nil {
		return err
	}
	leave := arrivals(records, func(v V) (string, bool) { return change(&v) })
	for _, k := range leave {
		if _, err := t.Delete(tx, k); err != nil {
			return err
		}
	}
	for _, k := range leave {
		v := records[k]
		n, _ := change(&v)
		if err := t.Put(tx, n, &v); err != nil {
			return err
		}
	}
	return nil
}
