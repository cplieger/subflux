package mediawrite

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

var (
	errRelativeRoot = errtext.New("not an absolute path")
	errEmptyRoot    = errtext.New("the directory is empty; the share may not be mounted")
	errNothingYet   = errtext.New("the directory is empty or missing, and no source lists a video in it")
	errNotDir       = errtext.New("not a directory")
	errNotMounted   = errtext.New("no such folder is mounted; mount it, or correct the path mapping of its source")
	errOverdue      = errtext.Errorf("no answer within %s; the mount may be hung", rootProbeTimeout)
)

// probeRun is one probe of a root. settled closes at its result or when it
// turns overdue, whichever is first; ok is set before it closes.
type probeRun struct {
	settled chan struct{}
	write   bool
	done    bool // settled has closed
	ok      bool
}

// probeResult is what one probe found: a fresh handle, the borrowed one
// still current, or the error that makes the root unavailable.
type probeResult struct {
	err  error
	root *os.Root
	info fs.FileInfo
}

// startProbeLocked starts rs's probe, writing when write is set; the caller
// checked that none is outstanding and that Run has not ended. The probe
// outlives ctx's cancellation, so a shutdown never reads as an unavailable
// root, and Run's end waits for it.
func (w *Writer) startProbeLocked(ctx context.Context, rs *rootState, write bool) *probeRun {
	r := &probeRun{settled: make(chan struct{}), write: write}
	rs.probe = r
	cur := rs.cur
	if cur != nil {
		cur.borrows++
	}
	fired := make(chan struct{})
	overdue := time.AfterFunc(rootProbeTimeout, func() {
		defer close(fired)
		w.fs.Pause("overdue")
		w.overdue(rs, r)
	})
	detached := context.WithoutCancel(ctx)
	log := w.log.With(rs.logAttrsLocked()...)
	w.goRootLocked(&w.rootCalls, rs.path, func() {
		pctx, cancel := context.WithTimeout(detached, rootProbeTimeout)
		defer cancel()
		res := w.probeRoot(pctx, rs, cur, write, log)
		stopped := overdue.Stop()
		w.finishProbe(rs, r, cur, res)
		// A fired timer's callback may still be running; waiting for it
		// keeps it inside what Run's end joins.
		if !stopped {
			<-fired
		}
		if res.err == nil {
			tctx, tcancel := context.WithTimeout(detached, rootProbeTimeout)
			defer tcancel()
			w.tryFolders(tctx, rs.path, log)
		}
	})
	return r
}

// probeRoot reads the root through cur while the path still names the
// directory cur holds, else through a fresh handle: the root must be a
// directory listing an entry, and with write it must take a write, logging
// through log.
func (w *Writer) probeRoot(ctx context.Context, rs *rootState, cur *rootHandle, write bool, log *slog.Logger) probeResult {
	path := rs.path
	info, err := w.isFolder(path)
	if isErrno(err, syscall.ENOENT, syscall.ENOTDIR) && !w.expected(ctx, path) {
		err = errNothingYet
	}
	if err != nil {
		return probeResult{err: err}
	}
	res := probeResult{info: info}
	var root *os.Root
	if cur != nil && os.SameFile(cur.info, info) {
		root = cur.root
	} else {
		if root, err = w.fs.OpenRoot(path); err != nil {
			return probeResult{err: err}
		}
		res.root = root
	}
	err = w.listsEntry(root)
	if errors.Is(err, errEmptyRoot) && !w.expected(ctx, path) {
		err = errNothingYet
	}
	if err != nil {
		return res.failed(err)
	}
	if write {
		if err := w.fs.ProbeWrite(ctx, root, log); err != nil {
			return res.failed(err)
		}
	}
	return res
}

func (w *Writer) isFolder(path string) (fs.FileInfo, error) {
	if !filepath.IsAbs(path) {
		return nil, errRelativeRoot
	}
	info, err := w.fs.Stat(path)
	switch {
	case isErrno(err, syscall.ENOENT, syscall.ENOTDIR) && !w.mounted(path):
		return nil, errtext.Errorf("%w: %w", errNotMounted, err)
	case err != nil:
		return nil, err
	case !info.IsDir():
		return nil, errNotDir
	}
	return info, nil
}

// mounted reports whether path, which is not there, lies below a folder that somebody has
// mounted for videos: its nearest folder that is there is on another device than the
// container's own, and is not subflux's.
func (w *Writer) mounted(path string) bool {
	own, err := w.fs.Stat("/")
	if err != nil {
		return false
	}
	for path != "/" {
		path = filepath.Dir(path)
		if info, err := w.fs.Stat(path); err == nil {
			return device(info) != device(own) && path != w.stateDir
		}
	}
	return false
}

func device(info fs.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return st.Dev
	}
	return 0
}

// expected reports whether a source lists videos below the root path, so that an empty one
// or missing one is a share that is away. A new library has none yet, and a folder that a
// source still names may be long gone.
func (w *Writer) expected(ctx context.Context, path string) bool {
	known, err := w.store.VideosBelow(ctx, path)
	return known || err != nil
}

func (res probeResult) failed(err error) probeResult {
	if res.root != nil {
		_ = res.root.Close()
	}
	return probeResult{err: err}
}

