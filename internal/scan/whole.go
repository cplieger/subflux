package scan

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/cplieger/go/httpclient/v2"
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

// whole runs one walk made due by d, of every served kind when kinds is
// nil, a whole pass, else of kinds alone, moves the loop's facts by how it
// ended, and answers what failed it. A walk of kinds alone carries no
// queued request and keeps the whole-pass schedule and retry: its failure
// retries it alone.
func (l *loop) whole(ctx context.Context, set sources, probe mediasource.Probe, d due, kinds []media.Kind) error {
	passCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	pj, ok := l.beginJobs(ctx, d, cancel, kinds == nil)
	if !ok {
		return errNoVerdict
	}
	what := "whole pass"
	if kinds != nil {
		what = "walk of the kinds without a change cursor"
	}
	start, walkedBefore := time.Now(), l.gapWalked
	if d.reconcile {
		l.gapWalked = start
	}
	l.s.log.Info("the "+what+" started", "source", l.src)
	w := l.walk(passCtx, set, probe, pj, kinds)
	end := time.Now()
	switch {
	case w.err == nil:
		l.completed(&w, end, kinds == nil)
		if !start.Before(l.gapAt) {
			l.gapAt = time.Time{}
		}
		pj.end(status.Succeeded, status.Cause{})
		l.s.log.Info("the "+what+" completed", "source", l.src, "roots", w.roots)
		return nil
	case ctx.Err() != nil:
		pj.end(status.Interrupted, status.Cause{})
		l.s.log.Info("the "+what+" was interrupted", "source", l.src)
		return errNoVerdict
	case passCtx.Err() != nil:
		l.cancelled(d, end)
		pj.end(status.Cancelled, status.Cause{})
		l.s.log.Info("the "+what+" was cancelled", "source", l.src)
		return errNoVerdict
	case kinds != nil:
		l.gapWalked = walkedBefore
		l.gapFailed(w.err, end)
		pj.end(status.Failed, mediasource.PublicText(w.err).Text())
		l.s.log.Warn("the "+what+" failed", "source", l.src, "error", errtext.Line(w.err), "error_type", errtext.Type(w.err), "retry_in", l.gapBackoff)
		return w.err
	default:
		l.failed(&w, end)
		pj.end(status.Failed, mediasource.PublicText(w.err).Text())
		l.s.log.Warn("the "+what+" failed", "source", l.src, "error", errtext.Line(w.err), "error_type", errtext.Type(w.err), "retry_in", l.backoff)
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

// walk observes every root Items yields over kinds, every served kind when
// nil, collecting each unread root and unfinished kind; a walk of every
// kind takes the head first, so changes made meanwhile replay. Unread roots
// or an unfinished kind probe the source again: a failed probe fails the
// pass as an outage, else it completes keeping them, with that head when
// every kind finished. A failed walk closes the pass incomplete. Either way
// an invalid cursor not replaced is deleted.
func (l *loop) walk(ctx context.Context, set sources, probe mediasource.Probe, pj *passJobs, kinds []media.Kind) walked {
	var w walked
	caps := &probe.Capabilities
	if kinds == nil {
		if w.err = l.takeHead(ctx, set, &probe, &w); w.err != nil {
			return w
		}
	}
	w.served = caps.Served()
	if kinds != nil {
		w.served = slices.Clone(kinds)
	}
	read := l.s.store.BeginRead(l.src, statedb.Scope{Number: set.Number(l.src), Kinds: w.served})
	observe := func(r mediasource.Root, items []mediasource.Item) error {
		if rerr := report(ctx, read, &r, items); rerr != nil {
			return rerr
		}
		l.storedStale = true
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
	err := set.Items(ctx, l.src, w.served, observe, w.reports())
	if err == nil {
		err = l.confirm(ctx, set, caps, read, &w, observe)
	}
	if err == nil && (len(w.unread) > 0 || len(w.unfinished) > 0) {
		_, err = l.probe(ctx, set)
	}
	if err == nil {
		err = l.finishWalk(ctx, read, &w, pj.asked())
	}
	if err != nil {
		w.err = err
		l.abandon(ctx, read, unreplaced(l.invalid))
	}
	return w
}

// takeHead reads the head of a source declaring Changes into w.
func (l *loop) takeHead(ctx context.Context, set sources, probe *mediasource.Probe, w *walked) error {
	kinds := probe.Capabilities.CursorKinds()
	if len(kinds) == 0 {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, changesTimeout)
	defer cancel()
	_, head, err := set.Changes(cctx, l.src, mediasource.Cursor{})
	if err != nil {
		return err
	}
	w.head, w.tookHead, w.instance, w.kinds = head, true, probe.Instance, kinds
	return nil
}

// confirm reads with Root every root of a finished ListBestEffort kind of
// the walk that it did not list and did not report unread, so one an
// offset page skipped is observed rather than retired.
func (l *loop) confirm(ctx context.Context, set sources, caps *mediasource.Capabilities, read Read, w *walked, observe func(mediasource.Root, []mediasource.Item) error) error {
	var kinds []media.Kind
	for _, k := range w.served {
		if caps.Kinds[k].Listing == mediasource.ListBestEffort && !slices.Contains(w.unfinished, k) {
			kinds = append(kinds, k)
		}
	}
	if len(kinds) == 0 {
		return nil
	}
	unseen, err := read.Unseen(ctx, kinds)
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

// shrunkFor is how long a source has to list a fraction of what it did before
// that is believed with nobody asking, and shrunkDetail what a person is told.
const (
	shrunkFor    = 24 * time.Hour
	shrunkDetail = "subflux keeps them all for now; if they are really gone, start a scan of this source, or wait a day"
)

// finishWalk ends the walk's read, which asked says somebody asked for; an
// unfinished kind then fails it.
func (l *loop) finishWalk(ctx context.Context, read Read, w *walked, asked bool) error {
	end := w.end(l.invalid)
	end.Shrunk = !l.shrunk.IsZero() && (asked || time.Since(l.shrunk) >= shrunkFor)
	err := read.End(ctx, end)
	if _, short := errors.AsType[*statedb.ShrunkError](err); short {
		if l.shrunk.IsZero() {
			l.shrunk = time.Now()
		}
		return &mediasource.SourceError{Source: l.src, Op: "Items", Cause: mediasource.Shrunk, Detail: shrunkDetail, Err: err}
	}
	if err != nil {
		return err
	}
	l.shrunk = time.Time{}
	l.storedStale = true
	if w.kindErr != nil {
		w.err = w.kindErr
	}
	return nil
}

// unreplaced is the cursor of a pass that stores no head: none, which keeps the
// stored one, or the zero one, which drops it.
func unreplaced(invalid bool) *statedb.Cursor {
	if invalid {
		return &statedb.Cursor{}
	}
	return nil
}

// A report waits while a subtitle of its title is being written.
const (
	writeWait  = time.Second
	writeTries = 10
)

func report(ctx context.Context, read Read, r *mediasource.Root, items []mediasource.Item) error {
	for try := 1; ; try++ {
		_, err := read.Report(ctx, r, items)
		if !errors.Is(err, statedb.ErrWriting) || try == writeTries {
			return err
		}
		if serr := httpclient.SleepCtx(ctx, writeWait); serr != nil {
			return serr
		}
	}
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
func (w *walked) end(invalid bool) statedb.End {
	end := statedb.End{Whole: true, Unread: w.keep(), Unfinished: w.unfinished, Cursor: unreplaced(invalid)}
	if w.tookHead && w.unfinished == nil {
		end.Cursor = &statedb.Cursor{Position: w.head, Proof: w.instance, Kinds: w.kinds}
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

// abandon ends a failed read on a detached context, so a cancelled one still
// ends; the store removes nothing for it.
func (l *loop) abandon(ctx context.Context, read Read, c *statedb.Cursor) {
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	defer cancel()
	if err := read.End(fctx, statedb.End{Cursor: c}); err != nil {
		l.s.log.Warn("cannot close a failed scan pass", "source", l.src, "error", errtext.Line(err), "error_type", errtext.Type(err))
	}
}

// completed moves the loop's facts after a complete walk; only a whole
// pass, every kind, moves the whole-pass schedule, retry and headless mark.
func (l *loop) completed(w *walked, end time.Time, whole bool) {
	if whole {
		l.wholeFrom = end
		l.s.metrics.mark(l.src, end)
		l.headless = !w.tookHead
		l.backoff, l.backoffUntil = 0, time.Time{}
		l.invalid, l.wholeRetry, l.wholeSourceErr = false, false, nil
	}
	l.gapBackoff, l.gapRetryAt, l.gapErr = 0, time.Time{}, nil
	if w.tookHead {
		l.holdHead(w)
		l.provisional = false
	}
	for _, ref := range w.read {
		delete(l.retry, ref)
	}
	// A retry root of a kind the walk finished that it neither yielded nor
	// reported unread was retired with the pass, so its condition ends with it.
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

// gapFailed sets a failed walk of the walk-only kinds' own retry; only a
// source's failure moves gapErr.
func (l *loop) gapFailed(err error, end time.Time) {
	l.gapBackoff = min(max(2*l.gapBackoff, retryFloor), retryMax)
	l.gapRetryAt = end.Add(l.gapBackoff)
	if se, ok := errors.AsType[*mediasource.SourceError](err); ok {
		l.gapErr = se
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
