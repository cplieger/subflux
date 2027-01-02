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
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/providercalls"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// ErrVariantUnserved is a variant the handle's target does not list or its
// candidate's flags do not serve.
var ErrVariantUnserved = errtext.New("this candidate does not serve that variant")

// The Download job causes beyond the attempt refusals.
const (
	causeProviderFailed       = "provider_failed"
	causeArchiveUnread        = "archive_unread" // not read just now, which says nothing about it
	causeSettingsChanged      = "settings_changed"
	causeMediaRootUnavailable = "media_root_unavailable"
	causeOutsideRoot          = "outside_root"
	causeOrderUnavailable     = "order_unavailable"
	causeWriteFailed          = RefusalWriteFailed
)

// Download starts a Download job fetching h's candidate for variant. h is
// taken, and given back when the variant is not served or the job cannot be
// recorded. The job runs under the engine, never ctx, in the Item group under the instance's
// gate, and on a drained engine it ends Interrupted at once.
func (e *Engine) Download(ctx context.Context, owner int64, h Handle, v language.Variant) (status.Job, error) {
	return e.download(ctx, owner, h, v, false)
}

// ErrNotAutomatic is a candidate automation would not take, or a pair somebody has locked.
var ErrNotAutomatic = errtext.New("subflux would not take this candidate by itself")

// DownloadForNow is Download as if a scan had found h's candidate: its file takes the place
// of the automatic one, by the checks of a scan, and a better one may replace it.
// ErrNotAutomatic is for what no scan would take.
func (e *Engine) DownloadForNow(ctx context.Context, owner int64, h Handle, v language.Variant) (status.Job, error) {
	return e.download(ctx, owner, h, v, true)
}

func (e *Engine) download(ctx context.Context, owner int64, h Handle, v language.Variant, keepLooking bool) (status.Job, error) {
	c, ok := e.handles.take(owner, h, time.Now())
	if !ok {
		return status.Job{}, ErrCandidateUnknown
	}
	if !slices.Contains(c.variants, v) || !c.cand.Flags.Serves(v) {
		e.handles.giveBack(c)
		return status.Job{}, ErrVariantUnserved
	}
	if keepLooking {
		if err := e.automatic(ctx, c, v); err != nil {
			e.handles.giveBack(c)
			return status.Job{}, err
		}
	}
	j, err := e.startDownload(ctx, c, v, keepLooking)
	if err != nil {
		e.handles.giveBack(c)
		return j, err
	}
	e.handles.consume(h)
	return j, nil
}

func (e *Engine) startDownload(ctx context.Context, c *held, v language.Variant, keepLooking bool) (status.Job, error) {
	j, err := e.begin(ctx, status.Job{Kind: status.Download, Owner: c.owner, Scope: strconv.FormatUint(uint64(c.inst), 10)}, nil)
	if err != nil {
		return j, err
	}
	e.queue(ctx, j.ID, c.inst, "downloading", func(ctx context.Context) (status.Outcome, string) {
		return e.downloadOnce(ctx, c, v, keepLooking)
	})
	return j, nil
}

// automatic refuses what no scan takes as v.
func (e *Engine) automatic(ctx context.Context, c *held, v language.Variant) error {
	if c.why != None {
		return ErrNotAutomatic
	}
	locked, err := e.locked(ctx, c.inst, c.items, pair{target: c.target, variant: v})
	if err == nil && locked {
		err = ErrNotAutomatic
	}
	return err
}

// locked reports whether a person has locked p for one of items, which inst holds.
func (e *Engine) locked(ctx context.Context, inst statedb.InstanceID, items []media.Key, p pair) (bool, error) {
	for _, k := range items {
		rows, err := e.deps.Store.Coverage(ctx, inst, k)
		if err != nil {
			return false, errtext.Errorf("could not read %s's coverage: %w", errtext.Own(k.String()), err)
		}
		if slices.ContainsFunc(rows, func(r statedb.CoverageRow) bool { return r.Locked && r.Target == p.target && r.Variant == p.variant }) {
			return true, nil
		}
	}
	return false, nil
}

// queue runs job id as a drainer-owned goroutine of the Item group, under
// the engine's context and never ctx's cancellation: once a slot and inst's gate are free it is Running in phase and settled
// with what run answers. On a drained engine it ends Interrupted at once.
func (e *Engine) queue(ctx context.Context, id status.JobID, inst statedb.InstanceID, phase string, run func(context.Context) (status.Outcome, string)) {
	jctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	e.mu.Lock()
	if e.draining {
		e.mu.Unlock()
		cancel()
		e.end(id, status.Interrupted, errtext.Code(causeSettingsChanged))
		return
	}
	e.jobs[id] = cancel
	e.deps.Status.Update(id, func(j *status.Job) { j.Phase = "queued" })
	e.items.Go(func() error {
		defer e.forget(id)
		e.runJob(jctx, id, inst, phase, run)
		return nil
	})
	e.mu.Unlock()
}

