package scan

import (
	"cmp"
	"context"
	"errors"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/status"
)

// errNoVerdict ends a tick that says nothing about the source's health: a
// cancelled or cut pass, a job that could not be recorded, a source the Set
// no longer holds or whose first probe has not ended. source:<id> keeps the
// last verdict's failure.
var errNoVerdict = errtext.New("scan: the tick reached no verdict")

// reconcileSource sets source:<id> after a tick from its conditions: the
// failure of the tick's verdict, else of the latest failed whole pass or
// walk of the walk-only kinds none has completed since, else of the retry
// set's latest root; a setting the last probed tick found unserved; and the
// store's conflicts and preserved roots. A tick ending on a storage error or
// a cancel keeps the last verdict's failure.
func (l *loop) reconcileSource(ctx context.Context, tickErr error) {
	if se, ok := errors.AsType[*mediasource.SourceError](tickErr); ok || tickErr == nil {
		l.tickErr = nil
		if ok && se.Cause != mediasource.Expired {
			l.tickErr = se
		}
	}
	l.refreshStored(ctx)
	conds := l.heldConditions()
	var failure condition
	if cause := cmp.Or(l.tickErr, l.wholeSourceErr, l.gapErr, l.latestRetryErr()); cause != nil {
		failure = sourceCondition(cause)
		conds = append(conds, failure)
	}
	// A walk the unserved setting failed reports the same words.
	if l.unserved != nil {
		if c := sourceCondition(l.unserved); c != failure {
			conds = append(conds, c)
		}
	}
	text := renderConditions(conds)
	l.s.status.Reconcile(status.SourceAlert(string(l.src)), text != "", text)
}

// latestRetryErr is the failure of the retry set's most recently failed
// root, the first in ref order among those failed at once, so the alert's
// text holds still between ticks; nil when no root failed but for a
// preserved one, which the store's conditions name.
func (l *loop) latestRetryErr() *mediasource.SourceError {
	var latest retryRoot
	var latestRef mediasource.NativeRef
	for ref, r := range l.retry {
		if isOrderUnavailable(r.err) {
			continue
		}
		if latest.err == nil || r.at.After(latest.at) || (r.at.Equal(latest.at) && compareRefs(ref, latestRef) < 0) {
			latest, latestRef = r, ref
		}
	}
	return latest.err
}

// reconcileOverlap sets source_overlap:<id> after a FinishPass that
// returned no error: raised while owners, every other source owning what
// this one reports, is not empty.
func (l *loop) reconcileOverlap(owners []media.SourceID) {
	text := ""
	if len(owners) > 0 {
		names := make([]string, len(owners))
		for i, o := range owners {
			names[i] = string(o)
		}
		verb := "owns"
		if len(names) > 1 {
			verb = "own"
		}
		text = string(l.src) + " reports videos or episodes that " + joinNames(names) + " already " + verb +
			"; nothing is attached for them. Map the two sources to different folders, or remove one."
	}
	l.s.status.Reconcile(status.SourceOverlapAlert(string(l.src)), len(owners) > 0, text)
}
