package scan

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// PassNow makes every loop's scheduled whole pass due at once, with its
// SystemOwner Scan job; a loop already walking runs one more whole pass
// after the current one, and calls while a pass is pending coalesce.
func (s *Scanner) PassNow() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range s.loops {
		l.q.markPassNow()
		signal(l.poke)
	}
}

// Rewalk is PassNow for the loops of ids alone, an id with no loop
// skipped; before Run, their first whole pass runs at the first good probe
// instead of after the startup delay.
func (s *Scanner) Rewalk(ids []media.SourceID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		if l, ok := s.loops[id]; ok {
			l.q.markPassNow()
			signal(l.poke)
		}
	}
}

// whole runs one whole pass made due by d, moves the loop's facts by how it
// ended, and answers what failed it.
func (l *loop) whole(ctx context.Context, set sources, probe mediasource.Probe, d due) error {
	passCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	pj, ok := l.beginJobs(ctx, d, cancel)
	if !ok {
		return errNoVerdict
	}
	l.s.log.Info("scan: whole pass started", "source", l.src)
	w := l.walk(passCtx, set, probe, pj)
	end := time.Now()
	switch {
	case w.err == nil:
		l.completed(&w, end)
		pj.end(status.Succeeded, status.Cause{})
		l.s.log.Info("scan: whole pass complete", "source", l.src, "roots", w.roots)
		return nil
	case ctx.Err() != nil:
		pj.end(status.Interrupted, status.Cause{})
		l.s.log.Info("scan: whole pass interrupted", "source", l.src)
		return errNoVerdict
	case passCtx.Err() != nil:
		l.cancelled(d, end)
		pj.end(status.Cancelled, status.Cause{})
		l.s.log.Info("scan: whole pass cancelled", "source", l.src)
		return errNoVerdict
	default:
		l.failed(&w, end)
		pj.end(status.Failed, errtext.Of(w.err))
		l.s.log.Warn("scan: whole pass failed", "source", l.src, "error", errtext.Line(w.err), "retry_in", l.backoff)
		return w.err
	}
}

// walked is what a whole pass's walk did.
type walked struct {
	err error
	// kindErr is the error of the first kind the walk could not finish:
	// the pass completes retiring none of unfinished's roots, then counts as
	// failed.
	kindErr    *mediasource.SourceError
	unfinished []media.Kind
	// served are the kinds the walk listed.
	served []media.Kind
	// head is read from instance over kinds when tookHead.
	head     mediasource.Cursor
	instance string
	kinds    []media.Kind
	// read lists the retry set's roots the walk observed.
	read []mediasource.NativeRef
	// unread lists the roots the Set reported unread, which the pass keeps.
	unread []unreadRoot
	// preserved lists the roots the Set yielded preserved, which the retry
	// set reads again.
	preserved []unreadRoot
	roots     int
	tookHead  bool
}

type unreadRoot struct {
	err *mediasource.SourceError
	ref mediasource.NativeRef
}

// walk takes the head before the pass opens, so changes made during the
// walk replay afterwards, then observes every root Items yields over the
// served kinds, the pass's scope, and collects every unread one and
// unfinished kind. A walk with unread roots or an unfinished kind
// probes the source again: a failed probe fails the pass as an outage, else
// the pass completes keeping the unread roots and unfinished kinds, with
// that head when every kind finished. A failed walk closes the pass
// incomplete. Either way an invalid cursor not replaced is deleted.
func (l *loop) walk(ctx context.Context, set sources, probe mediasource.Probe, pj *passJobs) walked {
	var w walked
	caps := &probe.Capabilities
	if len(caps.CursorKinds()) > 0 {
		cctx, cancel := context.WithTimeout(ctx, changesTimeout)
		_, w.head, w.err = set.Changes(cctx, l.src, mediasource.Cursor{})
		cancel()
		if w.err != nil {
			return w
		}
		w.tookHead, w.instance, w.kinds = true, probe.Instance, caps.CursorKinds()
	}
	w.served = caps.Served()
	pass, err := l.s.store.BeginPass(ctx, l.src, statedb.PassScope{Kinds: w.served})
	if err != nil {
		w.err = err
		return w
	}
	observe := func(r mediasource.Root, items []mediasource.Item) error {
		if oerr := l.s.store.ObserveItems(ctx, l.src, pass, r, items); oerr != nil {
			return oerr
		}
		switch _, retried := l.retry[r.Native]; {
		case r.Outcome.Preserved:
			w.preserved = append(w.preserved, unreadRoot{err: r.Outcome.Cause, ref: r.Native})
		case retried:
			w.read = append(w.read, r.Native)
		}
		w.roots++
		pj.progress(w.roots, 0)
		return nil
	}
	err = set.Items(ctx, l.src, caps.Served(), observe, w.reports())
	if err == nil {
		err = l.confirm(ctx, set, caps, pass, &w, observe)
	}
	if err == nil && (len(w.unread) > 0 || len(w.unfinished) > 0) {
		_, err = l.probe(ctx, set)
	}
	if err == nil {
		err = l.finishWalk(ctx, pass, &w)
	}
	if err != nil {
		w.err = err
		l.abandon(ctx, pass, unreplaced(l.invalid))
	}
	return w
}

