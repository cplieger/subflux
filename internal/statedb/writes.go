package statedb

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"slices"
	"time"

	"github.com/cplieger/go/sqlitestore"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/timing"
)

// FileRecord is one subtitle of ours beside a video, at the Generation its last
// write gave it. Provenance is nil for a file a person had there before.
type FileRecord struct {
	Timing     timing.Timing
	Provenance *Provenance
	Name       string
	Tag        language.Tag
	Identity   Identity
	Ordinal    int
	Inst       InstanceID
	Generation uint64
	Flags      language.Flags
	Locked     bool
	// By is what the save that made it had seen, when a client can send that one
	// again.
	By Seen
	// VideoSize is the size of the video it was made for, 0 when nobody could read
	// that one.
	VideoSize int64
	// Rejudged is when it was judged anew for a video that had taken the place of
	// that one, zero for never.
	Rejudged time.Time
	// Account is that of the person who sets its time, 0 for none. It goes into the
	// history alone, so a record that is read has none.
	Account int64
}

// Identity is a file's size, time and content hash as written.
type Identity struct {
	Size, MtimeNs int64
	SHA256        [32]byte
}

// Op is what an unfinished write does.
type Op uint8

// The operations.
const (
	Deliver Op = iota + 1
	Retime
	Delete
)

// Intent is one unfinished write: what it does, the file it names and the hash
// its outcome is judged by.
type Intent struct {
	Folder string // where the file is written, though the video may have moved since
	Name   string
	Inst   InstanceID
	SHA256 [32]byte
	Op     Op
}

// Removal names a file a delivery takes the place of, with the bytes it must
// still hold to be removed.
type Removal struct {
	Name   string
	SHA256 [32]byte
}

// PendingDeliver is what a delivery stores before it touches the disk: the
// record, the text before our timing, its tries, the delivered one first, and the
// files it takes the place of.
type PendingDeliver struct {
	Baseline timing.Cues
	Attempts []Download
	Removes  []Removal
	Record   FileRecord
}

// The refusals of a write.
var (
	// ErrVideoMoved: the video is no longer where the caller read its folder.
	ErrVideoMoved = errtext.New("the instance's video moved since its directory was read")
	// ErrKeyHeld: nobody knows which title the video is, since its number is lost
	// or another title has it too.
	ErrKeyHeld = errtext.New("the instance's key is held")
	// ErrRootPreserved: the source shows an episode of the video otherwise than when
	// it was placed, and the order of its series cannot be read now.
	ErrRootPreserved = errtext.New("the instance's episode waits for the order of its series")

	errNoBaseline = errtext.New("the baseline holds no parsed cues")
)

// recordFacts is what no query asks of a record, as JSON.
type recordFacts struct {
	Form    int
	Origin  *origin `json:",omitempty"`
	Ordinal int     `json:",omitempty"`
	Locked  bool    `json:",omitempty"`
	By      Seen    `json:",omitzero"`
	// Rejudged is a time.Time in milliseconds, 0 for the zero one.
	Rejudged int64 `json:",omitempty"`
}

// planned is a record as an unfinished write holds it.
type planned struct {
	Facts    recordFacts
	Timing   []byte
	Tag      string
	Flags    uint8
	Identity Identity
	// VideoSize is FileRecord's.
	VideoSize int64 `json:",omitempty"`
	// Account is FileRecord's.
	Account int64 `json:",omitempty"`
}

func planOf(rec *FileRecord) (*planned, error) {
	if err := timing.Validate(rec.Timing); err != nil {
		return nil, errtext.Errorf("the subtitle record of instance %d is refused: %w", rec.Inst, err)
	}
	p := &planned{
		Facts:  recordFacts{Form: form, Ordinal: rec.Ordinal, Locked: rec.Locked, By: rec.By},
		Timing: timing.AppendTiming(nil, rec.Timing), Tag: rec.Tag.String(), Flags: flagBits(rec.Flags), Identity: rec.Identity, VideoSize: rec.VideoSize, Account: rec.Account,
	}
	if rec.Provenance != nil {
		p.Facts.Origin = new(originOf(rec.Provenance))
	}
	if !rec.Rejudged.IsZero() {
		p.Facts.Rejudged = rec.Rejudged.UnixMilli()
	}
	return p, nil
}

