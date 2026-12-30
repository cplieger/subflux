package mediawrite

import (
	"context"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/subtitlefile"
)

// Correct gives ref's file the name that Found.Better holds, never in the place of
// another file, and answers it: ErrNameContended when that name is taken. The bytes stay. A record
// follows its file when the folder is read next, as after any rename, so a crash in
// between loses nothing.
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
	name, ok := subtitlefile.Corrected(t.l.stem, t.name)
	switch {
	case !ok:
		return "", ErrNameFine
	case t.l.pending[name]:
		return "", errtext.Errorf("%w: the better name of a subtitle of instance %d", ErrPathPending, ref.inst)
	}
	s := staged{l: t.l, name: name}
	if err := w.openStaged(&s); err != nil {
		return "", w.refused(ref.inst, err)
	}
	defer s.close()
	if err := w.publish(&s, t.name); err != nil {
		return "", w.refused(ref.inst, w.writeErr(ctx, t.b, err))
	}
	if err := w.fs.FsyncDir(s.dirFile); err != nil {
		return "", w.refused(ref.inst, err)
	}
	return name, nil
}
