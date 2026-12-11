package scan

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/status"
)

// errNoVerdict ends a tick that says nothing about the source's health: a
// cancelled or cut pass, a job that could not be recorded, a source the Set
// no longer holds or whose first probe has not ended. The source condition
// keeps the last verdict's failure.
var errNoVerdict = errtext.New("the scan tick reached no verdict")

// reconcileSource reports the source condition after a tick from its
// conditions: the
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
	// A walk the unserved setting failed is the same condition.
	if l.unserved != nil {
		if c := sourceCondition(l.unserved); c != failure {
			conds = append(conds, c)
		}
	}
	l.s.status.Report(status.CodeSource, string(l.src), len(conds) > 0, conditionFacts(conds))
}

// latestRetryErr is the failure of the retry set's most recently failed
// root, the first in ref order among those failed at once, so the
// condition's cause holds still between ticks; nil when no root failed but for a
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

// reconcileOverlap reports source_overlap after a FinishPass that
// returned no error: raised while owners, every other source owning what
// this one reports, is not empty.
func (l *loop) reconcileOverlap(owners []media.SourceID) {
	var facts health.Facts
	if len(owners) > 0 {
		facts.SetText(status.FactOwner, health.Text(slices.Min(owners)))
		facts.SetNumber(status.FactOwnerCount, float64(len(owners)))
	}
	l.s.status.Report(status.CodeSourceOverlap, string(l.src), len(owners) > 0, facts)
}