func (w *Writer) listsEntry(root *os.Root) error {
	d, err := w.fs.Open(root, ".")
	if err != nil {
		return err
	}
	defer d.Close()
	switch _, err := d.Readdirnames(1); {
	case errors.Is(err, io.EOF):
		return errEmptyRoot
	case err != nil:
		return err
	}
	return nil
}

// finishProbe applies res to rs unless r turned overdue or rs left the
// configuration, in which case a fresh handle is closed unused.
func (w *Writer) finishProbe(rs *rootState, r *probeRun, borrowed *rootHandle, res probeResult) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if borrowed != nil {
		borrowed.releaseLocked()
	}
	if rs.probe == r {
		rs.probe = nil
	}
	if r.done || rs.gone {
		if res.root != nil {
			_ = res.root.Close()
		}
		r.settleLocked(false)
		return
	}
	if res.err != nil {
		w.unavailableLocked(rs, res.err)
		r.settleLocked(false)
	} else {
		w.availableLocked(rs, res)
		r.settleLocked(true)
	}
	w.wantRecoveryLocked(rs)
}

// overdue marks rs unavailable when r has not settled by its deadline; r's
// goroutine keeps rs's probe slot until its syscall returns.
func (w *Writer) overdue(rs *rootState, r *probeRun) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if r.done {
		return
	}
	r.settleLocked(false)
	if rs.gone {
		return
	}
	w.unavailableLocked(rs, errOverdue)
	w.wantRecoveryLocked(rs)
}

func (r *probeRun) settleLocked(ok bool) {
	if r.done {
		return
	}
	r.done, r.ok = true, ok
	close(r.settled)
}

// unavailableLocked raises rs's media_root condition, logging cause once
// per outage, since the condition carries no words.
func (w *Writer) unavailableLocked(rs *rootState, cause error) {
	w.unwritable.forgetRoot(rs.path)
	if rs.cur != nil {
		rs.cur.retireLocked()
		rs.cur = nil
	}
	if errors.Is(cause, errNothingYet) { // a new library, or a share whose videos nobody knows yet
		rs.down = false
		w.alerts.Report(status.CodeMediaRoot, rs.id, false, nil)
		return
	}
	if !rs.down {
		rs.down = true
		w.log.Warn("media_root.folder.unavailable", append(rs.logAttrsLocked(), "error", errtext.Line(cause), "", errtext.Detail(cause))...)
	}
	var facts health.Facts
	facts.SetText(status.FactReason, reasonOf(cause))
	w.alerts.Report(status.CodeMediaRoot, rs.id, true, facts)
}

// reasonOf is the word of media_root for cause.
func reasonOf(cause error) health.Text {
	switch {
	case errors.Is(cause, errNotMounted), errors.Is(cause, errRelativeRoot):
		return status.ReasonNotMounted
	case isErrno(cause, syscall.ENOENT, syscall.ENOTDIR), errors.Is(cause, errNotDir):
		return status.ReasonMissing
	case errors.Is(cause, errEmptyRoot):
		return status.ReasonEmpty
	case full(cause):
		return status.ReasonFull
	case denied(cause):
		return status.ReasonDenied
	case errors.Is(cause, errOverdue):
		return status.ReasonSilent
	}
	return status.ReasonFailed
}

func (w *Writer) availableLocked(rs *rootState, res probeResult) {
	if rs.cur == nil {
		rs.recovered = false
	}
	if res.root != nil {
		if rs.cur != nil {
			rs.cur.retireLocked()
		}
		rs.cur = &rootHandle{root: res.root, info: res.info}
	}
	rs.down = false
	w.alerts.Report(status.CodeMediaRoot, rs.id, false, nil)
}

// probeAndWait runs or joins a probe of rs that writes when write is set,
// and reports whether it found the root available; true when ctx ends
// first or Run has ended, since nothing was learnt against the root. A
// probe already outstanding that does not write is waited out first; an
// overdue one still stuck in its syscall answers false at once.
func (w *Writer) probeAndWait(ctx context.Context, rs *rootState, write bool) bool {
	for {
		w.mu.Lock()
		r := rs.probe
		switch {
		case rs.gone, r != nil && r.done:
			w.mu.Unlock()
			return false
		case r == nil && w.closed:
			w.mu.Unlock()
			return true
		case r == nil:
			r = w.startProbeLocked(ctx, rs, write)
		}
		w.mu.Unlock()
		if wait(ctx, r.settled) != nil {
			return true
		}
		if r.write || !write {
			return r.ok
		}
	}
}

// Away reports whether the media root of inst's video is unavailable now, which
// it asks the root itself: the last probe may be minutes old.
func (w *Writer) Away(ctx context.Context, inst statedb.InstanceID) bool {
	in, err := w.instance(ctx, inst)
	if err != nil {
		return false
	}
	b, err := w.borrow(ctx, &in)
	if err != nil {
		return errors.Is(err, ErrRootUnavailable)
	}
	defer b.release()
	return !w.probeAndWait(ctx, b.state, false)
}

// writeErr classifies err from a write under b's root: EROFS or EACCES runs
// the write probe, and only a failing probe makes it the root's fault.
func (w *Writer) writeErr(ctx context.Context, b *borrowed, err error) error {
	if !denied(err) {
		return err
	}
	if w.probeAndWait(ctx, b.state, true) {
		return err
	}
	return errtext.Errorf("%w: %w", ErrRootUnavailable, err)
}
