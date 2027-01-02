package search

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/provider/archive"
	"github.com/cplieger/subflux/internal/providercalls"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/subsync"
	"github.com/cplieger/subflux/internal/timing"
)

// The attempt-row spellings. Each holds its candidate in the attempt memory
// but RefusalFetchFailed and RefusalWriteFailed.
const (
	// refusalNone: delivered, or staged and not chosen.
	refusalNone              = ""
	RefusalDifferentCut      = "different_cut"
	RefusalFormatUnsupported = "format_unsupported"
	// RefusalDifferentEpisode: Align refused a pack member chosen by its
	// number, so the guard measured another episode (8.11).
	RefusalDifferentEpisode = "different_episode"
	// RefusalEpisodeCount and RefusalOrderUndetermined: an automatic run
	// refused a pack by 8.11's count rule, or for an order no title or
	// reference settles.
	RefusalEpisodeCount      = "episode_count"
	RefusalOrderUndetermined = "order_undetermined"
	// RefusalFileUndetermined: an automatic run refused a film's archive
	// whose files neither a name nor the reference tells apart (8.12).
	RefusalFileUndetermined = "file_undetermined"
	// RefusalIdentityUnconfirmed: a name that is another series', and no
	// reference to check it by.
	RefusalIdentityUnconfirmed = "identity_unconfirmed"
	// RefusalReferenceUnread: an automatic run needed the video to tell, and
	// reading it failed, which can pass.
	RefusalReferenceUnread = "reference_unread"
	// RefusalFetchGone: a NotFound or Permanent fetch failure.
	RefusalFetchGone = "fetch_gone"
	// RefusalFetchFailed: a Transient, RateLimited or Auth fetch failure,
	// or an admitted attempt that ended before its payload was judged.
	RefusalFetchFailed = "fetch_failed"
	// RefusalWriteFailed: the writer refused the attempt it was to deliver
	// (mediawrite and statedb write it).
	RefusalWriteFailed = "write_failed"
)

// Refusals are the words an attempt row can say, none for one that was delivered.
func Refusals() []string {
	return []string{
		RefusalDifferentCut, RefusalFormatUnsupported, RefusalDifferentEpisode, RefusalEpisodeCount, RefusalOrderUndetermined, RefusalFileUndetermined,
		RefusalIdentityUnconfirmed, RefusalReferenceUnread, RefusalFetchGone, RefusalFetchFailed, RefusalWriteFailed,
	}
}

// storedRefusal is s when it is a WhyNot's word, as every refusal NoteRefusal is
// given is, else "": a stored row can be edited, and the reason reaches a job's
// cause.
func storedRefusal(s string) string {
	if slices.Contains(whyNotText, s) {
		return s
	}
	return ""
}

// remembered reports whether an attempt row of refusal keeps its candidate
// from being fetched again within attemptMemory; one of RefusalReferenceUnread
// does within unreadMemory, or as one of maxUnread (itemHistory.unread).
func remembered(refusal string) bool {
	return refusal != RefusalFetchFailed && refusal != RefusalWriteFailed && refusal != RefusalReferenceUnread
}

const (
	// maxAttempts is how many candidates one pair's run fetches.
	maxAttempts = 3
	// endedRecordTimeout bounds the write of an attempt its context ended.
	endedRecordTimeout = 5 * time.Second
)

// runReport is what a row's run tells the drainer: whether its instance
// was gone or unplaced, and why each missing pair it delivered nothing for
// was skipped.
type runReport struct {
	// again is when its instance is due once more, zero for never (nextAsk).
	again    time.Time
	skips    []string
	found    int // subtitles saved
	gone     bool
	unplaced bool
}

