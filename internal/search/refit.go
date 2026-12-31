package search

import (
	"context"
	"errors"
	"slices"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/syncsched"
	"github.com/cplieger/subflux/internal/timing"
)

// refit judges anew, as if a site offered it today, each file of r's that was made for
// another video than the one there is now, or was trusted by a release name that the
// source has corrected since. The size tells one video from another, since a copy can
// have another time. What a person picked, timed or locked stays as it is, a file of a
// locked pair too. A file that cannot be judged waits for the next run. probed is the
// version whose probe is stored. It answers inv, listed again when any was judged: the
// run reads the records after it, so what a person does meanwhile is seen.
func (e *Engine) refit(ctx context.Context, r *run, probed statedb.VideoStamp, inv mediawrite.Inventory) (mediawrite.Inventory, error) {
	if probed == (statedb.VideoStamp{}) || probed != r.version {
		return inv, nil
	}
	records, err := e.deps.Store.Files(ctx, r.inst.ID)
	if err != nil {
		return inv, errtext.Errorf("could not read instance %d's files: %w", r.inst.ID, err)
	}
	anew := false
	for i := range records {
		rec := &records[i]
		if !supersedableRecord(rec) || !r.outdated(rec) {
			continue
		}
		judged, err := e.refitOne(ctx, r, rec)
		switch {
		case ctx.Err() != nil:
			return inv, ctx.Err()
		case errors.Is(err, mediawrite.ErrRootUnavailable):
			return inv, err
		case err != nil:
			e.log.Warn("search.refit.failed", "detail", "a subtitle could not be judged anew for the video there is now", "instance_id", r.inst.ID, "error", errtext.Line(err), "", errtext.Detail(err))
		}
		anew = anew || judged
	}
	if !anew {
		return inv, nil
	}
	return e.inventory(ctx, r.inst.ID)
}

// outdated reports whether rec was judged by another video or by a release name that
// is not the video's.
func (r *run) outdated(rec *statedb.FileRecord) bool {
	if rec.VideoSize != 0 && rec.VideoSize != r.version.Size {
		return true
	}
	f := r.factsOf(rec)
	return rec.Provenance.Timing.Decision.Skip == timing.SameRelease && slices.Contains([]rank.Tri{f.Group, f.Source, f.Service, f.Cut}, rank.Differs)
}

// factsOf compares rec's release with that of the video there is now.
func (r *run) factsOf(rec *statedb.FileRecord) rank.Facts {
	f := rank.Compare(r.video, r.fps, rank.Read(boundedBase(rec.Provenance.Release), r.subject.kind), 0, rank.ID, true)
	f.EpisodeByNumber = rec.Provenance.Facts.EpisodeByNumber
	return f
}

// locks reports whether rec serves a pair that an item of r has locked.
func (e *Engine) locks(ctx context.Context, r *run, rec *statedb.FileRecord) (bool, error) {
	h := heldEvidence{policy: e.policy}
	for i := range r.items {
		rows, err := e.deps.Store.Coverage(ctx, r.inst.ID, r.items[i].key)
		if err != nil {
			return false, errtext.Errorf("could not read %s's locks: %w", errtext.Own(r.items[i].key.String()), err)
		}
		for j := range rows {
			if _, serves := h.serves(pair{target: rows[j].Target, variant: rows[j].Variant}, rec.Tag, rec.Flags); serves && rows[j].Locked {
				return true, nil
			}
		}
	}
	return false, nil
}

// refitOne judges rec and writes down what it then is; false for a file of a locked
// pair, which stays as it is.
func (e *Engine) refitOne(ctx context.Context, r *run, rec *statedb.FileRecord) (judged bool, err error) {
	locked, err := e.locks(ctx, r, rec)
	if err != nil || locked {
		return false, err
	}
	ref, expect := mediawrite.RefOf(*rec), mediawrite.Expectation{Generation: rec.Generation, SHA256: rec.Identity.SHA256}
	held, err := e.deps.Writer.Current(ctx, ref, expect)
	if err != nil {
		return false, err
	}
	text, err := timing.Render(held.Cues, timing.Identity{})
	if err != nil {
		return false, errtext.Errorf("could not write out the text of a subtitle: %w", err)
	}
	prov := *rec.Provenance
	prov.Facts = r.factsOf(rec)
	prov.Fit = rank.FitOf(prov.Facts)
	tm, outcome, err := e.timeAnew(ctx, r, rec, &prov.Facts, text)
	if err != nil {
		return false, err
	}
	prov.Timing = outcome
	if _, err = e.deps.Writer.Refit(ctx, ref, expect, tm, &prov, r.version); err != nil {
		return false, err
	}
	e.log.Info("search.refit.done", "detail", "a subtitle was judged anew for the video there is now", "instance_id", r.inst.ID, "language", rec.Tag.String(), "timing", outcome.Verdict)
	return true, nil
}

// timeAnew times rec's text against the video there is now. A text that fits, or is of
// the video's release where nothing can be measured, gets that timing. Any other keeps
// the one it has, unverified.
func (e *Engine) timeAnew(ctx context.Context, r *run, rec *statedb.FileRecord, facts *rank.Facts, text []byte) (timing.Timing, timing.Outcome, error) {
	variant := language.Standard
	if rec.Flags.Forced {
		variant = language.Forced
	}
	plan := timing.Plan(*facts, variant, e.timing)
	measured := plan
	if plan.Skip == timing.SameRelease { // a source names the new release later than its file is there
		measured = timing.Plan(rank.Facts{}, variant, e.timing)
	}
	a, err := e.deps.Aligner.Align(ctx, r.inst.ID, text, rec.Tag, measured)
	switch {
	case errors.Is(err, syncsched.ErrDifferentCut):
		a.Outcome.Method = timing.MethodReference
	case err != nil && !errors.Is(err, syncsched.ErrSyncFailed):
		return nil, timing.Outcome{}, err
	case a.Outcome.Verdict == timing.Verified:
		return a.Timing, a.Outcome, nil
	case plan.Skip == timing.SameRelease && a.Outcome.Method == timing.MethodNone:
		return a.Timing, timing.Outcome{Decision: plan, Verdict: timing.Trusted}, nil
	}
	a.Outcome.Decision, a.Outcome.Verdict, a.Outcome.OffsetMs = measured, timing.Unverified, timing.OffsetMs(rec.Timing)
	return rec.Timing, a.Outcome, nil
}
