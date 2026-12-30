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

// refit judges each of records that was made for another video than the one there
// is now, as if a site offered it today, and puts what it then is in its place. The
// size tells one video from another, since a copy can have another time. What a
// person picked, locked or timed stays as it is. A file that cannot be judged waits
// for the next run. probed is the version whose probe is stored. It answers whether
// any was judged.
func (e *Engine) refit(ctx context.Context, r *run, probed statedb.VideoStamp, records []statedb.FileRecord) (anew bool, err error) {
	if probed == (statedb.VideoStamp{}) || probed != r.version {
		return false, nil
	}
	for i := range records {
		rec := &records[i]
		if rec.VideoSize == 0 || rec.VideoSize == r.version.Size || !supersedableRecord(rec) || timedByHand(&rec.Provenance.Timing) {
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

// timedByHand reports whether a person set the timing o is of.
func timedByHand(o *timing.Outcome) bool {
	return o.Method == timing.MethodNone && o.Verdict == timing.Verified
}

// refitOne aligns rec's text with the video there is now. With nothing that says
// how it fits, the file stays to the byte, and its timing is unverified.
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
	a, err := e.deps.Aligner.Align(ctx, r.inst.ID, text, rec.Tag, plan)
	switch {
	case errors.Is(err, syncsched.ErrDifferentCut):
		a.Outcome = timing.Outcome{Decision: plan, Method: timing.MethodReference, Verdict: timing.Unverified}
	case err != nil && !errors.Is(err, syncsched.ErrSyncFailed):
		return statedb.FileRecord{}, err
	}
	if prov.Timing = a.Outcome; prov.Timing.Verdict == timing.Unverified {
		a.Timing, prov.Timing.OffsetMs = rec.Timing, timing.OffsetMs(rec.Timing)
	}
	return e.deps.Writer.Refit(ctx, ref, expect, a.Timing, &prov, r.version)
}