func (p *planned) record(inst InstanceID, name string, generation uint64) (FileRecord, error) {
	t, err := timing.DecodeTiming(p.Timing)
	if err != nil {
		return FileRecord{}, corrupt("the timing of a subtitle", err)
	}
	r := FileRecord{
		Timing: t, Name: name, Tag: tagOf(p.Tag), Identity: p.Identity, Ordinal: p.Facts.Ordinal, Inst: inst,
		Generation: generation, Flags: flagsOf(p.Flags), Locked: p.Facts.Locked, By: p.Facts.By, VideoSize: p.VideoSize,
	}
	if p.Facts.Origin != nil {
		r.Provenance = new(p.Facts.Origin.provenance())
	}
	if p.Facts.Rejudged != 0 {
		r.Rejudged = instant(p.Facts.Rejudged)
	}
	return r, nil
}

// plannedTry is a Download as an unfinished write holds it. Whom it is for stands
// in plan_episodes, which moves when an episode is numbered anew.
type plannedTry struct {
	Origin    origin
	At        time.Time
	Target    language.Tag
	Refusal   string `json:",omitempty"`
	Candidate [32]byte
	Run       RunID
	Attempt   int
	Instance  InstanceID      `json:",omitzero"`
	VideoSize int64           `json:",omitempty"`
	Account   int64           `json:",omitempty"`
	Round     int64           `json:",omitempty"`
	Again     json.RawMessage `json:",omitempty"`
	Variant   uint8
	Delivered bool `json:",omitempty"`
}

func plannedTries(ds []Download) []plannedTry {
	out := make([]plannedTry, len(ds))
	for i := range ds {
		d := &ds[i]
		out[i] = plannedTry{
			Origin: originOf(&d.Provenance), At: d.At, Target: d.Target, Refusal: d.Refusal, Candidate: d.Candidate, Run: d.Run,
			Attempt: d.Attempt, Instance: d.Inst, VideoSize: d.VideoSize, Account: d.Account, Round: d.Round, Again: d.Again, Variant: uint8(d.Variant), Delivered: d.Delivered,
		}
	}
	return out
}

func (t *plannedTry) download(items []media.Key) Download {
	return Download{
		Provenance: t.Origin.provenance(), At: t.At, Target: t.Target, Refusal: t.Refusal, Candidate: t.Candidate, Run: t.Run,
		Attempt: t.Attempt, Inst: t.Instance, VideoSize: t.VideoSize, Account: t.Account, Round: t.Round, Again: t.Again, Variant: language.Variant(t.Variant), Delivered: t.Delivered, Items: items,
	}
}

// plan is an unfinished write as stored.
type plan struct {
	id           int64
	folder, name string
	video        string
	op           Op
	sum          []byte
	record       *planned
	tries        []Download
	removes      []Removal
	original     []byte
	moved        bool
}

// BeginDeliver stores d before its file is written beside the video at video:
// nothing live changes until EndDeliver. The try to be delivered names episodes
// the video holds now, whose title is known and whose order can be read.
func (s *Store) BeginDeliver(ctx context.Context, video string, d PendingDeliver) error {
	if d.Baseline.Format() == 0 {
		return errNoBaseline
	}
	if len(d.Attempts) == 0 || len(d.Attempts[0].Items) == 0 {
		return errtext.New("a delivery stages at least its delivered attempt, for an item")
	}
	rec, err := planOf(&d.Record)
	if err != nil {
		return err
	}
	inst := d.Record.Inst
	p := &plan{name: d.Record.Name, video: video, op: Deliver, sum: d.Record.Identity.SHA256[:], record: rec, tries: d.Attempts, removes: d.Removes, original: timing.AppendCues(nil, d.Baseline)}
	return s.begin(ctx, inst, p, func(ctx context.Context, tx *sqlitestore.Tx) error {
		if err := placed(ctx, tx, inst); err != nil {
			return err
		}
		if err := barred(ctx, tx, &d.Attempts[0]); err != nil {
			return err
		}
		return holds(ctx, tx, inst, d.Attempts)
	})
}

// holds refuses tries that are not for inst, or for an episode it does not hold.
func holds(ctx context.Context, tx *sqlitestore.Tx, inst InstanceID, tries []Download) error {
	for i := range tries {
		if tries[i].Inst != inst {
			return errtext.Errorf("attempt %d is for instance %d, not %d", i, tries[i].Inst, inst)
		}
	}
	for _, k := range tries[0].Items {
		at := placeOf(k)
		held, err := exists(ctx, tx, "select 1 from entries e join titles t on t.id = e.title where e.video = ? and t.name = ? and e.season = ? and e.episode = ?", inst, at.name, at.season, at.episode)
		if err != nil {
			return err
		}
		if !held {
			return errtext.Errorf("the delivered attempt names %s, which instance %d does not hold", errtext.Own(k.String()), inst)
		}
	}
	return nil
}