// work runs w up to the pick, then each wanted pair's attempts in the
// wants' order (8.6). Its error is a store error, ctx's, or a writer's
// mediawrite.ErrPathPending, ErrExpectation or ErrRootUnavailable, which
// the drainer defers on.
func (e *Engine) work(ctx context.Context, w statedb.Work) (runReport, error) {
	r, picks, err := e.toPick(ctx, w)
	switch {
	case errors.Is(err, errInstanceGone):
		return runReport{gone: true}, nil
	case errors.Is(err, errUnplaced):
		return runReport{unplaced: true}, nil
	case err != nil || r == nil:
		return runReport{}, err
	}
	var rep runReport
	for i := range picks {
		t := &trial{r: r, want: picks[i].want, class: providercalls.Automatic, id: newRunID(), timing: trackOnly(e.timing)}
		skip, err := e.attempt(ctx, t, &picks[i])
		if err != nil {
			return runReport{}, err
		}
		if t.saved {
			rep.found++
		}
		if skip != "" {
			rep.skips = append(rep.skips, skip)
			r.unanswered = r.unanswered || slices.ContainsFunc(t.rows, func(row statedb.Download) bool { return row.Refusal == RefusalFetchFailed })
		}
	}
	if len(rep.skips) > 0 {
		rep.again = r.nextAsk()
	}
	return rep, nil
}

// trial is one pair's attempts in one run: its RunID and the attempts
// fetched so far, in order, none delivered. A manual trial is a person's
// download: Interactive, numbered, locked and superseding nothing.
type trial struct {
	r    *run
	want *want
	// refusedBy is the funnel's refusal of the last call it did not admit.
	refusedBy error
	rows      []statedb.Download
	// members are the gated files of the archive being chosen from.
	members []member
	// item indexes r.items: the item an archive's member is chosen for.
	item int
	// timing is the section with which the attempts are aligned.
	timing timing.Config
	// spares are the attempts nothing has confirmed, and last is that no other can be
	// confirmed either.
	spares []*spare
	last   bool
	class  providercalls.Class
	id     statedb.RunID
	// account is that of the person who picked its candidate, 0 for none.
	account int64
	manual  bool
	saved   bool // its subtitle lies beside the video
	// sure is set when every member compared is the film the trial is for.
	sure bool
}

// spare is an attempt kept while others are tried: its row is t.rows[at]. payload is nil
// where the audio is not asked later.
type spare struct {
	j       *judged
	payload *opened
	aligned aligned
	at      int
	refused bool // by the audio
}

// trackOnly is c without the audio, which is slow and is only tried on what the text track
// has confirmed for none of the attempts.
func trackOnly(c timing.Config) timing.Config {
	c.AudioFallback = false
	return c
}

// outcome is how one attempt ended, short of a run error.
type outcome uint8

const (
	// notAdmitted: the funnel refused the call; no row, no trial used.
	notAdmitted outcome = iota
	// refused: its row carries a refusal.
	refused
	// staged: fetched and aligned, and not deliverable over the held file.
	staged
	delivered
)

func newRunID() statedb.RunID {
	var id statedb.RunID
	_, _ = rand.Read(id[:]) // crypto/rand.Read never fails (Go 1.24, crypto/rand docs)
	return id
}

// attempt fetches p's candidates in rank order until one fits the video or
// maxAttempts were admitted, skipping one this run fetched for another
// pair. When none fits for sure, the first of them is delivered. Delivering
// nothing, it records the attempts and notes why, and for a missing pair
// answers why it was skipped.
func (e *Engine) attempt(ctx context.Context, t *trial, p *pick) (string, error) {
	for _, j := range p.ranked {
		if len(t.rows) == maxAttempts || t.last {
			break
		}
		if t.r.fetched[j.key] {
			continue
		}
		e.step(t.r.inst.ID)
		if o, err := e.try(ctx, t, j); err != nil || o == delivered {
			return e.undelivered(t, err)
		}
	}
	if o, err := e.deliverSpare(ctx, t); err != nil || o == delivered {
		return e.undelivered(t, err)
	}
	return e.settle(ctx, t, p)
}

