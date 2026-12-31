package mediasource

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
)

// The probe schedule: one probe is bounded by probeBudget, a failed first
// probe is retried from probeRetryFloor, doubling up to probeMaxAge, and a
// good probe older than probeMaxAge is renewed by the next call.
const (
	probeBudget     = 10 * time.Second
	probeRetryFloor = 30 * time.Second
	probeMaxAge     = time.Hour
)

const opProbe = "Probe"

// maxInstanceBytes bounds Probe.Instance, which is compared whole and so is
// refused rather than cut.
const maxInstanceBytes = 256

// Probe is what one connection check learned: the app's version, the
// instance it reached and what that instance can do now.
type Probe struct {
	// Version is the app's own version text, for logs and health.
	Version string
	// Instance identifies what this entry reads: the app instance and, where
	// the app has several, the library, built from what the app reports and
	// never from the address alone. A cursor and inherited caches belong to
	// one Instance. It is "" when the app reports no stable id, and two ""
	// values prove no continuity.
	Instance     string
	Capabilities Capabilities
}

// Snapshot is the Set's published view of one source.
type Snapshot struct {
	// ProbedAt is when the last good probe answered; zero while unprobed.
	ProbedAt time.Time
	// Err is the last probe's error, nil after a good one.
	Err error
	// RescanEpoch counts, per kind, the changed good probes that answered
	// Rescan false for it, so a reader coalescing several snapshots still
	// sees a confirmed false between two trues; an equal probe confirms
	// nothing new, since its last good one answered the same.
	RescanEpoch map[media.Kind]uint64
	// Probe is the last good probe; zero while Probed is false.
	Probe Probe
	// Generation is bumped by every applied probe that changes Err, Probed
	// or Probe; never reused in a Set.
	Generation uint64
	// Probed is false until the first good probe.
	Probed bool
}

func (s *Snapshot) clone() Snapshot {
	out := *s
	out.Probe.Capabilities = s.Probe.Capabilities.clone()
	out.RescanEpoch = maps.Clone(s.RescanEpoch)
	return out
}

// probeState is one source's probe bookkeeping. started numbers probes as
// they begin and applied is the newest one published, so an answer older
// than a published one is dropped. first is closed when the first attempt
// ends, whatever it answered. renewAfter bars an age renewal until then and
// renewWait is the bar's last length; a good probe clears both, so an
// outage past probeMaxAge renews on a doubling wait, not at every call.
type probeState struct {
	renewAfter time.Time
	first      chan struct{}
	snap       Snapshot
	started    uint64
	applied    uint64
	renewWait  time.Duration
	inflight   int
	mu         sync.Mutex
	outage     bool
	firstDone  bool
	// mismatchGen is the last Generation a capability mismatch re-probed.
	mismatchGen uint64
}

func (p *probeState) snapshot() Snapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.snap.clone()
}

// published reports whether one of p's own probes was published, good or
// failed, so the snapshot is no longer only an inherited one.
func (p *probeState) published() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.applied > 0
}

func (p *probeState) begin() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.started++
	p.inflight++
	return p.started
}

// reserve begins a background probe unless one is running or, for an age
// renewal, the renewal bar has not passed at now, which it then extends.
func (p *probeState) reserve(aged bool, now time.Time) (uint64, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.inflight > 0 || aged && now.Before(p.renewAfter) {
		return 0, false
	}
	if aged {
		p.renewWait = min(max(2*p.renewWait, probeRetryFloor), probeMaxAge)
		p.renewAfter = now.Add(p.renewWait)
	}
	p.started++
	p.inflight++
	return p.started, true
}

