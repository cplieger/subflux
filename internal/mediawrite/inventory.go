package mediawrite

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/subtitleext"
	"github.com/cplieger/subflux/internal/subtitlefile"
)

// maxSubtitleBytes bounds every expectation read, and so every baseline and
// rendered file a write may create.
const maxSubtitleBytes = 16 << 20

// Found is one subtitle file of an instance as List read it.
type Found struct {
	File FileRef
	statedb.LocalFile
	// Better is the name Correct would give it, "" when every media server reads
	// the one it has.
	Better  string
	Expect  Expectation
	Size    int64 // 0 when it is not known
	Ordinal int
	Managed bool
}

// Inventory is every subtitle name an instance's video owns: Files the
// names the grammar reads, Unparsed the owned names it does not (or a name
// two videos sharing a stem both claim). Unwritable is set while the video
// directory is remembered as refusing stage creation under a root whose
// write probe passed. Writing are the names present whose write has not ended.
type Inventory struct {
	Files      []Found
	Unclear    []Unclear
	Unparsed   []string
	Writing    []string
	Unwritable bool
}

// Unclear is a record whose file is at another name now, and List cannot tell at which.
// Found is the record under its last name.
type Unclear struct {
	CouldBe []string
	Found
}

// ListOptions is List's argument. With UnmanagedExpect false an unmanaged
// Found carries the zero Expectation, which every write refuses, and no
// unmanaged byte is read; with it set, so does one that cannot be read or
// is over 16 MiB.
type ListOptions struct{ UnmanagedExpect bool }

// List reads the instance's video directory once under the instance lease
// and reconciles it: a managed name whose file is gone follows it to the
// one name it was renamed to, else loses its record and baseline, as does
// one whose file changed, which becomes the user's, unless its file may be
// elsewhere. A name with a pending write is skipped, as are both names of a
// rename a preserved root or held key refuses. A managed file confirms by
// size and mtime, else by hash; one unread lists with its record's expectation.
// A directory unreadable or no longer holding the video changes nothing.
func (w *Writer) List(ctx context.Context, inst statedb.InstanceID, opts ListOptions) (_ Inventory, err error) {
	defer func() { err = told(err) }()
	for try := 1; ; try++ {
		inv, err := w.list(ctx, inst, opts)
		switch {
		case !errors.Is(err, statedb.ErrVideoMoved):
			return inv, err
		case try == listTries:
			return Inventory{}, errtext.Errorf("%w: %w", ErrExpectation, err)
		}
	}
}

// listTries bounds List's reads of a video the scan keeps moving: each
// retry reads the new path a scan committed during the read before, and
// List answers ErrExpectation after the last.
const listTries = 3

func (w *Writer) list(ctx context.Context, inst statedb.InstanceID, opts ListOptions) (Inventory, error) {
	in, err := w.instance(ctx, inst)
	if err != nil {
		return Inventory{}, err
	}
	b, err := w.borrow(ctx, &in)
	if err != nil {
		return Inventory{}, err
	}
	defer b.release()
	unlock, err := w.lease(ctx, inst, b.state.path)
	if err != nil {
		return Inventory{}, err
	}
	defer unlock()
	l, err := w.readListing(ctx, b, inst)
	if err != nil {
		return Inventory{}, err
	}
	defer l.dir.Close()
	if err := w.moveRecords(ctx, l, l.follow(w)); err != nil {
		return Inventory{}, err
	}
	inv, drop := l.inventory(w, opts)
	if err := w.reconcile(ctx, l, drop); err != nil {
		return Inventory{}, err
	}
	inv.Unwritable = w.unwritable.holds(dirKey{root: b.state.path, dir: l.dirRel}, l.inst)
	return inv, nil
}

// listing is one read of a video directory with the instance's records and
// pending names.
type listing struct {
	dir     *os.Root
	b       *borrowed
	records map[string]*statedb.FileRecord
	states  map[string]judged // what the files at the records' names were found to be
	pending map[string]bool
	dirRel  string
	stem    string
	entries []fs.DirEntry
	unclear []Unclear
	stems   []string
	inst    statedb.InstanceID
	// writing is whether a write was pending on the instance when read.
	writing bool
}