// undelivered ends a pair's attempts by what its delivery answered: a refusal of the writer
// skips the pair, any other error is the run's. What was fetched and not chosen can serve
// another pair of the run.
func (e *Engine) undelivered(t *trial, err error) (string, error) {
	for _, s := range t.spares {
		delete(t.r.fetched, s.j.key)
	}
	if errors.Is(err, mediawrite.ErrNameContended) || errors.Is(err, mediawrite.ErrOutsideRoot) {
		e.log.Warn("search.delivery.refused", "detail", "the delivery is refused, its pair skipped", "instance_id", t.r.inst.ID, "target", t.want.target, "error", errtext.Line(err), "", errtext.Detail(err))
		return t.skipped(writeSkip(err)), nil
	}
	return "", err
}

// deliverSpare delivers the first of t's spares that may take the place of what is held:
// no measure below the gate says which of them fits better. Where the audio is on it is asked
// for that one, and for the next only when it refuses it.
func (e *Engine) deliverSpare(ctx context.Context, t *trial) (outcome, error) {
	ask := e.timing.AudioFallback && !t.timing.AudioFallback
	t.timing = e.timing
	for _, s := range t.spares {
		if ask {
			if err := e.hear(ctx, t, s); err != nil {
				row := t.take(s)
				return refused, e.ended(ctx, t, &row, err)
			}
		}
		if s.refused || !t.want.deliverable(s.j.standing, s.aligned.Outcome.Verdict) {
			continue
		}
		row := t.take(s)
		row.Refusal = refusalNone
		if err := e.deliver(ctx, t, s.j, &row, &s.aligned); err != nil {
			return refused, err
		}
		return delivered, nil
	}
	return staged, nil
}

// take is s's row, which is none of t's any more.
func (t *trial) take(s *spare) statedb.Download {
	row := t.rows[s.at]
	t.rows = slices.Delete(t.rows, s.at, s.at+1)
	for _, o := range t.spares {
		if o.at > s.at {
			o.at--
		}
	}
	t.spares = slices.DeleteFunc(slices.Clone(t.spares), func(o *spare) bool { return o == s })
	return row
}

// hear holds s against the audio too, and notes on its row what that gives. Its error is
// ctx's or an Align failure that says nothing of s.
func (e *Engine) hear(ctx context.Context, t *trial, s *spare) error {
	var a aligned
	err := e.alignPayload(ctx, t, s.j, s.payload, &a)
	switch row := &t.rows[s.at]; {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, archive.ErrReader): // it was read before
	case err != nil:
		return errtext.Errorf("could not align instance %d's attempt: %w", row.Inst, err)
	case a.refusal != refusalNone:
		s.refused, row.Refusal = true, a.refusal
	default:
		s.aligned, row.Provenance.Facts, row.Provenance.Timing, row.Refusal = a, a.facts, a.Outcome, unreadOf(&a)
	}
	return nil
}

// unreadOf is the refusal of an attempt not saved for a, which nothing has confirmed.
func unreadOf(a *aligned) string {
	if a.failed {
		return RefusalReferenceUnread
	}
	return refusalNone
}

// writeSkip spells a writer refusal that skips the pair.
func writeSkip(err error) string {
	if errors.Is(err, mediawrite.ErrOutsideRoot) {
		return causeOutsideRoot
	}
	return RefusalWriteFailed
}

// skipped is reason for a missing pair, "" for an upgrade, whose pair a
// file still serves.
func (t *trial) skipped(reason string) string {
	if t.want.cur != nil {
		return ""
	}
	return reason
}

// try is one candidate's attempt. A call the funnel refuses uses no trial
// and writes no row; an admitted one adds its row to t, or records t's rows
// itself when ctx ended or Align failed outright, and Deliver records them
// when it is called. A kept archive that gave nothing for a file that cannot
// be read is fetched anew before it is judged. Its error is ctx's, a store's
// or Deliver's.
func (e *Engine) try(ctx context.Context, t *trial, j *judged) (outcome, error) {
	for unread := []byte(nil); ; {
		f, admitted, err := e.fetch(ctx, t, j, unread)
		if !admitted {
			t.refusedBy = err
			return notAdmitted, ctx.Err()
		}
		t.r.fetched[j.key] = true
		if err != nil || ctx.Err() != nil {
			return e.unfetched(ctx, t, j, err)
		}
		var a aligned
		err = e.alignPayload(ctx, t, j, &f.opened, &a)
		if !a.unread || !f.stale || ctx.Err() != nil {
			return e.conclude(ctx, t, j, &f.opened, &a, err)
		}
		unread = f.body
	}
}

