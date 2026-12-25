package disk

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cplieger/subflux/internal/store"
	"github.com/cplieger/subflux/internal/subtitleext"
	"github.com/cplieger/subflux/internal/subtitlefile"
	"golang.org/x/text/unicode/norm"
)

// Folder is what Look found in one.
type Folder struct {
	Videos map[string]*Beside // by path
	names  map[string]bool    // everything that lies there, by plainName
}

// Beside is what lies beside one video.
type Beside struct {
	Version store.Version
	Files   []Found
	// Lost are subtitles of ours that are not where they were, while it is not
	// certain where they are.
	Lost []store.Subtitle
	// Shared says that another video here has the same name up to its extension,
	// so that no subtitle can be for only one of them.
	Shared bool
}

// Found is one subtitle file. For one of ours the record says what it is, for
// another its name does; then an empty Lang is a name that does not say it.
type Found struct {
	Modified time.Time
	Ours     *store.Subtitle
	store.Speech
	Path  string
	Size  int64
	Maybe bool // it may be the one of ours that is lost
	Waits bool // a change of it waits
}

// Words of the history for a subtitle of ours that Look forgot.
const (
	lookRemoved = "removed_by_other"
	lookChanged = "changed_by_other"
)

// Look reads which subtitles lie beside the videos in folder and brings our
// records up to that. A record follows its file when it is certain which file
// that is, is marked lost when it is not, and is forgotten when the video is
// there and the subtitle is gone or somebody changed it. No file is touched.
func (d *Disk) Look(ctx context.Context, folder string) (*Folder, error) {
	folder = filepath.Clean(folder)
	defer d.alone(folder)()
	records, err := d.store.SubtitlesIn(ctx, folder)
	if err != nil {
		return nil, err
	}
	at, err := d.open(filepath.Join(folder, "any"))
	if errors.Is(err, ErrVideoGone) {
		return nil, errors.Join(err, d.loseAll(ctx, records))
	}
	if err != nil {
		return nil, err
	}
	defer at.close()
	l := &look{Disk: d, at: at, folder: folder, files: map[string]*file{}, videos: map[string]*Beside{}, names: map[string]bool{}, waits: map[string]bool{}}
	return l.all(ctx, records)
}

// loseAll marks records whose folder is gone.
func (d *Disk) loseAll(ctx context.Context, records []store.Subtitle) error {
	for i := range records {
		if err := d.lose(ctx, &records[i]); err != nil {
			return err
		}
	}
	return nil
}

func (d *Disk) lose(ctx context.Context, sub *store.Subtitle) error {
	if sub.Lost {
		return nil
	}
	return unlessMoved(d.store.Follow(ctx, store.Followed{From: mustOf(sub)}))
}

func mustOf(sub *store.Subtitle) store.Must {
	return store.Must{Path: sub.Path, SHA256: sub.SHA256}
}

// unlessMoved is nil for a record that something else changes or has changed: the
// next look sees what came of it.
func unlessMoved(err error) error {
	if errors.Is(err, store.ErrBusy) || errors.Is(err, store.ErrNotOurs) {
		return nil
	}
	return err
}

type look struct {
	*Disk
	at     *place
	files  map[string]*file // the subtitles, by name
	videos map[string]*Beside
	names  map[string]bool
	waits  map[string]bool // paths a change that has not ended is for
	// unsure says that a file went while the folder was read, or that a change
	// waits for one: then none is gone for certain.
	unsure bool
	left   bool // a temporary file is there
	moves  []store.Followed
	folder string
	stems  []string // of the videos, by plainStem, each once
	lost   []store.Subtitle
}

// file is a subtitle in the folder.
type file struct {
	Found
	name    string
	stem    string // of its video, by plainStem, empty for none
	sum     string // once read
	claims  int    // how many records it may be
	unread  bool   // it could not be read
	regular bool
}

func (l *look) all(ctx context.Context, records []store.Subtitle) (*Folder, error) {
	if err := errors.Join(l.reserve(ctx), l.list()); err != nil {
		return nil, err
	}
	l.sweep()
	missing := l.recognise(records)
	if err := errors.Join(l.seek(ctx, missing), l.adopt(ctx), l.move(ctx)); err != nil {
		return nil, err
	}
	return l.result(), nil
}

// plainName is name for a comparison: é is one sign or two, depending on the
// machine that wrote it.
func plainName(name string) string { return norm.NFC.String(name) }

func plainStem(video string) string { return plainName(subtitlefile.Stem(filepath.Base(video))) }

// reserve notes the paths that changes wait for.
func (l *look) reserve(ctx context.Context) error {
	plans, err := l.store.Plans(ctx)
	if err != nil {
		return err
	}
	for i := range plans {
		l.waits[plans[i].Path] = true
		for _, m := range plans[i].Removes {
			l.waits[m.Path] = true
		}
	}
	return nil
}