func (w *Writer) readListing(ctx context.Context, b *borrowed, inst statedb.InstanceID) (*listing, error) {
	l := &listing{b: b, inst: inst, dirRel: filepath.Dir(b.rel), stem: subtitlefile.Stem(filepath.Base(b.rel))}
	dir, err := w.fs.OpenDir(b.h.root, l.dirRel)
	if err != nil {
		return nil, errtext.Errorf("could not open the video directory of instance %d: %w", inst, gone(err))
	}
	l.dir = dir
	if l.entries, err = w.fs.ReadDir(dir); err != nil {
		_ = dir.Close()
		return nil, errtext.Errorf("could not read the video directory of instance %d: %w", inst, err)
	}
	video := filepath.Base(b.rel)
	held := false
	for _, e := range l.entries {
		held = held || e.Name() == video
		if subtitlefile.IsVideo(e.Name()) {
			l.stems = append(l.stems, subtitlefile.Stem(e.Name()))
		}
	}
	if !held {
		_ = dir.Close()
		return nil, errtext.Errorf("the video of instance %d is gone from its directory: %w", inst, gone(fs.ErrNotExist))
	}
	recs, err := w.store.Files(ctx, inst)
	if err == nil {
		l.pending, err = w.pendingNames(ctx, inst)
	}
	if err != nil {
		_ = dir.Close()
		return nil, errtext.Errorf("could not read the records of instance %d: %w", inst, err)
	}
	l.writing = len(l.pending) > 0
	l.records, l.states = make(map[string]*statedb.FileRecord, len(recs)), map[string]judged{}
	for i := range recs {
		l.records[recs[i].Name] = &recs[i]
	}
	return l, nil
}

// move is a record whose file the app renamed: the entry to holds its
// bytes, with identity at.
type move struct {
	from, to string
	at       statedb.Identity
}

// follow plans, for each record whose name is gone from the directory,
// the move to the one unrecorded entry the video owns that its app renamed
// it to, since an app renames a subtitle in its own grammar, not
// subflux's. A record two entries could be, or whose entry another such
// record could be, or one a read or pending write leaves uncertain, is
// kept as a pending name is until a later listing.
func (l *listing) follow(w *Writer) []move {
	present := make(map[string]bool, len(l.entries))
	for _, e := range l.entries {
		present[e.Name()] = true
	}
	var gone []string
	for name := range l.records {
		if !present[name] && !l.pending[name] {
			gone = append(gone, name)
		}
	}
	slices.Sort(gone)
	found := make(map[string]holders, len(gone))
	claims := l.claimed(w, present)
	for _, from := range gone {
		h := l.holders(w, l.records[from])
		found[from] = h
		for _, e := range h.entries {
			claims[e.name]++
		}
	}
	moves := make([]move, 0, len(gone))
	for _, from := range gone {
		h := found[from]
		switch {
		case len(h.entries) == 0 && !h.uncertain:
			continue
		case h.uncertain || len(h.entries) > 1 || claims[h.entries[0].name] > 1:
			l.leave(l.records[from], h)
			continue
		}
		moves = append(moves, move{from: from, to: h.entries[0].name, at: h.entries[0].at})
	}
	return moves
}