// confirm reads with Root every root of a finished ListBestEffort kind the
// walk did not list and did not report unread, so one an offset page
// skipped is observed rather than retired.
func (l *loop) confirm(ctx context.Context, set sources, caps *mediasource.Capabilities, pass statedb.PassID, w *walked, observe func(mediasource.Root, []mediasource.Item) error) error {
	var kinds []media.Kind
	for _, k := range caps.Served() {
		if caps.Kinds[k].Listing == mediasource.ListBestEffort && !slices.Contains(w.unfinished, k) {
			kinds = append(kinds, k)
		}
	}
	if len(kinds) == 0 {
		return nil
	}
	unseen, err := l.s.store.Unseen(ctx, l.src, pass, kinds)
	if err != nil {
		return err
	}
	unseen = slices.DeleteFunc(unseen, func(ref mediasource.NativeRef) bool {
		return slices.ContainsFunc(w.unread, func(u unreadRoot) bool { return u.ref == ref })
	})
	if len(unseen) == 0 {
		return nil
	}
	return set.Confirm(ctx, l.src, unseen, len(w.unread), observe, w.reports().Root)
}

// finishWalk completes the walk's pass; an unfinished kind then fails it.
func (l *loop) finishWalk(ctx context.Context, pass statedb.PassID, w *walked) error {
	owners, err := l.s.store.FinishPass(ctx, l.src, pass, true, w.end(l.invalid))
	if err != nil {
		return err
	}
	l.reconcileOverlap(owners)
	if w.kindErr != nil {
		w.err = w.kindErr
	}
	return nil
}

// unreplaced is the cursor update of a pass that stores no head.
func unreplaced(invalid bool) statedb.CursorUpdate {
	if invalid {
		return statedb.InvalidateCursor()
	}
	return statedb.KeepCursor()
}

// reports collects the walk's unread roots and its first unfinished kind.
func (w *walked) reports() mediasource.Unread {
	return mediasource.Unread{
		Root: func(ref mediasource.NativeRef, se *mediasource.SourceError) error {
			w.unread = append(w.unread, unreadRoot{err: se, ref: ref})
			return nil
		},
		Kind: func(k media.Kind, se *mediasource.SourceError) error {
			if w.kindErr == nil {
				w.kindErr = se
			}
			if !slices.Contains(w.unfinished, k) {
				w.unfinished = append(w.unfinished, k)
			}
			return nil
		},
	}
}

// end is a complete walk's end: the head it took replaces the cursor once
// every kind finished.
func (w *walked) end(invalid bool) statedb.PassEnd {
	end := statedb.PassEnd{Keep: w.keep(), Unfinished: w.unfinished, Cursor: unreplaced(invalid)}
	if w.tookHead && w.unfinished == nil {
		end.Cursor = statedb.ReplaceCursor(w.head, w.instance, w.kinds)
	}
	return end
}

// keep is the pass's keep list, nil when every root was read.
func (w *walked) keep() []mediasource.NativeRef {
	if len(w.unread) == 0 {
		return nil
	}
	refs := make([]mediasource.NativeRef, len(w.unread))
	for i, u := range w.unread {
		refs[i] = u.ref
	}
	return refs
}

// abandon closes a failed pass incomplete on a detached context, so a
// cancelled pass still closes; storage retires nothing for it.
func (l *loop) abandon(ctx context.Context, pass statedb.PassID, cu statedb.CursorUpdate) {
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	defer cancel()
	if _, err := l.s.store.FinishPass(fctx, l.src, pass, false, statedb.PassEnd{Cursor: cu}); err != nil {
		l.s.log.Warn("scan: cannot close a failed pass", "source", l.src, "pass", uint64(pass), "error", errtext.Line(err))
	}
}

func (l *loop) completed(w *walked, end time.Time) {
	l.wholeFrom = end
	l.s.metrics.mark(l.src, end)
	l.backoff, l.backoffUntil = 0, time.Time{}
	l.invalid, l.wholeRetry, l.wholeSourceErr = false, false, nil
	l.headless = !w.tookHead
	if w.tookHead {
		l.holdHead(w)
		l.provisional = false
	}
	for _, ref := range w.read {
		delete(l.retry, ref)
	}
	// A retry root of a kind the walk finished that it neither yielded nor
	// reported unread was retired with the pass, so its alert ends with it.
	for ref := range l.retry {
		if slices.Contains(w.served, ref.Kind) && !slices.Contains(w.unfinished, ref.Kind) && !w.listed(ref) {
			delete(l.retry, ref)
		}
	}
	for _, u := range slices.Concat(w.unread, w.preserved) {
		l.retryLater(u.ref, u.err, end)
	}
}

// listed reports whether the walk reported ref unread or yielded it
// preserved.
func (w *walked) listed(ref mediasource.NativeRef) bool {
	is := func(u unreadRoot) bool { return u.ref == ref }
	return slices.ContainsFunc(w.unread, is) || slices.ContainsFunc(w.preserved, is)
}

// failed sets the retry whatever failed the pass; only a source's failure
// moves wholeSourceErr. A source with no cursor polls from the failed
// walk's head meanwhile, provisional, since no complete walk backs it.
func (l *loop) failed(w *walked, end time.Time) {
	l.wholeRetry = true
	l.backoff = min(max(2*l.backoff, retryFloor), retryMax)
	l.backoffUntil = end.Add(l.backoff)
	if se, ok := errors.AsType[*mediasource.SourceError](w.err); ok {
		l.wholeSourceErr = se
	}
	if !l.haveCur && w.tookHead {
		l.holdHead(w)
		l.provisional = true
	}
}

// holdHead makes the walk's head the cursor batches read from.
func (l *loop) holdHead(w *walked) {
	l.cur, l.curInstance, l.curKinds, l.haveCur = w.head, w.instance, w.kinds, true
}

// cancelled moves the schedule only when it made the pass due; a cancelled
// retry waits out its current backoff again, undoubled, and invalid stays
// set, since the source has no cursor without a whole pass.
func (l *loop) cancelled(d due, end time.Time) {
	if d.schedule {
		l.wholeFrom = end
	}
	if l.wholeRetry {
		l.backoffUntil = end.Add(l.backoff)
	}
}
