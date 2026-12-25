// Package disk changes the subtitle files beside videos, and nothing else.
//
// Each change is a store.Plan: it is written down with its text before a file is
// touched, and carried out by one function that can be run again from any point.
// So a kill, a full disk or a folder that goes away leaves a plan that waits, and
// Settle finishes it. A file somebody else wrote or changed is never replaced and
// never removed.
package disk

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/cplieger/go/core/filesafe"
	"github.com/cplieger/subflux/internal/store"
)

// MaxText is the largest subtitle that is read or written.
const MaxText = 16 << 20

var (
	// ErrAway is a media folder that is not there now: not mounted, empty, or
	// none of the settings. Nothing is concluded from it.
	ErrAway = errors.New("the media folder is not there")
	// ErrVideoGone is a folder that is there and does not hold the video.
	ErrVideoGone = errors.New("the video is not in its folder")
	// ErrOtherVideo is a video that is not the version the change was made for.
	ErrOtherVideo = errors.New("the video was replaced")
	// ErrChanged is a subtitle that is not what the caller saw.
	ErrChanged = errors.New("the subtitle was changed or removed")
	// ErrTaken is a name another program took first.
	ErrTaken = errors.New("another file took the name")
	// ErrWaits is a change that is written down and not done yet. It is done as
	// soon as the disk allows; the cause is in the error too.
	ErrWaits = errors.New("the change waits")
)

// Disk is the media folders. Make it with New.
type Disk struct {
	store   *store.Store
	folders func() []string
	log     *slog.Logger
	step    func(string) // a kill can fall here; tests use it
	busy    map[string]*sync.Mutex
	mu      sync.Mutex
}

// New is the disk behind st. folders gives the media folders as they are set now.
func New(st *store.Store, folders func() []string, log *slog.Logger) *Disk {
	return &Disk{store: st, folders: folders, log: log, step: func(string) {}, busy: map[string]*sync.Mutex{}}
}

// alone waits until nobody else works in folder.
func (d *Disk) alone(folder string) (done func()) {
	d.mu.Lock()
	m := d.busy[folder]
	if m == nil {
		m = &sync.Mutex{}
		d.busy[folder] = m
	}
	d.mu.Unlock()
	m.Lock()
	return m.Unlock
}

// place is an opened folder with a video.
type place struct {
	*filesafe.Dir
	root *os.Root // the folder itself
}

func (p *place) close() { _ = p.root.Close() }

// open opens the folder of video, inside the media folder it lies in. A link that
// leads out of that is not followed. It is ErrAway while the media folder, or one
// between, seems not to be mounted.
func (d *Disk) open(video string) (*place, error) {
	media, rel := d.mediaOf(video)
	if media == "" {
		return nil, fmt.Errorf("%w: it is none of the settings", ErrAway)
	}
	top, err := os.OpenRoot(media)
	if err != nil {
		return nil, away(err)
	}
	defer top.Close()
	if empty := lists(top); empty != nil {
		return nil, empty
	}
	folder := filepath.Dir(rel)
	root, err := top.OpenRoot(folder)
	if err == nil {
		if empty := lists(root); empty != nil {
			_ = root.Close()
			return nil, empty
		}
		return &place{Dir: filesafe.In(root), root: root}, nil
	}
	if !missing(err) {
		return nil, away(err)
	}
	// The folder is gone, or a second disk below the media folder is: then the
	// nearest folder that is there is empty.
	for folder != "." {
		folder = filepath.Dir(folder)
		above, err := top.OpenRoot(folder)
		if missing(err) {
			continue
		}
		if err != nil {
			return nil, away(err)
		}
		err = lists(above)
		_ = above.Close()
		if err != nil {
			return nil, err
		}
		break
	}
	return nil, ErrVideoGone
}

// mediaOf is the media folder path lies in, the deepest if they are nested, and
// the path below it.
func (d *Disk) mediaOf(path string) (media, rel string) {
	for _, f := range d.folders() {
		f = filepath.Clean(f)
		r, err := filepath.Rel(f, path)
		if err == nil && filepath.IsLocal(r) && r != "." && len(f) > len(media) {
			media, rel = f, r
		}
	}
	return media, rel
}

func lists(root *os.Root) error {
	f, err := root.Open(".")
	if err != nil {
		return away(err)
	}
	defer f.Close()
	names, err := f.Readdirnames(1)
	switch {
	case len(names) > 0:
		return nil
	case errors.Is(err, io.EOF):
		return fmt.Errorf("%w: it is empty, like a disk that is not mounted", ErrAway)
	}
	return away(err)
}