// claimed counts for each entry the records it could be whose own name holds another text
// now, so that no record of a name that is gone takes it from them.
func (l *listing) claimed(w *Writer, present map[string]bool) map[string]int {
	claims := map[string]int{}
	for _, e := range l.entries {
		rec := l.records[e.Name()]
		if rec == nil || !present[rec.Name] || l.pending[rec.Name] {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if l.judge(w, info, rec).state != recordChanged {
			continue
		}
		for _, h := range l.holders(w, rec).entries {
			claims[h.name]++
		}
	}
	return claims
}

// leave keeps rec under its name, and lists it as unclear once a person could say which
// file is its.
func (l *listing) leave(rec *statedb.FileRecord, h holders) {
	l.pending[rec.Name] = true
	if h.uncertain {
		return
	}
	u := Unclear{Found: l.managed(rec, rec.Identity.Size)}
	for _, e := range h.entries {
		u.CouldBe = append(u.CouldBe, e.name)
	}
	l.unclear = append(l.unclear, u)
}

func (l *listing) managed(rec *statedb.FileRecord, size int64) Found {
	return Found{
		Name: rec.Name, Tag: rec.Tag, Flags: rec.Flags, File: RefOf(*rec), Expect: expectOf(rec), Ordinal: rec.Ordinal, Size: size, Managed: true, Better: l.better(rec.Name),
	}
}

func expectOf(rec *statedb.FileRecord) Expectation {
	return Expectation{Generation: rec.Generation, SHA256: rec.Identity.SHA256}
}

// holders is what may hold a record's file under another name: entries
// with its bytes, and whether a read or a pending write leaves another
// entry uncertain.
type holders struct {
	entries   []holder
	uncertain bool
}

type holder struct {
	name string
	at   statedb.Identity
}

// holders lists the unrecorded regular subtitle entries the video owns
// with rec's size and hash, whatever their mtime.
func (l *listing) holders(w *Writer, rec *statedb.FileRecord) holders {
	h := holders{uncertain: l.writing}
	for _, e := range l.entries {
		name := e.Name()
		if l.records[name] != nil || l.pending[name] || !e.Type().IsRegular() || !subtitleext.OnDisk(name) {
			continue
		}
		if mine, _ := claim(l.stems, l.stem, name); !mine {
			continue
		}
		info, err := e.Info()
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			h.uncertain = true
			continue
		case info.Size() != rec.Identity.Size:
			continue
		}
		sum, err := l.hash(w, name, info)
		switch {
		case err == nil && sum == rec.Identity.SHA256:
			h.entries = append(h.entries, holder{name, statedb.Identity{Size: info.Size(), MtimeNs: info.ModTime().UnixNano(), SHA256: sum}})
		case err != nil && !errors.Is(err, fs.ErrNotExist):
			h.uncertain = true
		}
	}
	return h
}

// displaced is whether rec's file may be at another name, so its record
// stays while the name holds other bytes.
func (l *listing) displaced(w *Writer, rec *statedb.FileRecord) bool {
	h := l.holders(w, rec)
	return h.uncertain || len(h.entries) > 0
}

// inventory builds the instance's inventory and the records to drop.
func (l *listing) inventory(w *Writer, opts ListOptions) (Inventory, []*statedb.FileRecord) {
	var inv Inventory
	var drop []*statedb.FileRecord
	seen := map[string]bool{}
	for _, e := range l.entries {
		if !e.Type().IsRegular() || !subtitleext.OnDisk(e.Name()) {
			continue
		}
		if l.pending[e.Name()] {
			inv.Writing = append(inv.Writing, e.Name())
			continue
		}
		r := l.read(w, opts, e)
		seen[e.Name()] = r.seen
		switch {
		case r.found != nil:
			inv.Files = append(inv.Files, *r.found)
		case r.unparsed:
			inv.Unparsed = append(inv.Unparsed, e.Name())
		}
		if r.stale != nil {
			drop = append(drop, r.stale)
		}
	}
	for name, rec := range l.records {
		if !seen[name] && !l.pending[name] {
			drop = append(drop, rec)
		}
	}
	inv.Unclear = l.unclear
	return inv, drop
}