func (l *look) list() error {
	dir, err := l.at.root.Open(".")
	if err != nil {
		return away(err)
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return away(err)
	}
	if len(entries) == 0 {
		return fmt.Errorf("%w: its folder is empty now", ErrAway)
	}
	stems := map[string]*Beside{}
	for _, e := range entries {
		if err := l.entry(e, stems); err != nil {
			return err
		}
	}
	l.stems = slices.Collect(maps.Keys(stems))
	for name, f := range l.files {
		if stem, ok := subtitlefile.Owner(l.stems, plainName(name)); ok {
			f.stem = stem
		}
	}
	return nil
}

func (l *look) entry(e fs.DirEntry, stems map[string]*Beside) error {
	name := e.Name()
	l.names[strings.ToLower(plainName(name))] = true
	switch {
	case e.IsDir():
	case subtitlefile.IsVideo(name):
		return l.video(name, stems)
	case subtitleext.OnDisk(name):
		return l.subtitle(name)
	case strings.HasSuffix(name, ".tmp"):
		l.left = true
	}
	return nil
}

// sweep removes what a kill in the middle of a write left.
func (l *look) sweep() {
	if !l.left {
		return
	}
	if err := l.at.Sweep(time.Hour); err != nil {
		l.log.Warn("a file that a kill left could not be removed", "error", plain(err))
	}
}

func (l *look) video(name string, stems map[string]*Beside) error {
	path := filepath.Join(l.folder, name)
	v, _, err := l.at.version(path)
	if errors.Is(err, ErrVideoGone) {
		return nil
	}
	if err != nil {
		return err
	}
	b := &Beside{Version: v}
	if twin := stems[plainStem(name)]; twin != nil {
		b.Shared, twin.Shared = true, true
	}
	stems[plainStem(name)], l.videos[path] = b, b
	return nil
}

func (l *look) subtitle(name string) error {
	info, err := l.at.root.Lstat(name)
	if missing(err) {
		l.unsure = true
		return nil
	}
	if err != nil {
		return plain(err)
	}
	path := filepath.Join(l.folder, name)
	f := &file{name: name, regular: info.Mode().IsRegular()}
	f.Path, f.Size, f.Modified, f.Waits = path, info.Size(), info.ModTime(), l.waits[path]
	l.files[name] = f
	l.unsure = l.unsure || f.Waits
	return nil
}

// answer is whether a file holds the content of a record.
type answer int

const (
	no answer = iota
	yes
	maybe // it has the size and cannot be read
)

func (l *look) is(f *file, sub *store.Subtitle) answer {
	if !f.regular || f.Size != sub.Size || f.Size > MaxText {
		return no
	}
	if f.sum == "" && !f.unread {
		text, err := l.at.Read(f.name, MaxText)
		f.sum, f.unread = Sum(text), err != nil
	}
	switch {
	case f.unread:
		return maybe
	case f.sum == sub.SHA256:
		return yes
	}
	return no
}

// stands is is for the file under the record's own name, which is read only when
// it is not as it was.
func (l *look) stands(f *file, sub *store.Subtitle) answer {
	switch {
	case f == nil:
		return no
	case f.Waits: // half a change
		return maybe
	case f.regular && f.Size == sub.Size && f.Modified.Equal(sub.Modified) && !sub.Lost:
		return yes
	}
	return l.is(f, sub)
}

// recognise gives each file its record and returns the records without a file.
func (l *look) recognise(records []store.Subtitle) (missing []*store.Subtitle) {
	for i := range records {
		sub := &records[i]
		f := l.files[filepath.Base(sub.Path)]
		switch l.stands(f, sub) {
		case yes:
			l.follow(sub, f)
		case maybe:
			f.Ours = sub
		case no:
			if !l.waits[sub.Path] {
				missing = append(missing, sub)
			}
		}
	}
	return missing
}

// follow brings sub to f, which holds its content. It is stored by move.
func (l *look) follow(sub *store.Subtitle, f *file) {
	video := l.videoOf(f, sub.Video)
	if f.Path == sub.Path && video == sub.Video && !sub.Lost && f.Modified.Equal(sub.Modified) {
		f.Ours = sub
		return
	}
	l.moves = append(l.moves, store.Followed{From: mustOf(sub), To: f.Path, Video: video, Modified: f.Modified, Lost: sub.Lost})
	now := *sub
	now.Path, now.Video, now.Modified, now.Lost = f.Path, video, f.Modified, false
	f.Ours = &now
}

// move stores what follow found, all at once, since two files can have changed
// names. If one of them cannot move, each that can does.
func (l *look) move(ctx context.Context) error {
	if len(l.moves) == 0 {
		return nil
	}
	err := l.store.Follow(ctx, l.moves...)
	if err == nil || unlessMoved(err) != nil {
		return err
	}
	for _, m := range l.moves {
		if err := unlessMoved(l.store.Follow(ctx, m)); err != nil {
			return err
		}
	}
	return nil
}