func missing(err error) bool {
	return errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ENOTDIR)
}

// away is a folder that cannot be opened, without its path.
func away(err error) error {
	return fmt.Errorf("%w: %w", ErrAway, plain(err))
}

// plain is err without the paths in it, since logs are shown to strangers.
func plain(err error) error {
	if p, ok := errors.AsType[*fs.PathError](err); ok {
		return fmt.Errorf("%s: %w", p.Op, p.Err)
	}
	if l, ok := errors.AsType[*os.LinkError](err); ok {
		return fmt.Errorf("%s: %w", l.Op, l.Err)
	}
	return err
}

// version is the video at path as the disk has it.
func (p *place) version(video string) (store.Version, fs.FileMode, error) {
	info, err := p.root.Stat(filepath.Base(video))
	if missing(err) {
		return store.Version{}, 0, ErrVideoGone
	}
	if err != nil {
		return store.Version{}, 0, plain(err)
	}
	return store.Version{Size: info.Size(), Modified: info.ModTime()}, info.Mode().Perm(), nil
}

// Away are the media folders that are not there now, or are empty.
func (d *Disk) Away() []string {
	var out []string
	for _, f := range d.folders() {
		root, err := os.OpenRoot(f)
		if err == nil {
			err = lists(root)
			_ = root.Close()
		}
		if err != nil {
			out = append(out, f)
		}
	}
	return out
}

// VersionOf reads which version of video lies on the disk.
func (d *Disk) VersionOf(video string) (store.Version, error) {
	p, err := d.open(video)
	if err != nil {
		return store.Version{}, err
	}
	defer p.close()
	v, _, err := p.version(video)
	return v, err
}

// Open opens video for reading. The caller closes it.
func (d *Disk) Open(video string) (*os.File, store.Version, error) {
	p, err := d.open(video)
	if err != nil {
		return nil, store.Version{}, err
	}
	defer p.close()
	f, err := p.root.OpenFile(filepath.Base(video), os.O_RDONLY|syscall.O_NONBLOCK, 0) // a pipe does not hold it up
	if missing(err) {
		return nil, store.Version{}, ErrVideoGone
	}
	if err != nil {
		return nil, store.Version{}, plain(err)
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("it is no regular file")
	}
	if err != nil {
		_ = f.Close()
		return nil, store.Version{}, plain(err)
	}
	return f, store.Version{Size: info.Size(), Modified: info.ModTime()}, nil
}

// CanWrite tries whether a file can be written beside video. Ask before a
// download is paid for.
func (d *Disk) CanWrite(video string) error {
	p, err := d.open(video)
	if err != nil {
		return err
	}
	defer p.close()
	return plain(p.CanWrite())
}

// Read reads the subtitle at path, and the sum by which a later change knows it.
func (d *Disk) Read(path string) (text []byte, sum string, err error) {
	p, err := d.open(path)
	if err != nil {
		return nil, "", err
	}
	defer p.close()
	text, err = p.Read(filepath.Base(path), MaxText)
	if missing(err) {
		return nil, "", ErrChanged
	}
	if err != nil {
		return nil, "", plain(err)
	}
	return text, Sum(text), nil
}

// Sum is how the store knows the content of a file.
func Sum(text []byte) string {
	sum := sha256.Sum256(text)
	return hex.EncodeToString(sum[:])
}

// holding is what lies under a name.
type holding int

const (
	nothing holding = iota
	this            // the content that was asked for
	another
)

// holds looks for the content sum under name. Anything but a regular file of a
// subtitle's size is another.
func (p *place) holds(name, sum string) (holding, error) {
	info, err := p.root.Lstat(name)
	switch {
	case missing(err):
		return nothing, nil
	case err != nil:
		return another, plain(err)
	case !info.Mode().IsRegular() || info.Size() > MaxText:
		return another, nil
	}
	text, err := p.Read(name, MaxText)
	switch {
	case missing(err):
		return nothing, nil
	case err != nil:
		return another, plain(err)
	case Sum(text) == sum:
		return this, nil
	}
	return another, nil
}

func beside(video, path string) bool { return filepath.Dir(video) == filepath.Dir(path) }

func stageOf(p *store.Plan) string { return ".sfx-" + strings.ToLower(p.Token) + ".tmp" }