// unfetched ends an attempt whose fetch failed with err, or whose ctx ended.
func (e *Engine) unfetched(ctx context.Context, t *trial, j *judged, err error) (outcome, error) {
	row := e.row(t, j)
	if ctx.Err() != nil {
		return refused, e.ended(ctx, t, &row, ctx.Err())
	}
	row.Refusal = fetchRefusal(err)
	e.log.Info("search.fetch.failed", "instance_id", row.Inst, "site", row.Provenance.Provider, "code", row.Refusal, "error", errtext.Line(err), "", errtext.Detail(err))
	t.rows = append(t.rows, row)
	return refused, nil
}

// conclude ends an attempt by what aligning its payload p gave: a, or err. One that does
// not fit for sure is one of t's spares, but for a person's pick.
func (e *Engine) conclude(ctx context.Context, t *trial, j *judged, p *opened, a *aligned, err error) (outcome, error) {
	row := e.row(t, j)
	switch {
	case ctx.Err() != nil:
		return refused, e.ended(ctx, t, &row, ctx.Err())
	case errors.Is(err, archive.ErrReader):
		return e.unfetched(ctx, t, j, err)
	case err != nil:
		return refused, e.ended(ctx, t, &row, errtext.Errorf("could not align instance %d's attempt: %w", row.Inst, err))
	}
	row.Provenance.Facts = a.facts
	if a.refusal != refusalNone {
		row.Refusal = a.refusal
		e.log.Info("search.attempt.refused", "instance_id", row.Inst, "site", row.Provenance.Provider, "code", row.Refusal, "error", errtext.Line(a.cause), "", errtext.Detail(a.cause))
		t.rows = append(t.rows, row)
		return refused, nil
	}
	row.Provenance.Timing = a.Outcome
	if !t.manual && a.Outcome.Verdict == timing.Unverified {
		t.last = !t.timing.Sync ||
			a.Outcome.Method == timing.MethodNone && (a.failed || subsync.Placeable(subsync.DialogueSpans(a.Cues))) // not for its few lines
		if !e.timing.AudioFallback {
			p = nil
		}
		row.Refusal = unreadOf(a)
		t.spares = append(t.spares, &spare{j: j, payload: p, aligned: *a, at: len(t.rows)})
		t.rows = append(t.rows, row)
		return staged, nil
	}
	if err := e.deliver(ctx, t, j, &row, a); err != nil {
		return refused, err
	}
	return delivered, nil
}

// fetch fetches ref's payload through b's binding as class c; admitted
// reports whether the funnel started the call.
func (b *bound) fetch(ctx context.Context, c providercalls.Class, ref provider.Ref) (payload []byte, admitted bool, err error) {
	err = b.binding.Call(ctx, providercalls.Fetch, c, func(ctx context.Context) error {
		admitted = true
		var ferr error
		payload, ferr = b.adapter.Fetch(ctx, ref)
		return ferr
	})
	return payload, admitted, err
}

// fetchRefusal spells an admitted fetch's failure; the request cap's
// refusal is no fact about the subtitle, so the next scan may retry it.
func fetchRefusal(err error) string {
	if f := (*provider.Failure)(nil); errors.As(err, &f) && (f.Kind == provider.NotFound || f.Kind == provider.Permanent && !f.Spent()) {
		return RefusalFetchGone
	}
	return RefusalFetchFailed
}

