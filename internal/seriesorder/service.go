// Package seriesorder is a scheme's order catalogue: it joins a source's
// episode list to the scheme's key order through a Reader's lists of the
// same series, TVDB's over SkyHook among them, and keeps the lifecycle of
// each root's evidence, the readings its keys come from, which statedb
// stores with the root record.
package seriesorder

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// Store is what the service reads; *statedb.Store implements it. Policy is
// the policy in force, whose targets are title languages of every root.
type Store interface {
	RootEvidence(ctx context.Context, src media.SourceID, root mediasource.NativeRef) (mediasource.RootEvidence, bool, error)
	Policy() language.Policy
}

// Service is the aired join and the search read of each root's evidence. A
// root joins only inside its source's scan loop, so its evidence has one
// writer at a time; mu never covers a request.
type Service struct {
	hungUntil time.Time // guarded by mu
	dropped   time.Time // dropUnseen's last run, guarded by mu
	rd        Reader
	store     Store
	log       *slog.Logger
	roots     map[rootID]*rootState // guarded by mu
	// errHung and outOfTime are the reasons of a hung catalogue and of a
	// root read out of time, in the reader's name.
	errHung, outOfTime error
	name               errtext.Value
	mu                 sync.Mutex
	// proven is a fetch having answered since the Service's start or the
	// last refusal, always true for a reader with no credential: until it
	// holds, a root in another order than the key order fetches at each
	// Join, so a refused credential preserves every such root at its next
	// read, not when its kept reading ages. Guarded by mu.
	proven bool
}

type rootID struct {
	src  media.SourceID
	root mediasource.NativeRef
}

func idOf(q *mediasource.JoinQuery) rootID { return rootID{root: q.Root, src: q.Source} }

// New is the service over rd and store; a nil log is slog.Default.
func New(rd Reader, store Store, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	name := errtext.Own(rd.Name())
	return &Service{
		rd: rd, store: store, log: log.With("catalogue", rd.Name()), roots: map[rootID]*rootState{}, name: name, proven: !rd.Credentialed(),
		errHung: errtext.Errorf("%s's episode list did not answer within %d seconds; it is asked again %d minutes later",
			name, joinBudget/time.Second, hungFor/time.Minute),
		outOfTime: errtext.Errorf("%s's episode list was not asked, since the scan ran out of time reading the root; it is asked again at the next pass", name),
	}
}

// Scheme is the scheme the reader's readings number.
func (s *Service) Scheme() media.Scheme { return s.rd.Scheme() }

// Join answers one Joined per listed episode of q, in order, from the newest
// reading q's list agrees with, and the root's evidence after it, fetching
// first when dueFetch says to. Under another order than the key order, a
// series the catalogue lacks with no kept reading agreeing, or a newest
// reading without q.Order.Catalogue, wraps mediasource.ErrOrderUnknown; a list
// agreeing with no reading, a refused credential, or ctx's deadline passing in
// the root's read wraps ErrOrderUnavailable, with no evidence. A store failure
// or cancelled ctx is its own error; a deadline while asking is a failed fetch.
func (s *Service) Join(ctx context.Context, q mediasource.JoinQuery) ([]mediasource.Joined, *mediasource.RootEvidence, error) {
	l := newListing(&q)
	kept, err := s.kept(ctx, &q)
	switch {
	case errors.Is(err, context.DeadlineExceeded) && errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, nil, &unavailableError{reason: errtext.Say("%w", s.outOfTime), cause: err}
	case err != nil:
		return nil, nil, err
	}
	cctx, cancel := context.WithTimeoutCause(ctx, joinBudget, s.errHung)
	defer cancel()
	hung := s.hung(time.Now())
	langs := titleLanguages(q.Language, targetTags(s.store.Policy()))
	if !hung {
		for i := range kept {
			s.complete(cctx, &q, &kept[i], langs)
		}
	}
	due := s.dueFetch(idOf(&q), &l, kept, time.Now())
	var r mediasource.SeriesEvidence
	if due {
		r, err = s.refresh(cctx, &q, kept, langs, hung)
		s.prove(err)
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return nil, nil, ctx.Err()
	}
	budgetPassed := errors.Is(context.Cause(cctx), s.errHung)
	if budgetPassed {
		s.markHung(time.Now())
	}
	if errors.Is(err, ErrNoSeries) && !q.Order.KeyOrder && !l.agreesWithAny(kept) {
		return nil, nil, s.noSeries(&l, kept, err)
	}
	err = s.fetchFailure(err, budgetPassed)
	switch {
	case !due:
		return s.choose(&l, kept, false, nil)
	case err != nil:
		return s.failedFetch(&l, kept, err)
	}
	s.with(idOf(&q), func(st *rootState) { st.fetchWarned = false })
	return s.choose(&l, append(slices.Clone(kept), r), true, nil)
}