// placed refuses inst while nobody knows for sure which episode it is.
func placed(ctx context.Context, tx *sqlitestore.Tx, inst InstanceID) error {
	unread, err := exists(ctx, tx, "select 1 from entries where video = ? and waits = 1", inst)
	if err != nil {
		return err
	}
	if unread {
		return errtext.Errorf("instance %d: %w", inst, ErrRootPreserved)
	}
	sure, err := sure(ctx, tx, inst)
	if err == nil && !sure {
		err = errtext.Errorf("instance %d: %w", inst, ErrKeyHeld)
	}
	return err
}

// sure reports whether the sources leave no doubt which episodes or film inst is:
// one that nobody doubts to be the same install has told so, and none says otherwise.
func sure(ctx context.Context, tx *sqlitestore.Tx, inst InstanceID) (bool, error) {
	known, err := exists(ctx, tx, `select 1 from entries e join titles t on t.id = e.title join sources s on s.id = t.source
		where e.video = ? and t.other_install = 0 and s.pending = 0 and t.name is not null and (e.season >= 0 or t.kind = 2)`, inst)
	if err != nil || !known {
		return false, err
	}
	clash, err := clashes(ctx, tx, inst)
	return !clash, err
}

// clashes reports whether what the sources say of inst cannot all be true: two
// titles of one source with one number, two episodes of one title at one place, or
// two sources that call the file different episodes.
func clashes(ctx context.Context, tx *sqlitestore.Tx, inst InstanceID) (bool, error) {
	return exists(ctx, tx, "select 1 from entries e join titles t on t.id = e.title where e.video = ? and ("+clashing+" or ("+doubled+") or ("+disagreeing+"))", inst)
}

// BeginRetime stores rec, the record of a file of ours under another timing, or
// with adopt of a person's own file, whose text before it adopt is.
func (s *Store) BeginRetime(ctx context.Context, video string, rec FileRecord, adopt *timing.Cues) error {
	if adopt != nil && adopt.Format() == 0 {
		return errNoBaseline
	}
	pl, err := planOf(&rec)
	if err != nil {
		return err
	}
	p := &plan{name: rec.Name, video: video, op: Retime, sum: rec.Identity.SHA256[:], record: pl}
	if adopt != nil {
		p.original = timing.AppendCues(nil, *adopt)
	}
	return s.begin(ctx, rec.Inst, p, func(ctx context.Context, tx *sqlitestore.Tx) error {
		ours, err := exists(ctx, tx, "select 1 from subtitles where folder = ? and name = ? and video = ?", filepath.Dir(video), rec.Name, video)
		switch {
		case err != nil:
			return err
		case ours && adopt != nil:
			return errtext.Errorf("the subtitle of instance %d is managed; adopting it is refused", rec.Inst)
		case !ours && adopt == nil:
			return errtext.Errorf("the subtitle of instance %d has no record to retime", rec.Inst)
		}
		return nil
	})
}

// BeginDelete stores that name beside the video at video goes, which must hold
// removed when it does.
func (s *Store) BeginDelete(ctx context.Context, video string, inst InstanceID, name string, removed [32]byte) error {
	return s.begin(ctx, inst, &plan{name: name, video: video, op: Delete, sum: removed[:]}, nil)
}

func (s *Store) begin(ctx context.Context, inst InstanceID, p *plan, check func(context.Context, *sqlitestore.Tx) error) error {
	if p.name == "" {
		return errtext.New("a write names no file")
	}
	return s.save(ctx, "begin a write", func(ctx context.Context, tx *sqlitestore.Tx) error {
		if err := stands(ctx, tx, inst, p.video); err != nil {
			return err
		}
		if check != nil {
			if err := check(ctx, tx); err != nil {
				return err
			}
		}
		return s.putPlan(ctx, tx, inst, p)
	})
}

func (s *Store) putPlan(ctx context.Context, tx *sqlitestore.Tx, inst InstanceID, p *plan) error {
	record, tries, removes, err := p.encode()
	if err != nil {
		return err
	}
	pending, err := exists(ctx, tx, "select 1 from plans where video = ? and name = ?", p.video, p.name)
	if err != nil {
		return err
	}
	if pending {
		return errtext.Errorf("the subtitle of instance %d already has a pending write", inst)
	}
	id, _, err := sqlitestore.One(ctx, tx, scanInt, `insert into plans (folder, name, video, instance, act, sum, record, tries, removes, original, made_at)
		values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) returning id`,
		filepath.Dir(p.video), p.name, p.video, inst, int(p.op), p.sum, record, orEmpty(tries), orEmpty(removes), p.original, s.now().UnixMilli())
	if err != nil || len(p.tries) == 0 {
		return err
	}
	for _, k := range p.tries[0].Items {
		at := placeOf(k)
		if err := exec(ctx, tx, "insert into plan_episodes (plan, name, season, episode) values (?, ?, ?, ?) on conflict do nothing", id, at.name, at.season, at.episode); err != nil {
			return err
		}
	}
	return nil
}