// held is every subtitle coverage counts beside the video, read from the
// directory: each regular entry holding a record, by the record's tag and
// flags, and each other regular name the video owns that the grammar
// reads. A record whose name is gone counts nothing, since the listing has
// not followed it to the name its bytes may hold now.
func (l *listing) held() []statedb.LocalFile {
	var files []statedb.LocalFile
	for _, e := range l.entries {
		name := e.Name()
		if !e.Type().IsRegular() || !subtitleext.OnDisk(name) {
			continue
		}
		if rec := l.records[name]; rec != nil {
			files = append(files, statedb.LocalFile{Name: name, Tag: rec.Tag, Flags: rec.Flags})
			continue
		}
		if mine, _ := claim(l.stems, l.stem, name); !mine {
			continue
		}
		if n, ok := subtitlefile.Parse(l.stem, name); ok && n.Tag != (language.Tag{}) {
			files = append(files, statedb.LocalFile{Name: name, Tag: n.Tag, Flags: n.Flags})
		}
	}
	return files
}

// listed is what one directory entry adds to an inventory: seen when the
// instance claims it or holds its record, stale for a record whose file
// changed.
type listed struct {
	found    *Found
	stale    *statedb.FileRecord
	seen     bool
	unparsed bool
}

// read classifies one regular on-disk subtitle entry.
func (l *listing) read(w *Writer, opts ListOptions, e fs.DirEntry) listed {
	name := e.Name()
	rec := l.records[name]
	mine, shared := claim(l.stems, l.stem, name)
	if !mine && !shared && rec == nil {
		return listed{}
	}
	r := listed{seen: true}
	info, err := e.Info()
	if err != nil {
		return r
	}
	var sum [32]byte
	hashed := false
	if rec != nil {
		var done bool
		if sum, hashed, done = l.readManaged(w, &r, info, rec); done {
			return r
		}
	}
	n, parsed := subtitlefile.Parse(l.stem, name)
	if !mine || !parsed || n.Tag == (language.Tag{}) {
		r.unparsed = mine || shared
		return r
	}
	r.found = &Found{Name: name, Tag: n.Tag, Flags: n.Flags, File: FileRef{inst: l.inst, name: name}, Ordinal: n.Ordinal, Size: info.Size(), Better: l.better(name)}
	if opts.UnmanagedExpect && !l.expect(w, r.found, info, sum, hashed) {
		r.found = nil
	}
	return r
}

// readManaged classifies the entry at rec's name into r, done unless the
// file is the user's now and is read on as unmanaged; a changed file whose
// record may have moved elsewhere leaves its name pending.
func (l *listing) readManaged(w *Writer, r *listed, info fs.FileInfo, rec *statedb.FileRecord) (sum [32]byte, hashed, done bool) {
	j := l.judge(w, info, rec)
	sum, hashed = j.sum, j.hashed
	switch j.state {
	case recordHeld, recordUnread:
		r.found = new(l.managed(rec, info.Size()))
		return sum, hashed, true
	case recordGone:
		r.stale = rec
		return sum, hashed, true
	default:
		if h := l.holders(w, rec); h.uncertain || len(h.entries) > 0 {
			l.leave(rec, h)
			return sum, hashed, h.uncertain // the file at the name itself is the user's
		}
		r.stale = rec
		return sum, hashed, false
	}
}

// recordState is what the file at a managed name says of its record.
type recordState uint8

const (
	recordHeld    recordState = iota + 1 // the file holds the record's bytes
	recordUnread                         // the file could not be read: the record stays
	recordChanged                        // the file is the user's now
	recordGone
)

// judged is one answer of recordState.
type judged struct {
	sum    [32]byte
	state  recordState
	hashed bool
}

// judge is recordState of the file at rec's own name, asked once for a listing.
func (l *listing) judge(w *Writer, info fs.FileInfo, rec *statedb.FileRecord) judged {
	j, known := l.states[rec.Name]
	if !known {
		j.state, j.sum, j.hashed = l.recordState(w, rec.Name, info, rec)
		l.states[rec.Name] = j
	}
	return j
}

