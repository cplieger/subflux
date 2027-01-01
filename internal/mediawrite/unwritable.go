package mediawrite

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// unwritableSize bounds the unwritable-directory memory: a dropped directory costs
// one provider pass to learn again.
const unwritableSize = 4096

// dirKey is a video directory: a root-relative path under one root.
type dirKey struct{ root, dir string }

func denied(err error) bool {
	return errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EROFS)
}

func full(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)
}

type unwritableEntry struct {
	// waiting are the videos whose search was held back for it.
	waiting map[statedb.InstanceID]bool
	seq     uint64 // record order, so eviction never ties on a coarse clock
}

// unwritableDirs remembers the directories whose stage creation was refused
// while their root took the write probe, so automatic passes stop spending
// provider quota on a folder no write can land in. It lives in memory, so a
// restart clears it. alerts hears of each change under mu, in order.
type unwritableDirs struct {
	alerts Alerts
	dirs   map[dirKey]*unwritableEntry
	seq    uint64
	mu     sync.Mutex
}

func newUnwritableDirs(alerts Alerts) *unwritableDirs {
	return &unwritableDirs{alerts: alerts, dirs: map[dirKey]*unwritableEntry{}}
}

// record remembers that k refused a file for insts, dropping the oldest entry past
// unwritableSize; false when k was remembered already.
func (u *unwritableDirs) record(k dirKey, insts ...statedb.InstanceID) (fresh bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.seq++
	e := u.dirs[k]
	if e == nil {
		e, fresh = &unwritableEntry{waiting: map[statedb.InstanceID]bool{}}, true
		u.dirs[k] = e
	}
	e.seq = u.seq
	for _, inst := range insts {
		e.waiting[inst] = true
	}
	if len(u.dirs) > unwritableSize {
		delete(u.dirs, slices.MinFunc(slices.Collect(maps.Keys(u.dirs)), func(a, b dirKey) int { return cmp.Compare(u.dirs[a].seq, u.dirs[b].seq) }))
	}
	u.tellLocked()
	return fresh
}

// holds reports whether k is remembered; inst waits for it then.
func (u *unwritableDirs) holds(k dirKey, inst statedb.InstanceID) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	e := u.dirs[k]
	if e == nil {
		return false
	}
	e.waiting[inst] = true
	return true
}

// always is a seq past every refusal's.
const always = math.MaxUint64

// forget drops k, unless it refused a file again after seq, and answers the videos
// that waited for it; false when nothing was dropped.
func (u *unwritableDirs) forget(k dirKey, seq uint64) ([]statedb.InstanceID, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	e := u.dirs[k]
	if e == nil || e.seq > seq {
		return nil, false
	}
	delete(u.dirs, k)
	u.tellLocked()
	return slices.Sorted(maps.Keys(e.waiting)), true
}

// forgetRoot drops every directory under root.
func (u *unwritableDirs) forgetRoot(root string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	n := len(u.dirs)
	maps.DeleteFunc(u.dirs, func(k dirKey, _ *unwritableEntry) bool { return k.root == root })
	if len(u.dirs) != n {
		u.tellLocked()
	}
}

// of are the directories under root, and the seq of the newest refusal.
func (u *unwritableDirs) of(root string) (out []dirKey, seq uint64) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for k := range u.dirs {
		if k.root == root {
			out = append(out, k)
		}
	}
	return out, u.seq
}

// tellLocked names the folder that is first by its path, so the condition holds still
// while others come and go.
func (u *unwritableDirs) tellLocked() {
	if len(u.dirs) == 0 {
		u.alerts.Report(status.CodeMediaFolder, "", false, nil)
		return
	}
	first := ""
	for k := range u.dirs {
		if p := filepath.Join(k.root, k.dir); first == "" || p < first {
			first = p
		}
	}
	var f health.Facts
	f.SetText(status.FactFolder, health.Text(first))
	f.SetNumber(status.FactOtherCount, float64(len(u.dirs)-1))
	u.alerts.Report(status.CodeMediaFolder, "", true, f)
}

// refusedBy notes that the folder k refused s's stage with err.
func (w *Writer) refusedBy(k dirKey, s *staged, err error) {
	if w.unwritable.record(k, s.l.inst) {
		w.log.Error("write.folder.refused", "detail", "no subtitle can be saved in the folder of this video; subflux tries it again every 5 minutes",
			"instance_id", s.l.inst, "error", errtext.Line(err), "", errtext.Detail(err))
	}
}

// takesAgain has the videos that waited for the folder k searched, which has taken a
// file after the refusal seq. While they cannot be queued, the folder counts as
// refusing, so the next look tries again.
func (w *Writer) takesAgain(ctx context.Context, k dirKey, seq uint64) {
	insts, was := w.unwritable.forget(k, seq)
	if !was {
		return
	}
	if err := w.store.EnqueueWork(context.WithoutCancel(ctx), insts, statedb.Scan); err != nil {
		w.unwritable.record(k, insts...)
		w.log.Warn("write.folder.unqueued", "detail", "the folder takes files again, but its videos could not be queued for a search", "error", errtext.Line(err), "", errtext.Detail(err))
		return
	}
	w.log.Info("write.folder.recovered", "videos", len(insts))
}

// tryFolders writes into each folder under root that has refused a file.
func (w *Writer) tryFolders(ctx context.Context, path string, log *slog.Logger) {
	folders, seq := w.unwritable.of(path)
	if len(folders) == 0 {
		return
	}
	root, err := w.fs.OpenRoot(path)
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()
	for _, k := range folders {
		if ctx.Err() == nil && w.takesFiles(ctx, root, k.dir, log) {
			w.takesAgain(ctx, k, seq)
		}
	}
}

// takesFiles reports whether dir takes a file or is no longer there.
func (w *Writer) takesFiles(ctx context.Context, root *os.Root, dir string, log *slog.Logger) bool {
	d, err := w.fs.OpenDir(root, dir)
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	defer func() { _ = d.Close() }()
	return w.fs.ProbeWrite(ctx, d, log) == nil
}