// failedFetch answers a root from kept after a fetch failed with err, warned
// once per streak; a refused credential answers a root in another order
// than the key order unavailable, whatever kept agrees with.
func (s *Service) failedFetch(l *listing, kept []mediasource.SeriesEvidence, err error) ([]mediasource.Joined, *mediasource.RootEvidence, error) {
	s.with(idOf(l.q), func(st *rootState) {
		if !st.fetchWarned {
			st.fetchWarned = true
			s.log.Warn("order.series.unread", "detail", "no new reading of a series' episode list",
				"source_id", l.q.Source, "series_id", l.q.ID, "error", errtext.Line(err), "", errtext.Detail(err))
		}
	})
	if errors.Is(err, mediasource.ErrCatalogueRefused) && !l.q.Order.KeyOrder {
		s.prune(idOf(l.q), kept)
		return nil, nil, s.unavailable(l, kept, err)
	}
	return s.choose(l, kept, false, err)
}

// fetchFailure is a failed fetch's error in the words its reason shows.
func (s *Service) fetchFailure(err error, budgetPassed bool) error {
	switch {
	case err == nil, errors.Is(err, s.errHung), errors.Is(err, ErrNoSeries):
		return err
	case budgetPassed:
		return errtext.Errorf("%w: %w", s.errHung, err)
	case errors.Is(err, mediasource.ErrCatalogueRefused):
		return errtext.Errorf("%s refused the token in subflux's settings (%w): check it there", s.name, err)
	}
	return errtext.Errorf("%s's episode list did not answer: %w; it is asked again at the next pass", s.name, err)
}

// noSeries is the unknown error of a root in another order whose series
// the catalogue lists none of and whose list agrees with no kept reading, held
// as a list fact so the next pass asks again only when the list changes or
// the age passes.
func (s *Service) noSeries(l *listing, kept []mediasource.SeriesEvidence, err error) error {
	s.with(idOf(l.q), func(st *rootState) { st.fact = &listFact{at: time.Now(), hash: l.hash, unknown: true} })
	s.prune(idOf(l.q), kept)
	return s.unknown(l, errtext.Say("%w", err))
}

// refresh is a new reading of q's series with its title languages after the
// newest of kept; errHung, asking nothing, while hung.
func (s *Service) refresh(ctx context.Context, q *mediasource.JoinQuery, kept []mediasource.SeriesEvidence, langs []string, hung bool) (mediasource.SeriesEvidence, error) {
	if hung {
		return mediasource.SeriesEvidence{}, s.errHung
	}
	var after time.Time
	if n := len(kept); n > 0 {
		after = kept[n-1].Catalogue.Fetched
	}
	r, err := s.fetch(ctx, q, after)
	if err == nil {
		s.complete(ctx, q, &r, langs)
	}
	return r, err
}

func (s *Service) isProven() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.proven
}

// prove records a fetch's outcome in proven: an answer proves the
// credential, a refusal unproves it, and an outage tells nothing.
func (s *Service) prove(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case err == nil, errors.Is(err, ErrNoSeries):
		s.proven = true
	case errors.Is(err, mediasource.ErrCatalogueRefused):
		s.proven = false
	}
}

// hung reports whether the catalogue is barred at now.
func (s *Service) hung(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return now.Before(s.hungUntil)
}

func (s *Service) markHung(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hungUntil = now.Add(hungFor)
}

// kept is the root's stored readings, oldest first; evidence for another
// series, left by a corrected series id, counts as none.
func (s *Service) kept(ctx context.Context, q *mediasource.JoinQuery) ([]mediasource.SeriesEvidence, error) {
	ev, found, err := s.store.RootEvidence(ctx, q.Source, q.Root)
	if err != nil || !found || ev.Bound.Catalogue.Scheme != s.rd.Scheme() || ev.Bound.Catalogue.ID != q.ID {
		return nil, err
	}
	kept := []mediasource.SeriesEvidence{ev.Bound}
	if ev.Held != nil {
		kept = append(kept, *ev.Held)
	}
	return kept, nil
}