// recordState confirms the file at name against rec: equal size and mtime,
// else its hash, returned when read. A read that fails but for the file
// being gone or past maxSubtitleBytes proves no change, so the record stays.
func (l *listing) recordState(w *Writer, name string, info fs.FileInfo, rec *statedb.FileRecord) (recordState, [32]byte, bool) {
	switch {
	case info.Size() != rec.Identity.Size:
		return recordChanged, [32]byte{}, false
	case info.ModTime().UnixNano() == rec.Identity.MtimeNs:
		return recordHeld, [32]byte{}, false
	}
	sum, err := l.hash(w, name, info)
	switch {
	case err == nil && sum == rec.Identity.SHA256:
		return recordHeld, sum, true
	case err == nil:
		return recordChanged, sum, true
	case errors.Is(err, errTooLarge):
		return recordChanged, sum, false
	case errors.Is(err, fs.ErrNotExist):
		return recordGone, sum, false
	}
	w.log.Warn("subtitle.file.unread", "detail", "a managed subtitle could not be read; its record stays",
		"instance_id", l.inst, "error", errtext.Line(err), "", errtext.Detail(err))
	return recordUnread, sum, false
}

// expect sets unmanaged f's expectation to its file's hash, reusing sum
// when hashed; false when the file is gone. A file past maxSubtitleBytes or
// one that cannot be read keeps the zero Expectation every write refuses.
func (l *listing) expect(w *Writer, f *Found, info fs.FileInfo, sum [32]byte, hashed bool) bool {
	var err error
	if !hashed {
		sum, err = l.hash(w, f.Name, info)
	}
	switch {
	case err == nil:
		f.Expect = Expectation{SHA256: sum}
	case errors.Is(err, fs.ErrNotExist):
		return false
	case !errors.Is(err, errTooLarge):
		w.log.Warn("subtitle.file.unread", "detail", "a subtitle could not be read; it is listed with no expectation",
			"instance_id", l.inst, "error", errtext.Line(err), "", errtext.Detail(err))
	}
	return true
}

// hash is the SHA-256 of the regular file now at name, through the cache
// keyed by info, which holds only a read of the very file info saw;
// errTooLarge past maxSubtitleBytes.
func (l *listing) hash(w *Writer, name string, info fs.FileInfo) ([32]byte, error) {
	if info.Size() > maxSubtitleBytes {
		return [32]byte{}, errTooLarge
	}
	key := hashKey{root: l.b.state.path, path: filepath.Join(l.dirRel, name), size: info.Size(), mtimeNs: info.ModTime().UnixNano(), inode: inodeOf(info)}
	if sum, ok := w.hashes.get(key); ok {
		return sum, nil
	}
	sum, opened, err := w.hashFile(l.dir, name)
	if err != nil {
		return [32]byte{}, err
	}
	if os.SameFile(opened, info) && opened.Size() == info.Size() && opened.ModTime().Equal(info.ModTime()) {
		w.hashes.put(key, sum)
	}
	return sum, nil
}

// errTooLarge is a file past maxSubtitleBytes, whose bytes no expectation
// or intent can name.
var errTooLarge = errtext.New("the subtitle is over 16 MiB")

// hashFile reads at most maxSubtitleBytes of the regular file at name,
// refusing a symlink, and returns its hash with the stat of what it read;
// errTooLarge past the cap.
func (w *Writer) hashFile(dir *os.Root, name string) ([32]byte, fs.FileInfo, error) {
	f, info, err := w.fs.OpenRead(dir, name)
	if err != nil {
		return [32]byte{}, nil, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, maxSubtitleBytes+1))
	switch {
	case err != nil:
		return [32]byte{}, nil, err
	case n > maxSubtitleBytes:
		return [32]byte{}, nil, errTooLarge
	}
	return [32]byte(h.Sum(nil)), info, nil
}

func inodeOf(info fs.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return st.Ino
	}
	return 0
}

// claim is how the video with stem holds name among the folder's video
// stems: mine when it owns name, shared when its stem is the longest
// prefixing name but another video has the same stem.
func claim(stems []string, stem, name string) (mine, shared bool) {
	if owner, ok := subtitlefile.Owner(stems, name); ok {
		return owner == stem, false
	}
	stem, name = subtitlefile.Plain(stem), subtitlefile.Plain(name)
	if !strings.HasPrefix(name, stem+".") {
		return false, false
	}
	for _, s := range stems {
		if s = subtitlefile.Plain(s); len(s) > len(stem) && strings.HasPrefix(name, s+".") {
			return false, false
		}
	}
	return false, true
}

