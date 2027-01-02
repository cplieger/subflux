package search

import (
	"context"
	"errors"
	"time"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/providercalls"
	"github.com/cplieger/subflux/internal/rank"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// The engine's bounds and causes, for the external tests.
const (
	RunsInFlight         = runsInFlight
	ItemRunsInFlight     = itemRunsInFlight
	StoreRetryMax        = storeRetryMax
	NoResultInitial      = noResultInitial
	MaxCandidates        = maxCandidates
	MaxHandles           = maxHandles
	MaxHandlesPerOwner   = maxHandlesPerOwner
	CauseSettingsChanged = causeSettingsChanged
	CloseTimeout         = closeTimeout
	KeptBytes            = keptBytes
)

// Picked is one wanted pair as a run ranks it.
type Picked struct {
	Target  language.Tag
	Ranked  []Ranked
	Variant language.Variant
	Skip    WhyNot
	// Upgrade: the pair is held by a file the run would replace.
	Upgrade bool
}

// Ranked is one usable candidate, in rank order.
type Ranked struct {
	Provider provider.ProviderID
	Release  string
	Facts    rank.Facts
	Fit      rank.Fit
}

// PickFor runs w up to the pick; nil when the run plans nothing.
func PickFor(ctx context.Context, e *Engine, w statedb.Work) ([]Picked, error) {
	r, picks, err := e.toPick(ctx, w)
	switch {
	case errors.Is(err, errInstanceGone), errors.Is(err, errUnplaced):
		return nil, nil
	case err != nil || r == nil:
		return nil, err
	}
	out := make([]Picked, 0, len(picks))
	for _, p := range picks {
		got := Picked{Target: p.want.target, Variant: p.want.variant, Skip: p.skip, Upgrade: p.want.cur != nil}
		for _, j := range p.ranked {
			got.Ranked = append(got.Ranked, Ranked{Provider: j.from.entry.ID, Release: j.cand.Release, Facts: j.facts, Fit: j.fit})
		}
		out = append(out, got)
	}
	return out, nil
}

// FetchFor fetches ref of e's first provider as an episode's attempt does.
func FetchFor(ctx context.Context, e *Engine, ref string) {
	from, c := &e.providers[0], &provider.Candidate{Ref: provider.NewRef(ref)}
	t := &trial{r: &run{subject: subject{kind: media.Episode}}, class: providercalls.Interactive}
	_, _, _ = e.fetch(ctx, t, &judged{offer: &offer{from: from, cand: c, key: attemptKey(from.entry.ID, c.Ref)}}, nil)
}

// RunFor runs w through its attempts and deliveries.
func RunFor(ctx context.Context, e *Engine, w statedb.Work) error {
	_, err := e.work(ctx, w)
	return err
}

// RunFunc is one row's run.
type RunFunc = func(ctx context.Context, w statedb.Work) error

// KeepAndRead is c as the history keeps it, and that read back.
func KeepAndRead(c *provider.Candidate) ([]byte, provider.Candidate, error) {
	b := (&Engine{}).againOf(c)
	back, err := readAgain(b)
	return b, back, err
}

// OnMoved has e tell moved.
func OnMoved(e *Engine, moved func()) { e.deps.Moved = moved }

// WrapRun has Drain run each row through wrap of e's own run.
func WrapRun(e *Engine, wrap func(RunFunc) RunFunc) {
	inner := e.run
	e.run = func(ctx context.Context, w statedb.Work) (runReport, error) {
		var rep runReport
		err := wrap(func(ctx context.Context, w statedb.Work) error {
			var err error
			rep, err = inner(ctx, w)
			return err
		})(ctx, w)
		return rep, err
	}
}

// NextFunc is the drainer's read of the work queue.
type NextFunc = func(ctx context.Context, limit int) ([]statedb.Work, error)

// WrapNext has Drain read the queue through wrap of e's own read.
func WrapNext(e *Engine, wrap func(NextFunc) NextFunc) { e.next = wrap(e.next) }

// BeginFunc is the status store's Begin.
type BeginFunc = func(ctx context.Context, job status.Job, stop func()) (status.Job, error)

// WrapBegin has e begin its jobs through wrap of the status store's Begin.
func WrapBegin(e *Engine, wrap func(BeginFunc) BeginFunc) { e.begin = wrap(e.begin) }

// DeliverFunc is the writer's Deliver.
type DeliverFunc = func(ctx context.Context, d mediawrite.Delivery) (statedb.FileRecord, error)

// WrapDeliver has e deliver through wrap of the writer's Deliver.
func WrapDeliver(e *Engine, wrap func(DeliverFunc) DeliverFunc) { e.deliverTo = wrap(e.deliverTo) }

// Pack is an opened archive, and OpenFunc is archive.Open.
type (
	Pack     = pack
	OpenFunc = func(ctx context.Context, data []byte) (Pack, error)
)

// WrapOpen has e open archives through wrap of archive.Open.
func WrapOpen(e *Engine, wrap func(OpenFunc) OpenFunc) { e.openArchive = wrap(e.openArchive) }

// FillHandles has e hold placeholder handles until MaxHandles are held,
// MaxHandlesPerOwner per owner from owner 1000 on.
func FillHandles(e *Engine) {
	for o := int64(1000); ; o++ {
		e.handles.mu.Lock()
		free := MaxHandles - len(e.handles.byHandle)
		e.handles.mu.Unlock()
		if free == 0 {
			return
		}
		hs := make([]*held, min(free, MaxHandlesPerOwner))
		for i := range hs {
			hs[i] = &held{}
		}
		if _, err := e.handles.insert(o, hs, time.Now()); err != nil {
			panic(err)
		}
	}
}

// BeginDrain sets e's draining flag alone, as Drain's stop does first,
// before it drops the handles and waits.
func BeginDrain(e *Engine) {
	e.mu.Lock()
	e.draining = true
	e.mu.Unlock()
}

// DownloadCauses is every cause a Download job ends with but the refusals of a
// comparison of an archive's files, in its wire
// spelling.
var DownloadCauses = []string{
	RefusalFormatUnsupported, causeProviderFailed, causeArchiveUnread,
	causeSettingsChanged, causeMediaRootUnavailable, causeOutsideRoot, causeOrderUnavailable, causeWriteFailed,
	causeInstanceUnknown,
}
