package search

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/archive"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// UploadFile is a subtitle file or archive a user brings for Item, to serve
// Target's Variant. Upload keeps Bytes until its job ends, so the caller
// must not change them.
type UploadFile struct {
	Bytes   []byte
	Name    string
	Target  language.Tag
	Item    media.Key
	Variant language.Variant
}

// Upload starts a Download job delivering f for inst, numbered, locked and
// Uploaded with no provider (8.7). Before any job it
// refuses ErrInstanceUnknown for an unknown inst or an Item not in it,
// ErrTargetUnconfigured and ErrVariantUnserved for a pair the Item's
// coverage does not list. The job ends as a Download job does, never
// provider_failed, and a refused file leaves the subtitle files untouched.
func (e *Engine) Upload(ctx context.Context, owner int64, inst statedb.InstanceID, f UploadFile) (status.Job, error) {
	if err := e.uploadable(ctx, inst, &f); err != nil {
		return status.Job{}, err
	}
	f.Name, _ = provider.BoundText(f.Name)
	job := status.Job{Kind: status.Download, Owner: owner, Scope: strconv.FormatUint(uint64(inst), 10)}
	j, err := e.begin(ctx, job, nil)
	if err != nil {
		return j, err
	}
	e.queue(ctx, j.ID, inst, "aligning", func(ctx context.Context) (status.Outcome, string) {
		return e.uploadOnce(ctx, owner, inst, &f)
	})
	return j, nil
}

// uploadable answers Upload's refusals of f for inst, nil for none.
func (e *Engine) uploadable(ctx context.Context, inst statedb.InstanceID, f *UploadFile) error {
	in, found, err := e.deps.Store.Instance(ctx, inst)
	if err != nil {
		return errtext.Errorf("could not read instance %d: %w", inst, err)
	}
	if !found || !slices.Contains(in.Items, f.Item) {
		return ErrInstanceUnknown
	}
	rows, err := e.deps.Store.Coverage(ctx, inst, f.Item)
	if err != nil {
		return errtext.Errorf("could not read %s's coverage: %w", errtext.Own(f.Item.String()), err)
	}
	targeted := false
	for _, row := range rows {
		if row.Target == f.Target {
			if row.Variant == f.Variant {
				return nil
			}
			targeted = true
		}
	}
	if targeted {
		return ErrVariantUnserved
	}
	return ErrTargetUnconfigured
}

// uploadOnce aligns f for its item as a manual download's payload and
// delivers it, and answers the job's end.
func (e *Engine) uploadOnce(ctx context.Context, owner int64, inst statedb.InstanceID, f *UploadFile) (end status.Outcome, cause string) {
	if len(f.Bytes) == 0 || len(f.Bytes) > provider.MaxBody {
		e.log.Info("search.upload.refused", "instance_id", inst, "bytes", len(f.Bytes), "code", RefusalFormatUnsupported)
		return status.Failed, RefusalFormatUnsupported
	}
	r, ok := e.downloadRun(ctx, inst, false)
	item := -1
	if ok {
		item = slices.IndexFunc(r.items, func(it runItem) bool { return it.key == f.Item })
	}
	switch {
	case ctx.Err() != nil:
		return status.Interrupted, causeSettingsChanged
	case item < 0:
		return status.Failed, causeWriteFailed
	case r.unplaced():
		return status.Failed, causeOrderUnavailable
	}
	t := &trial{r: r, want: &want{target: f.Target, variant: f.Variant}, item: item, id: newRunID(), account: owner, manual: true, timing: e.timing}
	j := &judged{offer: &offer{cand: &provider.Candidate{Lang: f.Target, Release: f.Name, Flags: f.Variant.Flags()}}}
	var a aligned
	p := e.open(ctx, f.Bytes)
	err := e.alignPayload(ctx, t, j, &p, &a)
	switch {
	case ctx.Err() != nil:
		return status.Interrupted, causeSettingsChanged
	case errors.Is(err, archive.ErrReader):
		e.log.Warn("search.upload.unread", "detail", "the uploaded archive could not be read now", "instance_id", inst, "error", errtext.Line(err), "", errtext.Detail(err))
		return status.Failed, causeArchiveUnread
	case err != nil:
		return status.Failed, e.writeCause(inst, err)
	case a.refusal != refusalNone:
		e.log.Info("search.upload.refused", "instance_id", inst, "code", a.refusal, "error", errtext.Line(a.cause), "", errtext.Detail(a.cause))
		return status.Failed, a.refusal
	}
	a.flags = f.Variant.Flags()
	row := statedb.Download{
		At: time.Now(), Target: f.Target, Variant: f.Variant, Items: r.inst.Items, Inst: inst, Run: t.id, Attempt: 1,
		Provenance: statedb.Provenance{Release: f.Name, Timing: a.Outcome, Facts: a.facts, Manual: true, Uploaded: true},
	}
	err = e.deliver(ctx, t, j, &row, &a)
	switch {
	case err == nil:
		return status.Succeeded, ""
	case ctx.Err() != nil:
		return status.Interrupted, causeSettingsChanged
	}
	return status.Failed, e.writeCause(inst, err)
}