func (p *plan) encode() (record sql.Null[string], tries, removes []byte, err error) {
	if p.record != nil {
		b, e := json.Marshal(p.record)
		if e != nil {
			return record, nil, nil, errtext.Errorf("a record does not encode: %w", e)
		}
		record = sql.Null[string]{V: string(b), Valid: true}
	}
	if tries, err = json.Marshal(plannedTries(p.tries)); err == nil {
		removes, err = json.Marshal(p.removes)
	}
	if err != nil {
		return record, nil, nil, errtext.Errorf("a write's tries do not encode: %w", err)
	}
	return record, tries, removes, nil
}

// orEmpty is b as JSON, an empty list for none.
func orEmpty(b []byte) string {
	if string(b) == "null" {
		return "[]"
	}
	return string(b)
}

// stands refuses an unknown inst, or one whose video is not at video.
func stands(ctx context.Context, tx *sqlitestore.Tx, inst InstanceID, video string) error {
	path, known, err := sqlitestore.One(ctx, tx, scanText, "select path from videos where id = ?", inst)
	switch {
	case err != nil:
		return err
	case !known:
		return errtext.Errorf("a write names instance %d, which is unknown", inst)
	case path != video:
		return errtext.Errorf("a write is refused for instance %d: %w", inst, ErrVideoMoved)
	}
	return nil
}

// EndDeliver ends name's unfinished delivery in one save. Landed beside its video, it writes the
// record, the text before our timing, a lock on each episode of the delivered try
// when the record is locked, and every try, and lets go of the files it took the
// place of. Not landed, it records the tries as not delivered. With none
// unfinished it does nothing, so a start may repeat it.
func (s *Store) EndDeliver(ctx context.Context, inst InstanceID, name string, landed bool) error {
	return s.end(ctx, Deliver, inst, name, landed)
}

// EndRetime ends name's unfinished retime. Landed, a person's own file becomes
// ours, locked wherever it serves.
func (s *Store) EndRetime(ctx context.Context, inst InstanceID, name string, landed bool) error {
	return s.end(ctx, Retime, inst, name, landed)
}

// EndDelete ends name's unfinished removal.
func (s *Store) EndDelete(ctx context.Context, inst InstanceID, name string, landed bool) error {
	return s.end(ctx, Delete, inst, name, landed)
}

func (s *Store) end(ctx context.Context, want Op, inst InstanceID, name string, landed bool) error {
	if landed && s.rules.Load() == nil {
		return errNoRules
	}
	return s.save(ctx, "end a write", func(ctx context.Context, tx *sqlitestore.Tx) error {
		p, found, err := planFor(ctx, tx, inst, name)
		if err != nil || !found {
			return err
		}
		if p.op != want {
			return errtext.Errorf("the subtitle of instance %d has a pending write of another kind (%d)", inst, p.op)
		}
		return s.settlePlan(ctx, tx, &p, landed)
	})
}

// settlePlan ends p. A file whose video has another name since lies beside no video,
// so nobody plays it and it is theirs now; a person's text before our timing of it is
// kept.
func (s *Store) settlePlan(ctx context.Context, tx *sqlitestore.Tx, p *plan, landed bool) error {
	if landed && p.moved && p.op != Delete {
		landed = false
		if p.op == Retime && p.original != nil {
			if err := exec(ctx, tx, "insert into originals (folder, name, saved_at, body) select folder, name, made_at, original from plans where id = ?", p.id); err != nil {
				return err
			}
		}
	}
	if err := exec(ctx, tx, "delete from plans where id = ?", p.id); err != nil {
		return err
	}
	if !landed {
		return addTries(ctx, tx, undelivered(p.tries))
	}
	if err := s.land(ctx, tx, p); err != nil {
		return err
	}
	return s.landed(ctx, tx, p.video)
}

// writeFailed is search.RefusalWriteFailed, which this package cannot import.
const writeFailed = "write_failed"