// row is the attempt row of j in t as fetched, its refusal and timing still unset.
func (e *Engine) row(t *trial, j *judged) statedb.Download {
	c := j.cand
	return statedb.Download{
		At: time.Now(), Target: t.want.target, Variant: t.want.variant, Items: t.r.inst.Items,
		Inst: t.r.inst.ID, Run: t.id, Attempt: len(t.rows) + 1, Candidate: j.key, VideoSize: t.r.version.Size, Account: t.account, Round: t.r.round, Again: e.againOf(c),
		Provenance: statedb.Provenance{
			Provider: string(j.from.entry.ID), Release: c.Release, Facts: j.facts, MatchedBy: c.MatchedBy,
			Fit: j.fit, MachineTranslated: c.MachineTranslated, Manual: t.manual,
		},
	}
}

// ended records t's rows with row as RefusalFetchFailed, so a replay may
// fetch it again, under a context cause cannot end, and returns cause, or
// the store's error when the write failed.
func (e *Engine) ended(ctx context.Context, t *trial, row *statedb.Download, cause error) error {
	row.Refusal = RefusalFetchFailed
	for _, s := range t.spares { // any of them could have been the one
		if !s.refused {
			t.rows[s.at].Refusal = RefusalFetchFailed
		}
	}
	t.rows = append(t.rows, *row)
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), endedRecordTimeout)
	defer cancel()
	if err := e.deps.Store.RecordAttempts(wctx, t.rows); err != nil {
		return errtext.Errorf("could not record instance %d's ended attempts: %w", row.Inst, err)
	}
	return cause
}

// settle closes a pair that delivered nothing: it records t's attempts,
// then notes why on the pair, 8.5's skip when nothing ranked, else the
// last refusal when every attempt was refused for its payload. A fetch
// failure, a staged attempt or a pair whose best candidate was already
// tried notes nothing, keeping the note an earlier run left. Its answer
// is the missing pair's skip: the note, else the last attempt's spelling,
// else the earlier note, else no_candidate.
func (e *Engine) settle(ctx context.Context, t *trial, p *pick) (string, error) {
	inst := t.r.inst.ID
	if len(t.rows) > 0 {
		if err := e.deps.Store.RecordAttempts(ctx, t.rows); err != nil {
			return "", errtext.Errorf("could not record instance %d's attempts: %w", inst, err)
		}
	}
	refusal := t.refusal()
	if len(t.rows) == 0 && p.skip != None {
		b, err := p.skip.MarshalText()
		if err != nil {
			return "", err
		}
		refusal = string(b)
	}
	if refusal != "" {
		if err := e.deps.Store.NoteRefusal(ctx, inst, t.want.target, t.want.variant, refusal); err != nil {
			return "", errtext.Errorf("could not record instance %d's refusal: %w", inst, err)
		}
	}
	reason := cmp.Or(refusal, t.lastRow(), t.want.lastRefusal, whyNotText[NoCandidate])
	return t.skipped(reason), nil
}

// lastRow is the last attempt's refusal, "" for none.
func (t *trial) lastRow() string {
	if len(t.rows) == 0 {
		return ""
	}
	return t.rows[len(t.rows)-1].Refusal
}

// refusal is the last row's spelling when every row is a payload refusal,
// else "".
func (t *trial) refusal() string {
	for i := range t.rows {
		switch t.rows[i].Refusal {
		case RefusalDifferentCut, RefusalFormatUnsupported, RefusalDifferentEpisode, RefusalEpisodeCount, RefusalOrderUndetermined, RefusalFileUndetermined, RefusalIdentityUnconfirmed,
			RefusalReferenceUnread:
		default:
			return ""
		}
	}
	if len(t.rows) == 0 {
		return ""
	}
	return t.rows[len(t.rows)-1].Refusal
}

// deliverable reports whether an attempt of standing st aligned to v is
// delivered: one delivery per pair, but over an
// Unverified file only a verified or trusted result, and over one no
// reference can time only a strict gain or a verified or trusted result.
func (w *want) deliverable(st standing, v timing.Verdict) bool {
	verified := v == timing.Trusted || v == timing.Verified
	switch {
	case w.anyUntried:
		return verified
	case w.gainOrClose:
		return verified || compareStanding(st, *w.cur) < 0
	}
	return true
}