// videoOf is the video f is beside: the one it had while that can be, since two
// can have one name up to the extension.
func (l *look) videoOf(f *file, had string) string {
	if f.stem == "" || l.videos[had] != nil && plainStem(had) == f.stem {
		return had
	}
	for _, path := range slices.Sorted(maps.Keys(l.videos)) {
		if plainStem(path) == f.stem {
			return path
		}
	}
	return had
}

// seek looks for the records without a file among the files without a record.
func (l *look) seek(ctx context.Context, missing []*store.Subtitle) error {
	found := l.candidates(missing)
	for i, sub := range missing {
		var err error
		switch f := found[i].certain(); {
		case f != nil:
			l.follow(sub, f)
		case len(found[i]) == 0 && !l.unsure && l.videos[sub.Video] != nil:
			what := lookRemoved
			if l.files[filepath.Base(sub.Path)] != nil {
				what = lookChanged
			}
			err = unlessMoved(l.store.Forget(ctx, mustOf(sub), what))
		default:
			found[i].mark()
			l.lost = append(l.lost, *sub)
			err = l.lose(ctx, sub)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// candidates are files that may all be one record's.
type candidates []*file

// certain is the one file it is, nil if that cannot be said.
func (c candidates) certain() *file {
	if len(c) == 1 && c[0].stem != "" && !c[0].unread && c[0].claims == 1 {
		return c[0]
	}
	return nil
}

func (c candidates) mark() {
	for _, f := range c {
		f.Maybe = true
	}
}

// candidates are, for each of subs, the files without a record that it may be.
func (l *look) candidates(subs []*store.Subtitle) []candidates {
	found := make([]candidates, len(subs))
	for _, f := range l.files {
		f.claims = 0
		if f.Ours != nil || f.Waits || f.Maybe {
			continue
		}
		for i, sub := range subs {
			if l.is(f, sub) != no {
				found[i] = append(found[i], f)
				f.claims++
			}
		}
	}
	return found
}

// adopt takes in what was lost in another folder and lies here now.
func (l *look) adopt(ctx context.Context) error {
	lost, err := l.store.LostSubtitles(ctx)
	if err != nil {
		return err
	}
	var from []*store.Subtitle
	for i := range lost {
		if filepath.Dir(lost[i].Path) != l.folder {
			from = append(from, &lost[i])
		}
	}
	for i, found := range l.candidates(from) {
		if len(found) == 0 || !l.gone(from[i]) {
			continue
		}
		f := found.certain()
		if f == nil {
			found.mark()
			continue
		}
		l.follow(from[i], f)
	}
	return nil
}

// gone reports whether the file of sub, in another folder, is certainly not there.
func (l *look) gone(sub *store.Subtitle) bool {
	at, err := l.open(sub.Path)
	if err != nil {
		return errors.Is(err, ErrVideoGone)
	}
	defer at.close()
	now, err := at.holds(filepath.Base(sub.Path), sub.SHA256)
	return err == nil && now != this
}

func (l *look) result() *Folder {
	of := map[string][]*file{}
	for _, name := range slices.Sorted(maps.Keys(l.files)) {
		f := l.files[name]
		of[f.stem] = append(of[f.stem], f)
	}
	for path, b := range l.videos {
		stem := plainStem(path)
		for _, f := range of[stem] {
			if f.Ours != nil {
				f.Speech = f.Ours.Speech
			} else if n, ok := subtitlefile.Parse(stem, plainName(f.name)); ok {
				f.Speech = speechOf(n)
			}
			b.Files = append(b.Files, f.Found)
		}
		for i := range l.lost {
			if l.lost[i].Video == path {
				b.Lost = append(b.Lost, l.lost[i])
			}
		}
	}
	return &Folder{Videos: l.videos, names: l.names}
}

// speechOf reads a name. One that says both is for the few lines in another
// language, so forced counts.
func speechOf(n subtitlefile.Name) store.Speech {
	s := store.Speech{Lang: n.Tag.String()}
	switch {
	case n.Flags.Forced:
		s.Kind = "forced"
	case n.Flags.HI:
		s.Kind = "sdh"
	}
	return s
}

// Free is a path beside video for a subtitle called n that nothing had when Look
// was there: without a number, else with the first free one from 2.
func (f *Folder) Free(video string, n subtitlefile.Name) (string, error) {
	for i := 1; i < 100; i++ {
		if n.Ordinal = i; i == 1 {
			n.Ordinal = 0
		}
		name, err := subtitlefile.Build(subtitlefile.Stem(filepath.Base(video)), n)
		if err != nil {
			return "", err
		}
		if !f.names[strings.ToLower(plainName(name))] {
			return filepath.Join(filepath.Dir(video), name), nil
		}
	}
	return "", errors.New("99 subtitles have this name already: " + strconv.Quote(n.Tag.String()))
}
