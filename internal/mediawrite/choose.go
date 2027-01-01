package mediawrite

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"slices"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/statedb"
)

// Choose ends what Inventory.Unclear lists: the record of ref goes to the file to, one of
// its CouldBe, or with to "" to none of them. Every file is the user's then, so no other
// record of the same text may take one either. Anything else than what the caller saw is
// ErrExpectation.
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
		return w.refused(ref.inst, w.disown(ctx, t.l, t.rec.Identity.SHA256))
	}
	h := t.l.holders(w, t.rec)
	i := slices.IndexFunc(h.entries, func(e holder) bool { return e.name == to })
	if i < 0 {
		return errtext.Errorf("%w: the chosen file is not the subtitle", ErrExpectation)
	}
	if sum, _, err := w.hashFile(t.l.dir, to); err != nil || sum != t.rec.Identity.SHA256 { // holders may go by an earlier read
		return errtext.Errorf("%w: the chosen file has changed", ErrExpectation)
	}
	return w.refused(ref.inst, w.store.MoveRecord(ctx, t.b.video, ref.inst, t.name, to, h.entries[i].at))
}

// disown ends each record of l with the text of sum whose own name does not hold it.
func (w *Writer) disown(ctx context.Context, l *listing, sum [32]byte) error {
	for _, name := range slices.Sorted(maps.Keys(l.records)) {
		if l.records[name].Identity.SHA256 != sum {
			continue
		}
		at, _, err := w.hashFile(l.dir, name)
		switch {
		case err == nil && at == sum:
			continue
		case err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, errTooLarge):
			return errtext.Errorf("could not read a subtitle of the same text: %w", err)
		}
		if err := w.store.BeginDelete(ctx, l.b.video, l.inst, name, sum); err != nil {
			return err
		}
		if err := w.fs.End(ctx, statedb.Delete, l.inst, name, true); err != nil {
			return err
		}
	}
	return nil
}