// undelivered are tries whose delivery did not land: the one to be delivered is
// refused in a way that lets a later run fetch it again.
func undelivered(tries []Download) []Download {
	for i := range tries {
		tries[i].Delivered = false
	}
	if len(tries) > 0 && tries[0].Refusal == "" {
		tries[0].Refusal = writeFailed
	}
	return tries
}

// changedVideos is the kind of change of a video whose subtitles changed: its path,
// then the names it goes by.
const changedVideos = "written"

// The kinds of the lists a save changes; the keys are titles.
const (
	changedLibrary = "library"
	changedHistory = "history"
)

// landed brings up to date what hangs on the subtitles of the video at path, if
// the library still has it.
func (s *Store) landed(ctx context.Context, tx *sqlitestore.Tx, path string) error {
	id, known, err := sqlitestore.One(ctx, tx, scanInt, "select id from videos where path = ?", path)
	if err != nil || !known {
		return err
	}
	inst := InstanceID(id) //nolint:gosec // G115: ids begin at 1
	names, err := namesOf(ctx, tx, inst)
	if err != nil {
		return err
	}
	if err := changed(ctx, tx, inst, path, names); err != nil {
		return err
	}
	return s.settle(ctx, tx, inst)
}

func planFor(ctx context.Context, tx *sqlitestore.Tx, inst InstanceID, name string) (p plan, found bool, err error) {
	var record sql.Null[string]
	var tries, removes string
	_, found, err = sqlitestore.One(ctx, tx, func(rs *sql.Rows) (struct{}, error) {
		return struct{}{}, rs.Scan(&p.id, &p.folder, &p.name, &p.video, &p.op, &p.sum, &record, &tries, &removes, &p.original, &p.moved)
	}, `select id, folder, name, video, act, sum, record, tries, removes, original, moved from plans
		where name = ?1 and (instance = ?2 or video = (select path from videos where id = ?2)) order by id limit 1`, name, inst)
	if err != nil || !found {
		return p, false, err
	}
	if record.Valid {
		p.record = &planned{}
		if e := json.Unmarshal([]byte(record.V), p.record); e != nil {
			return p, false, corrupt("an unfinished write", e)
		}
	}
	var held []plannedTry
	for _, j := range []struct {
		from string
		to   any
	}{{tries, &held}, {removes, &p.removes}} {
		if e := json.Unmarshal([]byte(j.from), j.to); e != nil {
			return p, false, corrupt("an unfinished write", e)
		}
	}
	if len(p.removes) == 0 {
		p.removes = nil
	}
	items, err := keysAt(ctx, tx, "select name, season, episode from plan_episodes where plan = ? order by name, season, episode", p.id)
	for i := range held {
		p.tries = append(p.tries, held[i].download(items))
	}
	return p, err == nil, err
}

// land writes what p's act on the disk has made true.
func (s *Store) land(ctx context.Context, tx *sqlitestore.Tx, p *plan) error {
	if p.op == Delete {
		return letGo(ctx, tx, p, p.name)
	}
	before, err := p.before(ctx, tx)
	if err != nil {
		return err
	}
	err = s.putRecord(ctx, tx, p)
	if err != nil {
		return err
	}
	if p.op == Deliver {
		first := &p.tries[0]
		if first.Replaced = before.from; before.from != nil {
			if first.ReplacedID, err = broughtBy(ctx, tx, first.Items[0], first.Inst, before.candidate); err != nil {
				return err
			}
		}
		return s.landDelivery(ctx, tx, p)
	}
	if !bytes.Equal(before.timed, p.record.Timing) {
		if err := s.noteRetime(ctx, tx, p, before.from); err != nil {
			return err
		}
	}
	if p.original == nil {
		return nil
	}
	return s.lockAdopted(ctx, tx, p)
}

// stood is a subtitle of ours as it was before a write: where it came from, nil for none of
// ours, which candidate it was, and the timing it had, none for a file that is not ours yet.
type stood struct {
	from             *Provenance
	candidate, timed []byte
}

// before is the subtitle that p changes or takes the place of.
func (p *plan) before(ctx context.Context, tx *sqlitestore.Tx) (stood, error) {
	was := stood{timed: timing.AppendTiming(nil, timing.Identity{})}
	names := append(make([]string, 0, 1+len(p.removes)), p.name)
	for _, rm := range p.removes {
		names = append(names, rm.Name)
	}
	for _, name := range names {
		var choice string
		_, found, err := sqlitestore.One(ctx, tx, func(rs *sql.Rows) (struct{}, error) { return struct{}{}, rs.Scan(&choice, &was.candidate, &was.timed) },
			"select choice, candidate, timing from subtitles where folder = ? and name = ? and video = ?", p.folder, name, p.video)
		if err != nil {
			return was, err
		}
		var f recordFacts
		if found {
			if err := json.Unmarshal([]byte(choice), &f); err != nil {
				return was, corrupt("a subtitle's record", err)
			}
		}
		if f.Origin != nil {
			was.from = new(f.Origin.provenance())
			return was, nil
		}
	}
	return was, nil
}

