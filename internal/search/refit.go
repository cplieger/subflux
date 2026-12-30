package search

import (
	"context"
	"errors"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/syncsched"
	"github.com/cplieger/subflux/internal/timing"
)

// refit judges each file of r's that was made for another video than the one there
// is now, as if a site offered it today, and puts what it then is in its place. The
// size tells one video from another, since a copy can have another time. What a
// person picked, timed or locked stays as it is, a file of a locked pair too. A file
// that cannot be judged waits for the next run. probed is the version whose probe is
// stored. It answers whether any was judged.
func (e *Engine) refit(ctx context.Context, r *run, probed statedb.VideoStamp, locked map[pair]bool) (anew bool, err error) {
	if probed == (statedb.VideoStamp{}) || probed != r.version {
		return false, nil
	}
	for i := range r.held.records {
		rec := &r.held.records[i]
		if rec.VideoSize == 0 || rec.VideoSize == r.version.Size || !supersedableRecord(rec) || r.held.lockedBy(rec, locked) {
			continue
		}
		next, err := e.refitOne(ctx, r, rec)
		switch {
		case ctx.Err() != nil:
			return anew, ctx.Err()
		case errors.Is(err, mediawrite.ErrRootUnavailable):
			return anew, err
		case err != nil:
			e.log.Warn("a subtitle could not be judged anew for the video that took the place of its own", "instance", r.inst.ID, "err", errtext.Line(err), "error_type", errtext.Type(err))
			continue
		}
		e.log.Info("a subtitle was judged anew, since another video took the place of its own", "instance", r.inst.ID, "language", next.Tag.String(), "timing", next.Provenance.Timing.Verdict)
		*rec, anew = next, true
	}
	return anew, nil
}

// lockedBy reports whether rec serves a pair of locked.
func (h *heldEvidence) lockedBy(rec *statedb.FileRecord, locked map[pair]bool) bool {
	for p, is := range locked {
		if _, serves := h.serves(p, rec.Tag, rec.Flags); is && serves {
			return true
		}
	}
	return false
}

// refitOne measures rec's text against the video there is now. With nothing that says
// how it fits, the file stays to the byte.
func (e *Engine) refitOne(ctx context.Context, r *run, rec *statedb.FileRecord) (statedb.FileRecord, error) {
	ref, expect := mediawrite.RefOf(*rec), mediawrite.Expectation{Generation: rec.Generation, SHA256: rec.Identity.SHA256}
	held, err := e.deps.Writer.Current(ctx, ref, expect)
	if err != nil {
		return statedb.FileRecord{}, err
	}
	text, err := timing.Render(held.Cues, timing.Identity{})
	if err != nil {
		return statedb.FileRecord{}, errtext.Errorf("could not write out the text of a subtitle: %w", err)
	}
	prov := *rec.Provenance
	byNumber := prov.Facts.EpisodeByNumber
	prov.Facts = rank.Compare(r.video, r.fps, rank.Read(boundedBase(prov.Release), r.subject.kind), 0, rank.ID, true)
	prov.Facts.EpisodeByNumber, prov.Fit = byNumber, rank.FitOf(prov.Facts)
	variant := language.Standard
	if rec.Flags.Forced {
		variant = language.Forced
	}
	plan := timing.Plan(prov.Facts, variant, e.timing)
	measured := plan
	if plan.Skip == timing.SameRelease { // a source names the new release later than its file is there
		measured = timing.Plan(rank.Facts{}, variant, e.timing)
	}
	a, err := e.deps.Aligner.Align(ctx, r.inst.ID, text, rec.Tag, measured)
	switch {
	case errors.Is(err, syncsched.ErrDifferentCut):
		a.Outcome = timing.Outcome{Decision: measured, Method: timing.MethodReference, Verdict: timing.Unverified}
	case err != nil && !errors.Is(err, syncsched.ErrSyncFailed):
		return statedb.FileRecord{}, err
	case plan.Action == timing.Skip && a.Outcome.Method == timing.MethodNone:
		a.Outcome = timing.Outcome{Decision: plan, Verdict: timing.Trusted}
	}
	if v := a.Outcome.Verdict; v == timing.Unverified || v == timing.Trusted && plan.Skip != timing.SameRelease {
		a.Timing, a.Outcome.OffsetMs = rec.Timing, timing.OffsetMs(rec.Timing)
	}
	prov.Timing = a.Outcome
	return e.deps.Writer.Refit(ctx, ref, expect, a.Timing, &prov, r.version)
}
