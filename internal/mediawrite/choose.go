package mediawrite

import (
	"context"
	"slices"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/statedb"
)

// Choose ends what Inventory.Unclear lists: the record of ref goes to the file to, one of
// its CouldBe, or with to "" to none of them, and every file is the user's then. Anything
// else than what the caller saw is ErrExpectation.
func (w *Writer) Choose(ctx context.Context, ref FileRef, expect Expectation, to string) (err error) {
	defer func() { err = told(err) }()
	t, err := w.acquire(ctx, ref)
	if err != nil {
		return w.refused(ref.inst, err)
	}
	defer t.release()
	if t.rec == nil || expect != expectOf(t.rec) {
		return errtext.Errorf("%w: the record has changed", ErrExpectation)
	}
	if err := w.read(t); err != nil {
		return w.refused(ref.inst, err)
	}
	if t.present && t.sum == t.rec.Identity.SHA256 {
		return errtext.Errorf("%w: the subtitle is under its own name again", ErrExpectation)
	}
	ctx = context.WithoutCancel(ctx)
	if to == "" {
		err := w.store.BeginDelete(ctx, t.b.video, ref.inst, t.name, t.rec.Identity.SHA256)
		if err == nil {
			err = w.fs.End(ctx, statedb.Delete, ref.inst, t.name, true)
		}
		return w.refused(ref.inst, err)
	}
	h := t.l.holders(w, t.rec)
	i := slices.IndexFunc(h.entries, func(e holder) bool { return e.name == to })
	if i < 0 {
		return errtext.Errorf("%w: the chosen file is not the subtitle", ErrExpectation)
	}
	return w.refused(ref.inst, w.store.MoveRecord(ctx, t.b.video, ref.inst, t.name, to, h.entries[i].at))
}