// broughtBy is the last try that saved candidate beside the video inst for k, 0 for none.
func broughtBy(ctx context.Context, tx *sqlitestore.Tx, k media.Key, inst InstanceID, candidate []byte) (int64, error) {
	p := placeOf(k)
	id, _, err := sqlitestore.One(ctx, tx, scanInt, `select e.try from history_episodes e join history h on h.id = e.try
		where e.name = ? and e.season = ? and e.episode = ? and h.candidate = ? and json_extract(h.facts, '$.Instance') = ? and h.state in (?, ?) order by e.try desc limit 1`,
		p.name, p.season, p.episode, candidate, inst.String(), stateDelivered, stateReplaced)
	return id, err
}

// noteRetime adds the corrected time of p's file to the history, with what the file
// was before. A video that nobody can place now stands under its last place.
func (s *Store) noteRetime(ctx context.Context, tx *sqlitestore.Tx, p *plan, before *Provenance) error {
	items, err := keysAt(ctx, tx, `select distinct t.name_last, e.last_season, e.last_episode from entries e join titles t on t.id = e.title
		where e.video = (select id from videos where path = ?) and t.name_last is not null order by 1, 2, 3`, p.video)
	if err != nil || len(items) == 0 {
		return err
	}
	inst, _, err := sqlitestore.One(ctx, tx, scanInt, "select id from videos where path = ?", p.video)
	if err != nil {
		return err
	}
	rec, err := p.record.record(InstanceID(inst), p.name, 0) //nolint:gosec // G115: ids begin at 1
	if err != nil {
		return err
	}
	d := Download{At: s.now(), Target: rec.Tag, Variant: rec.Flags.Variant(), Items: items, Inst: rec.Inst, Account: p.record.Account, VideoSize: rec.VideoSize, Replaced: before, Retimed: true}
	if rec.Provenance != nil {
		d.Provenance = *rec.Provenance
	} else {
		d.Provenance.Timing.OffsetMs = timing.OffsetMs(rec.Timing)
	}
	return addTries(ctx, tx, []Download{d})
}