// inherit takes prev's last good probe while p has published none, so an
// entry an edit left alone serves at once and keeps its last good view
// through an outage; its own first probe still runs and replaces it.
func (p *probeState) inherit(prev *probeState) {
	prev.mu.Lock()
	was, outage := prev.snap.clone(), prev.outage
	prev.mu.Unlock()
	if !was.Probed {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.snap.Probed {
		return
	}
	err := p.snap.Err
	if p.applied == 0 {
		err, p.outage = was.Err, outage
	}
	gen := p.snap.Generation
	p.snap = was
	p.snap.Err, p.snap.Generation = err, gen+1
	p.endFirst()
}

// finish publishes probe seq's answer unless a later-started one was
// published, answering whether it did and whether the snapshot changed
// beyond ProbedAt; se nil is a good probe. A good answer equal to the
// snapshot's error-free last one changes nothing else, so its readers need
// no wake. Its class sets the outage noteAnswer clears, since a good probe
// is the re-probe an outage owes. good, when set, runs with the replaced
// snapshot once a good probe is published, before any reader can see it.
func (p *probeState) finish(seq uint64, pr *Probe, se *SourceError, at time.Time, good func(prev *Snapshot)) (applied, changed bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	defer p.endFirst()
	p.inflight--
	if seq <= p.applied {
		return false, false
	}
	p.outage = se != nil && (se.Cause == Unreachable || se.Cause == Unauthorized)
	p.applied = seq
	if se != nil {
		p.snap.Generation++
		p.snap.Err = se
		return true, true
	}
	prev := p.snap.clone()
	changed = !prev.Probed || prev.Err != nil || !prev.Probe.equal(pr)
	p.snap.Err, p.snap.Probed, p.snap.Probe, p.snap.ProbedAt = nil, true, *pr, at
	p.renewAfter, p.renewWait = time.Time{}, 0
	if changed {
		p.snap.Generation++
		if p.snap.RescanEpoch == nil {
			p.snap.RescanEpoch = map[media.Kind]uint64{}
		}
		for _, k := range []media.Kind{media.Episode, media.Movie} {
			if !pr.Capabilities.Kinds[k].Rescan {
				p.snap.RescanEpoch[k]++
			}
		}
	}
	if good != nil {
		good(&prev)
	}
	return true, changed
}

// equal compares every field of Probe and its Capabilities.
func (p *Probe) equal(o *Probe) bool {
	a, b := &p.Capabilities, &o.Capabilities
	return p.Version == o.Version && p.Instance == o.Instance && a.Events == b.Events && a.Tags == b.Tags && a.Folders == b.Folders && maps.Equal(a.Kinds, b.Kinds)
}

// endFirst wakes the calls waiting on the first attempt; p.mu is held.
func (p *probeState) endFirst() {
	if !p.firstDone {
		p.firstDone = true
		close(p.first)
	}
}

// Snapshot answers the source's published view; UnknownSource for an id
// the Set does not hold.
func (s *Set) Snapshot(id media.SourceID) (Snapshot, error) {
	src, ok := s.byID[id]
	if !ok {
		return Snapshot{}, &SourceError{Source: id, Op: "Snapshot", Cause: UnknownSource}
	}
	return src.probe.snapshot(), nil
}

// Probe checks the source now and answers its snapshot after the check
// with the check's own error, or, when a later-started check published
// first, that one's; the save check and health read it.
func (s *Set) Probe(ctx context.Context, id media.SourceID) (Snapshot, error) {
	src, ok := s.byID[id]
	if !ok {
		return Snapshot{}, &SourceError{Source: id, Op: opProbe, Cause: UnknownSource}
	}
	err := s.runProbe(ctx, src, src.probe.begin())
	return src.probe.snapshot(), err
}

// runProbe runs probe seq, which begin or reserve numbered, and publishes
// its answer through finish; a probe ended by its caller's cancellation,
// or answering after the Set closed, publishes nothing. A probe a
// later-started one outdated answers the published one's error, so its
// caller never pairs a stale verdict with a newer snapshot.
func (s *Set) runProbe(ctx context.Context, src *source, seq uint64) error {
	pctx, cancel := context.WithTimeout(ctx, probeBudget)
	defer cancel()
	a := &answer{src: src, log: s.log, op: opProbe}
	var pr Probe
	err := a.guard(pctx, func() (err error) { pr, err = src.adapter.Probe(pctx); return err })
	var se *SourceError
	if err != nil {
		mapped := fail(pctx, a, err)
		if errors.Is(mapped, context.Canceled) {
			src.probe.finish(0, nil, nil, time.Time{}, nil)
			return mapped
		}
		se = probeClass(mapped)
	} else {
		se = a.probe(&pr)
	}
	s.lifeMu.Lock()
	var published, changed, outdated bool
	before, beforeOK := src.served()
	if s.closed {
		src.probe.finish(0, nil, nil, time.Time{}, nil)
	} else {
		published, changed = src.probe.finish(seq, &pr, se, time.Now(), func(prev *Snapshot) {
			if !prev.Probed {
				src.settleHeld(pr.Instance)
			}
		})
		outdated = !published
	}
	s.lifeMu.Unlock()
	if changed {
		s.notify(src.id)
		s.rootsMoved(src, before, beforeOK)
	}
	if published {
		s.refreshFolders(src, changed)
	}
	switch {
	case outdated:
		return src.probe.snapshot().Err
	case se != nil:
		return se
	}
	return nil
}

// probeClass keeps the classes a probe proves (a refused credential, an
// address that is not the app, an answer it cannot use) and calls any
// other failure Unreachable.
func probeClass(err error) *SourceError {
	var se *SourceError
	if !errors.As(err, &se) || se == nil {
		return &SourceError{Op: opProbe, Cause: Unreachable, Err: err}
	}
	out := *se
	switch out.Cause {
	case Unauthorized, NotFound, Protocol:
	default:
		out.Cause = Unreachable
	}
	return &out
}

// probe checks a probe's answer: at least one kind, each an Episode or a
// Movie with a defined Listing and Orders on episodes only, and an Instance of bounded text, which is
// compared whole and so never cut.
func (a *answer) probe(p *Probe) *SourceError {
	c := &p.Capabilities
	if len(c.Kinds) == 0 {
		return a.refuse(errtext.Errorf("the source serves no kind"))
	}
	for k, kc := range c.Kinds {
		if k != media.Episode && k != media.Movie {
			return a.refuse(errtext.Errorf("the source serves kind %d", k))
		}
		if kc.Listing > ListConsistent {
			return a.refuse(errtext.Errorf("kind %d declares listing %d", k, kc.Listing))
		}
		if kc.Orders && k != media.Episode {
			return a.refuse(errtext.Errorf("kind %d declares orders, which only episodes have", k))
		}
	}
	if len(p.Instance) > maxInstanceBytes || line(p.Instance, maxInstanceBytes) != p.Instance {
		return a.refuse(errtext.Errorf("the instance is not one line of at most %d bytes", maxInstanceBytes))
	}
	p.Version = line(p.Version, maxTitleBytes)
	*c = c.clone()
	return nil
}

// firstProbe probes src until a good probe is published, the first retry
// after probeRetryFloor and each later one after twice the last wait, at most
// probeMaxAge, since before a good probe no call can succeed to start one. A refused key
// is tried as soon as its wait is over.
// A good answer a later-started failed probe outdated does not end it.
func (s *Set) firstProbe(src *source) {
	wait := probeRetryFloor
	for {
		err := s.runProbe(s.ctx, src, src.probe.begin())
		if s.ctx.Err() != nil || src.probe.snapshot().Probed {
			return
		}
		next := wait
		if se, ok := errors.AsType[*SourceError](err); ok && !se.RetryAt.IsZero() {
			next = time.Until(se.RetryAt)
		}
		if httpclient.SleepCtx(s.ctx, next) != nil {
			return
		}
		wait = min(wait*2, probeMaxAge)
	}
}

// reprobe starts a probe of src in the background unless one is running or
// the Set closed; an age renewal, aged, also waits for its renewal bar.
func (s *Set) reprobe(src *source, aged bool) {
	s.lifeMu.Lock()
	defer s.lifeMu.Unlock()
	if s.closed {
		return
	}
	if seq, ok := src.probe.reserve(aged, time.Now()); ok {
		s.work.Go(func() { _ = s.runProbe(s.ctx, src, seq) })
	}
}

// Renew probes every source again in the background, one probe at a time
// per source, moving nothing but the snapshots; a save of unchanged sources
// calls it.
func (s *Set) Renew() {
	for _, id := range s.ids {
		s.reprobe(s.byID[id], false)
	}
}

// noteAnswer starts a re-probe after a call the source answered: the first
// success after an outage or a refused credential, or an Unsupported answer
// for a capability the last probe declared.
func (s *Set) noteAnswer(src *source, err error) {
	var se *SourceError
	isSE := errors.As(err, &se) && se != nil
	src.probe.mu.Lock()
	recovered := err == nil && src.probe.outage
	switch {
	case err == nil:
		src.probe.outage = false
	case isSE && (se.Cause == Unreachable || se.Cause == Unauthorized):
		src.probe.outage = true
	}
	src.probe.mu.Unlock()
	if recovered || isSE && se.Cause == Unsupported {
		s.reprobe(src, false)
	}
}

// capsMismatch starts one re-probe per snapshot generation for an answer
// the snapshot's capabilities refuse, such as a series in another order
// from a source declaring none: the app may have changed since the probe.
func (s *Set) capsMismatch(src *source, gen uint64) {
	src.probe.mu.Lock()
	fresh := src.probe.mismatchGen != gen
	src.probe.mismatchGen = gen
	src.probe.mu.Unlock()
	if fresh {
		s.reprobe(src, false)
	}
}

// ready answers the source's snapshot for a call, waiting for the first
// probe attempt when none has ended; before a good probe it answers that
// probe's error under op. A good probe older than probeMaxAge starts a
// renewal, at most one per renewal bar, and still serves the call.
func (s *Set) ready(ctx context.Context, src *source, op string) (Snapshot, error) {
	select {
	case <-src.probe.first:
	case <-ctx.Done():
		a := &answer{src: src, log: s.log, op: op}
		return Snapshot{}, fail(ctx, a, ctx.Err())
	}
	snap := src.probe.snapshot()
	if !snap.Probed {
		out := SourceError{Cause: Unreachable}
		var se *SourceError
		if errors.As(snap.Err, &se) && se != nil {
			out = *se
		}
		out.Source, out.Op = src.id, op
		return Snapshot{}, &out
	}
	if time.Since(snap.ProbedAt) >= probeMaxAge {
		s.reprobe(src, true)
	}
	return snap, nil
}

// subscriber is one Subscribe channel: changes mark a source dirty, and its
// pump delivers each dirty source once, so the Set never blocks on a slow
// reader and a reader misses no source changed since its last read.
type subscriber struct {
	out   chan media.SourceID
	wake  chan struct{}
	done  chan struct{}
	dirty []media.SourceID
	once  sync.Once
	mu    sync.Mutex
}

// Subscribe answers a channel naming each source whose snapshot changed,
// coalesced per source, and the function ending it; the channel closes
// when it ends or the Set closes. A reader subscribes before it reads its
// first Snapshot, so no change between the two is missed, and reads the
// state with Snapshot, never from the channel.
func (s *Set) Subscribe() (changed <-chan media.SourceID, cancel func()) {
	sub := &subscriber{out: make(chan media.SourceID), wake: make(chan struct{}, 1), done: make(chan struct{})}
	s.lifeMu.Lock()
	defer s.lifeMu.Unlock()
	if s.closed {
		close(sub.out)
		return sub.out, func() {}
	}
	s.subs = append(s.subs, sub)
	s.work.Go(sub.pump)
	return sub.out, sub.stop
}

func (sub *subscriber) stop() { sub.once.Do(func() { close(sub.done) }) }

func (sub *subscriber) mark(id media.SourceID) {
	sub.mu.Lock()
	if !slices.Contains(sub.dirty, id) {
		sub.dirty = append(sub.dirty, id)
	}
	sub.mu.Unlock()
	select {
	case sub.wake <- struct{}{}:
	default:
	}
}

// pump pops a dirty source before sending it, so a change marked during
// the send is delivered again rather than folded into one already read.
// out is unbuffered, so a send is a read and an unread source holds at
// most two wakes: the one being sent and one marked after it was popped.
func (sub *subscriber) pump() {
	defer close(sub.out)
	for {
		sub.mu.Lock()
		if len(sub.dirty) == 0 {
			sub.mu.Unlock()
			select {
			case <-sub.wake:
				continue
			case <-sub.done:
				return
			}
		}
		id := sub.dirty[0]
		sub.dirty = sub.dirty[1:]
		sub.mu.Unlock()
		select {
		case sub.out <- id:
		case <-sub.done:
			return
		}
	}
}

func (s *Set) notify(id media.SourceID) {
	s.lifeMu.Lock()
	subs := slices.Clone(s.subs)
	s.lifeMu.Unlock()
	for _, sub := range subs {
		sub.mark(id)
	}
}