// forget drops a finished job's cancel.
func (e *Engine) forget(id status.JobID) {
	e.mu.Lock()
	cancel := e.jobs[id]
	delete(e.jobs, id)
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// end settles job id Done with outcome and cause.
func (e *Engine) end(id status.JobID, o status.Outcome, cause status.Cause) {
	e.deps.Status.Update(id, func(j *status.Job) { j.State, j.Outcome, j.Cause = status.Done, o, cause })
}

// runJob is a queued job's run: an Item slot, inst's gate, then run.
func (e *Engine) runJob(ctx context.Context, id status.JobID, inst statedb.InstanceID, phase string, run func(context.Context) (status.Outcome, string)) {
	select {
	case e.slots <- struct{}{}:
		defer func() { <-e.slots }()
	case <-ctx.Done():
		e.end(id, status.Interrupted, errtext.Code(causeSettingsChanged))
		return
	}
	unlock, err := e.gate.Lock(ctx, inst)
	if err != nil {
		e.end(id, status.Interrupted, errtext.Code(causeSettingsChanged))
		return
	}
	defer unlock()
	e.deps.Status.Update(id, func(j *status.Job) { j.State, j.Phase = status.Running, phase })
	o, cause := run(ctx)
	e.end(id, o, errtext.Code(cause))
}

// downloadOnce runs c's one attempt and answers the job's end.
func (e *Engine) downloadOnce(ctx context.Context, c *held, v language.Variant, keepLooking bool) (o status.Outcome, cause string) {
	r, ok := e.downloadRun(ctx, c.inst, keepLooking)
	switch {
	case ctx.Err() != nil:
		return status.Interrupted, causeSettingsChanged
	case !ok:
		return status.Failed, causeWriteFailed
	case r.unplaced():
		return status.Failed, causeOrderUnavailable
	case !slices.Equal(r.inst.Items, c.items):
		return status.Failed, causeInstanceUnknown
	}
	t := &trial{r: r, want: &want{target: c.target, variant: v}, class: providercalls.Interactive, id: newRunID(), account: c.owner, manual: !keepLooking, timing: e.timing}
	j := &judged{offer: &offer{from: c.from, cand: &c.cand, facts: c.facts, fit: c.fit, key: c.key}}
	end, err := e.tryOnly(ctx, t, j)
	switch {
	case err == nil && end == delivered:
		return status.Succeeded, ""
	case ctx.Err() != nil:
		if err != nil && !errors.Is(err, ctx.Err()) {
			e.log.Error("search.attempt.unrecorded", "instance_id", c.inst, "error", errtext.Line(err), "", errtext.Detail(err))
		}
		return status.Interrupted, causeSettingsChanged
	case err != nil:
		return status.Failed, e.writeCause(c.inst, err)
	case end == notAdmitted && errors.Is(t.refusedBy, providercalls.ErrReleased):
		return status.Interrupted, causeSettingsChanged
	case end == notAdmitted:
		return status.Failed, causeProviderFailed
	}
	return status.Failed, e.refusedCause(ctx, t)
}

// tryOnly is try for a trial with no other candidate.
func (e *Engine) tryOnly(ctx context.Context, t *trial, j *judged) (outcome, error) {
	if o, err := e.try(ctx, t, j); err != nil || o != staged {
		return o, err
	}
	return e.deliverSpare(ctx, t)
}

// downloadRun reads the instance a download delivers for, its subject, and
// for an episode its series as 8.11 reads it, and with replaces the files it
// holds; false when it is gone or cannot be read.
func (e *Engine) downloadRun(ctx context.Context, inst statedb.InstanceID, replaces bool) (*run, bool) {
	in, found, err := e.deps.Store.Instance(ctx, inst)
	if err == nil && found && len(in.Items) > 0 {
		r := e.newRun(&in, statedb.Item)
		if err = r.readDownload(ctx, e, replaces); err == nil && len(r.items) > 0 {
			return r, true
		}
	}
	if err != nil && ctx.Err() == nil {
		e.log.Error("search.download.failed", "detail", "a download could not read its instance", "instance_id", inst, "error", errtext.Line(err), "", errtext.Detail(err))
	}
	return nil, false
}

// readDownload is downloadRun's reading; with no item left it reads no further.
func (r *run) readDownload(ctx context.Context, e *Engine, replaces bool) error {
	if err := r.readItems(ctx, e); err != nil || len(r.items) == 0 {
		return err
	}
	r.planSubject()
	if err := r.readSeries(ctx, e); err != nil || !replaces {
		return err
	}
	video, err := e.deps.Writer.OpenVideo(ctx, r.inst.ID)
	if err != nil {
		return err
	}
	r.opened(video)
	_ = video.Close()
	inv, err := e.inventory(ctx, r.inst.ID)
	if err != nil {
		return err
	}
	return r.readHeld(ctx, e, inv, nil)
}

// refusedCause records a refused download's attempt and answers its cause:
// a fetch failure is the provider's, any other refusal its own spelling.
func (e *Engine) refusedCause(ctx context.Context, t *trial) string {
	if err := e.deps.Store.RecordAttempts(ctx, t.rows); err != nil {
		e.log.Error("search.attempt.unrecorded", "instance_id", t.r.inst.ID, "error", errtext.Line(err), "", errtext.Detail(err))
	}
	switch refusal := t.rows[len(t.rows)-1].Refusal; refusal {
	case RefusalFetchGone, RefusalFetchFailed:
		return causeProviderFailed
	default:
		return refusal
	}
}

func (e *Engine) writeCause(inst statedb.InstanceID, err error) string {
	switch {
	case errors.Is(err, mediawrite.ErrRootUnavailable):
		return causeMediaRootUnavailable
	case errors.Is(err, mediawrite.ErrOutsideRoot):
		return causeOutsideRoot
	case errors.Is(err, mediawrite.ErrOrderUnavailable):
		return causeOrderUnavailable
	}
	e.log.Warn("search.download.unfinished", "instance_id", inst, "error", errtext.Line(err), "", errtext.Detail(err))
	return causeWriteFailed
}