func (s *Store) landDelivery(ctx context.Context, tx *sqlitestore.Tx, p *plan) error {
	first := &p.tries[0]
	if p.record.Facts.Locked {
		for _, k := range first.Items {
			if err := s.lock(ctx, tx, placeOf(k), first.Target, first.Variant); err != nil {
				return err
			}
		}
	}
	if err := exec(ctx, tx, "delete from refusals where video = (select id from videos where path = ?) and target = ? and variant = ?", p.video, first.Target.String(), int(first.Variant)); err != nil {
		return err
	}
	if err := addTries(ctx, tx, p.tries); err != nil {
		return err
	}
	for _, rm := range p.removes {
		if rm.Name != p.name {
			if err := letGo(ctx, tx, p, rm.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

// putRecord writes p's record and the text before our timing where p has it. Its
// turn is p's number, which no other write ever has, so a version somebody saw
// never fits a later file, not even one with the same name and bytes.
func (s *Store) putRecord(ctx context.Context, tx *sqlitestore.Tx, p *plan) error {
	choice, err := json.Marshal(p.record.Facts)
	if err != nil {
		return errtext.Errorf("a record does not encode: %w", err)
	}
	if e := displace(ctx, tx, spot{p.folder, p.name}, p.video); e != nil {
		return e
	}
	if p.original != nil {
		if e := exec(ctx, tx, "update originals set subtitle = null where subtitle = (select id from subtitles where folder = ? and name = ? and target = '')", p.folder, p.name); e != nil {
			return e
		}
	}
	var target string
	var variant int
	var site, release string
	var candidate []byte
	if len(p.tries) > 0 {
		first := &p.tries[0]
		target, variant, candidate = first.Target.String(), int(first.Variant), first.Candidate[:]
		site, release = first.Provenance.Provider, first.Provenance.Release
	}
	id := &p.record.Identity
	row, _, err := sqlitestore.One(ctx, tx, scanInt, `insert into subtitles
		(folder, name, video, language, flags, target, variant, sum, size, modified, video_size, site, candidate, release, choice, timing, saved_at, turn)
		values (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?19, ?11, ?12, ?13, ?14, ?15, ?16, ?18)
		on conflict (folder, name) do update set video = excluded.video, language = excluded.language, flags = excluded.flags,
			target = case when ?17 then excluded.target else target end, variant = case when ?17 then excluded.variant else variant end,
			sum = excluded.sum, size = excluded.size, modified = excluded.modified, video_size = excluded.video_size,
			site = case when ?17 then excluded.site else site end, candidate = case when ?17 then excluded.candidate else candidate end, release = case when ?17 then excluded.release else release end,
			choice = excluded.choice, timing = excluded.timing, saved_at = excluded.saved_at, turn = excluded.turn
		returning id`,
		p.folder, p.name, p.video, p.record.Tag, p.record.Flags, target, variant, id.SHA256[:], id.Size, id.MtimeNs, site, candidate, release, string(choice), p.record.Timing, s.now().UnixMilli(), len(p.tries) > 0, p.id, p.record.VideoSize)
	if err != nil || p.original == nil {
		return err
	}
	return exec(ctx, tx, `insert into originals (subtitle, folder, name, saved_at, body) values (?, ?, ?, ?, ?)
		on conflict (subtitle) do update set folder = excluded.folder, name = excluded.name, saved_at = excluded.saved_at, body = excluded.body`, row, p.folder, p.name, s.now().UnixMilli(), p.original)
}

// displace forgets a record of the file at s that belongs to another video than
// the one at video, which had the same name and is gone.
func displace(ctx context.Context, tx *sqlitestore.Tx, s spot, video string) error {
	other, err := exists(ctx, tx, "select 1 from subtitles where folder = ? and name = ? and video <> ?", s.folder, s.name, video)
	if err != nil || !other {
		return err
	}
	return forget(ctx, tx, s)
}

// forget deletes our record of the file at s. The text a person's own file had
// before we timed it stays, since nobody else has it; such a record has no target.
func forget(ctx context.Context, tx *sqlitestore.Tx, s spot) error {
	if err := exec(ctx, tx, "delete from originals where subtitle = (select id from subtitles where folder = ? and name = ? and target <> '')", s.folder, s.name); err != nil {
		return err
	}
	return exec(ctx, tx, "delete from subtitles where folder = ? and name = ?", s.folder, s.name)
}

// letGo forgets the file name of p's folder: our record of it, or that somebody
// else's lies beside the video.
func letGo(ctx context.Context, tx *sqlitestore.Tx, p *plan, name string) error {
	if err := forget(ctx, tx, spot{p.folder, name}); err != nil {
		return err
	}
	return exec(ctx, tx, "delete from beside where name = ? and video = (select id from videos where path = ?)", name, p.video)
}

// lockAdopted locks, at each place of p's video, every pair a rule wants that the
// file alone serves.
func (s *Store) lockAdopted(ctx context.Context, tx *sqlitestore.Tx, p *plan) error {
	r := s.rules.Load()
	file := []held{{tag: tagOf(p.record.Tag), flags: flagsOf(p.record.Flags)}}
	id, _, err := sqlitestore.One(ctx, tx, scanInt, "select id from videos where path = ?", p.video)
	if err != nil {
		return err
	}
	inst := InstanceID(id) //nolint:gosec // G115: ids begin at 1
	names, err := namesOf(ctx, tx, inst)
	if err != nil {
		return err
	}
	for _, name := range names {
		all, err := seats(ctx, tx, name)
		if err != nil {
			return err
		}
		all = slices.DeleteFunc(all, func(f seat) bool { return f.video != inst })
		if err := s.lockServed(ctx, tx, r, all, file); err != nil {
			return err
		}
	}
	return nil
}

// lockServed locks every language file serves at these places.
func (s *Store) lockServed(ctx context.Context, tx *sqlitestore.Tx, r *rules, at []seat, file []held) error {
	for i := range at {
		f := &at[i]
		for _, w := range r.wishes(f.asked, tagOf(f.original), tagsOf(f.spoken)) {
			if _, serves := w.judge(r.policy, file); !serves {
				continue
			}
			if err := s.lock(ctx, tx, f.place, w.tag, w.variant); err != nil {
				return err
			}
		}
	}
	return nil
}

// MoveRecord gives inst's record from the name to, for the file the app moved
// there: at is the moved file's identity, whose size and hash are the record's.
func (s *Store) MoveRecord(ctx context.Context, video string, inst InstanceID, from, to string, at Identity) error {
	return s.save(ctx, "follow a renamed subtitle", func(ctx context.Context, tx *sqlitestore.Tx) error {
		if err := stands(ctx, tx, inst, video); err != nil {
			return err
		}
		folder := filepath.Dir(video)
		if err := vacant(ctx, tx, inst, spot{folder, to}, video); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, "update subtitles set name = ?, folder = ?, modified = ? where video = ? and name = ? and size = ? and sum = ?", to, folder, at.MtimeNs, video, from, at.Size, at.SHA256[:])
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return errtext.Errorf("the record move names instance %d, which has no record of the moved file", inst)
		}
		return s.landed(ctx, tx, video)
	})
}

// vacant refuses to for a record of inst's while a write for inst is unfinished or
// another record of it has that name.
func vacant(ctx context.Context, tx *sqlitestore.Tx, inst InstanceID, to spot, video string) error {
	busy, err := exists(ctx, tx, "select 1 from plans where video = ?", video)
	if err != nil {
		return err
	}
	if busy {
		return errtext.Errorf("instance %d has a pending write", inst)
	}
	if e := displace(ctx, tx, to, video); e != nil {
		return e
	}
	taken, err := exists(ctx, tx, "select 1 from subtitles where folder = ? and name = ?", to.folder, to.name)
	if err == nil && taken {
		err = errtext.Errorf("the record move names instance %d, which already records the new name", inst)
	}
	return err
}

// PendingWrites are the unfinished writes, oldest first.
func (s *Store) PendingWrites(ctx context.Context) (out []Intent, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (rerr error) {
		out, rerr = sqlitestore.All(ctx, tx, func(rs *sql.Rows) (Intent, error) {
			var i Intent
			var sum []byte
			e := rs.Scan(&i.Inst, &i.Folder, &i.Name, &i.Op, &sum)
			copy(i.SHA256[:], sum)
			return i, e
		}, "select coalesce(v.id, p.instance), p.folder, p.name, p.act, p.sum from plans p left join videos v on v.path = p.video order by p.id")
		return rerr
	})
	return out, err
}

// PendingDeliverOf answers what name's unfinished delivery stored; false for none.
func (s *Store) PendingDeliverOf(ctx context.Context, inst InstanceID, name string) (d PendingDeliver, found bool, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error {
		p, ok, e := planFor(ctx, tx, inst, name)
		if e != nil || !ok || p.op != Deliver {
			return e
		}
		if d.Record, e = p.record.record(inst, name, 0); e != nil {
			return e
		}
		if d.Baseline, e = timing.DecodeCues(p.original); e != nil {
			return corrupt("the text of an unfinished write", e)
		}
		d.Attempts, d.Removes, found = p.tries, p.removes, true
		return nil
	})
	return d, found, err
}

