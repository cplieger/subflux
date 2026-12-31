package mediawrite

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"syscall"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/subtitlefile"
)

// better is the name Correct gives the file name, "" when every media server reads the
// one it has, or when the file would be another video's under it.
func (l *listing) better(name string) string {
	better, ok := subtitlefile.Corrected(l.stem, name)
	if mine, _ := claim(l.stems, l.stem, better); !ok || !mine {
		return ""
	}
	return better
}

// Correct gives ref's file the name that Found.Better holds and answers it:
// ErrNameContended when another file has it, ErrRenameUnsafe where only a rename that can
// replace one is left. The bytes stay, and a record goes along. A crash before that leaves
// a renamed file, whose record the next List moves.
func (w *Writer) Correct(ctx context.Context, ref FileRef, expect Expectation) (name string, err error) {
	defer func() { err = told(err) }()
	t, err := w.acquire(ctx, ref)
	if err != nil {
		return "", w.refused(ref.inst, err)
	}
	defer t.release()
	if err := w.confirm(ctx, t, expect); err != nil {
		return "", w.refused(ref.inst, err)
	}
	name = t.l.better(t.name)
	switch {
	case name == "":
		return "", ErrNameFine
	case t.l.pending[name]:
		return "", errtext.Errorf("%w: the better name of a subtitle of instance %d", ErrPathPending, ref.inst)
	}
	if err := w.rename(t.l.dir, t.name, name); err != nil {
		return "", w.refused(ref.inst, w.writeErr(ctx, t.b, err))
	}
	if t.rec == nil {
		return name, nil
	}
	at := statedb.Identity{Size: t.info.Size(), MtimeNs: t.info.ModTime().UnixNano(), SHA256: t.sum}
	return name, w.store.MoveRecord(context.WithoutCancel(ctx), t.b.video, ref.inst, t.name, name, at)
}

// rename moves from to to inside dir and never replaces a file: in one step, or by a
// hard link and the removal of the old name. A crash between those two leaves both names
// for one file, which the next call takes for its own.
func (w *Writer) rename(dir *os.Root, from, to string) error {
	d, err := w.fs.Open(dir, ".")
	if err != nil {
		return err
	}
	defer d.Close()
	err = w.fs.RenameNoReplace(d, from, to)
	if isErrno(err, syscall.EINVAL, syscall.ENOSYS, syscall.EOPNOTSUPP, syscall.ENOTSUP) {
		err = w.fs.Link(dir, from, to)
		switch {
		case isErrno(err, syscall.EPERM, syscall.EOPNOTSUPP, syscall.ENOTSUP, syscall.EXDEV):
			return ErrRenameUnsafe
		case err == nil, errors.Is(err, fs.ErrExist) && w.oneFile(dir, from, to):
			err = w.fs.Remove(dir, from)
		}
	}
	switch {
	case errors.Is(err, fs.ErrExist):
		return errtext.Errorf("%w: %w", ErrNameContended, err)
	case err != nil:
		return err
	}
	return w.fs.FsyncDir(d)
}

func (w *Writer) oneFile(dir *os.Root, a, b string) bool {
	x, errA := w.fs.Lstat(dir, a)
	y, errB := w.fs.Lstat(dir, b)
	return errA == nil && errB == nil && os.SameFile(x, y)
}