// moveRecords takes the path leases of both names of each move, then moves
// each record in the store and in l. A preserved root or held key keeps
// every record unmoved, and both names of each move stay pending in l.
func (w *Writer) moveRecords(ctx context.Context, l *listing, moves []move) error {
	if len(moves) == 0 {
		return nil
	}
	rels := make([]string, 0, 2*len(moves))
	for _, m := range moves {
		rels = append(rels, filepath.Join(l.dirRel, m.from), filepath.Join(l.dirRel, m.to))
	}
	unlock, err := w.lockPaths(ctx, l.b.state.path, rels...)
	if err != nil {
		return err
	}
	defer unlock()
	for i, m := range moves {
		err := w.store.MoveRecord(ctx, l.b.video, l.inst, m.from, m.to, m.at)
		if kept(err) {
			for _, k := range moves[i:] {
				l.pending[k.from], l.pending[k.to] = true, true
			}
			return nil
		}
		if err != nil {
			return errtext.Errorf("could not follow the renamed subtitle of instance %d: %w", l.inst, err)
		}
		moved := *l.records[m.from]
		moved.Name, moved.Identity = m.to, m.at
		delete(l.records, m.from)
		l.records[m.to] = &moved
		w.log.Info("subtitle.file.renamed", "detail", "a managed subtitle was renamed outside subflux; its record follows it", "instance_id", l.inst)
	}
	return nil
}

// reconcile takes the path leases of drop's records, then drops them.
func (w *Writer) reconcile(ctx context.Context, l *listing, drop []*statedb.FileRecord) error {
	if len(drop) == 0 {
		return nil
	}
	rels := make([]string, 0, len(drop))
	for _, rec := range drop {
		rels = append(rels, filepath.Join(l.dirRel, rec.Name))
	}
	unlock, err := w.lockPaths(ctx, l.b.state.path, rels...)
	if err != nil {
		return err
	}
	defer unlock()
	return w.dropRecords(ctx, l, drop)
}

// dropRecords drops each record of drop, whose path leases the caller
// holds: BeginDelete and EndDelete landed, the file having been removed or
// changed outside subflux. Under a preserved root every record is kept
// until a join answers, and under a held key until it is reclaimed.
func (w *Writer) dropRecords(ctx context.Context, l *listing, drop []*statedb.FileRecord) error {
	for _, rec := range drop {
		err := w.store.BeginDelete(ctx, l.b.video, l.inst, rec.Name, rec.Identity.SHA256)
		if kept(err) {
			return nil
		}
		if err != nil {
			return errtext.Errorf("could not reconcile the subtitle of instance %d: %w", l.inst, err)
		}
		if err := w.fs.End(ctx, statedb.Delete, l.inst, rec.Name, true); err != nil {
			return errtext.Errorf("could not reconcile the subtitle of instance %d: %w", l.inst, err)
		}
		w.log.Info("subtitle.file.gone", "detail", "a managed subtitle was removed or changed outside subflux; its record is dropped", "instance_id", l.inst)
	}
	return nil
}

// kept is whether err refuses a record change because the instance's
// records stay as they are: its root is preserved or its key held.
func kept(err error) bool {
	return errors.Is(err, ErrOrderUnavailable) || errors.Is(err, statedb.ErrKeyHeld)
}

// pendingNames are the names of inst a pending intent holds.
func (w *Writer) pendingNames(ctx context.Context, inst statedb.InstanceID) (map[string]bool, error) {
	intents, err := w.store.PendingWrites(ctx)
	if err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for i := range intents {
		if intents[i].Inst == inst {
			names[intents[i].Name] = true
		}
	}
	return names, nil
}