// Baseline answers the text of name before our timing; false when none is kept.
func (s *Store) Baseline(ctx context.Context, inst InstanceID, name string) (c timing.Cues, found bool, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) error {
		body, ok, e := sqlitestore.One(ctx, tx, func(rs *sql.Rows) ([]byte, error) {
			var b []byte
			e := rs.Scan(&b)
			return slices.Clone(b), e
		}, "select o.body from videos v join subtitles s on s.video = v.path join originals o on o.subtitle = s.id where v.id = ? and s.name = ?", inst, name)
		if e != nil || !ok {
			return e
		}
		found = true
		c, e = timing.DecodeCues(body)
		return e
	})
	return c, found && err == nil, err
}

// Files are the subtitles of ours beside inst, by name.
func (s *Store) Files(ctx context.Context, inst InstanceID) (out []FileRecord, err error) {
	err = s.db.Read(ctx, func(ctx context.Context, tx *sqlitestore.Tx) (rerr error) {
		out, rerr = sqlitestore.All(ctx, tx, func(rs *sql.Rows) (FileRecord, error) {
			var p planned
			var name, choice string
			var sum []byte
			var turn uint64
			if e := rs.Scan(&name, &p.Tag, &p.Flags, &sum, &p.Identity.Size, &p.Identity.MtimeNs, &turn, &choice, &p.Timing, &p.VideoSize); e != nil {
				return FileRecord{}, e
			}
			copy(p.Identity.SHA256[:], sum)
			if e := json.Unmarshal([]byte(choice), &p.Facts); e != nil {
				return FileRecord{}, corrupt("a record", e)
			}
			return p.record(inst, name, turn)
		}, "select s.name, s.language, s.flags, s.sum, s.size, s.modified, s.turn, s.choice, s.timing, s.video_size from videos v join subtitles s on s.video = v.path where v.id = ? order by s.name", inst)
		return rerr
	})
	return out, err
}
