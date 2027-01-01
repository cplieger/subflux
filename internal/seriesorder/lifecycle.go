package seriesorder

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

const (
	// freshFor is the age of a root's last successful fetch that asks the
	// catalogue again, since a new order there moves the index while no
	// listed episode changes.
	freshFor = 7 * 24 * time.Hour
	// titleRetryAfter bars a failed title request per root, reading and
	// language, so an outage costs one request an hour, not one a pass.
	titleRetryAfter = time.Hour
	// joinBudget bounds one Join's catalogue requests, a few that each answer
	// in under a second, so a whole pass, which has no deadline, waits at
	// most this per root, and a batch root keeps half of scan's 60 s.
	joinBudget = 30 * time.Second
	// hungFor bars every catalogue request after a Join's budget passed, so
	// a hung catalogue costs one joinBudget per 10 minutes, not one per root.
	hungFor = 10 * time.Minute
	// unseenFor drops the state of a root no Join asked for, one its source
	// no longer lists; every whole pass asks for each listed root.
	unseenFor = freshFor
)

// rootState is what the service remembers of one source's root between
// Joins; a restart loses it, which costs such a root one more fetch.
type rootState struct {
	seen        time.Time // the last use
	fact        *listFact
	titles      map[titleKey]titleMemo
	titleWarned map[string]bool
	// fetchWarned and disagreeWarned hold one WARN per failure or
	// disagreement streak.
	fetchWarned, disagreeWarned bool
}

func (st *rootState) idle() bool {
	return st.fact == nil && len(st.titles) == 0 && len(st.titleWarned) == 0 && !st.fetchWarned && !st.disagreeWarned
}

// listFact is a list a successful fetch disagreed with: asking again
// cannot bring it into step until the source refreshes it or the age passes.
// unknown is that fetch lacking the list's order, or the series.
type listFact struct {
	at      time.Time
	hash    [32]byte
	unknown bool
}

type titleKey struct {
	lang    string
	fetched int64 // the reading's Catalogue.Fetched
}

// titleMemo is a completion's outcome for one reading and language, held
// while the root keeps the reading so an unread pass, which stores nothing,
// asks nothing again: set added, else barred until until, or for the reading
// when until is zero.
type titleMemo struct {
	until time.Time
	set   *mediasource.TitleSet
}

// Forget drops src's per-root memos and warning streaks, for a source
// whose scope bumped: its native roots may now be another instance's. Call
// it once the source's older scan has stopped joining.
func (s *Service) Forget(src media.SourceID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range s.roots {
		if id.src == src {
			delete(s.roots, id)
		}
	}
}

func (s *Service) with(id rootID, f func(*rootState)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	st := s.roots[id]
	if st == nil {
		st = &rootState{titles: map[titleKey]titleMemo{}, titleWarned: map[string]bool{}}
		s.roots[id] = st
	}
	st.seen = now
	s.dropUnseen(now)
	f(st)
}

// dropUnseen drops, once a day, the state of each root unseenFor unasked.
// s.mu is held.
func (s *Service) dropUnseen(now time.Time) {
	if now.Sub(s.dropped) < 24*time.Hour {
		return
	}
	s.dropped = now
	for id, st := range s.roots {
		if now.Sub(st.seen) >= unseenFor {
			delete(s.roots, id)
		}
	}
}

// dueFetch is the fetch rule: a root in another order than the key order
// while the credential is not proven, a newest kept reading that is
// Partial, a last successful fetch freshFor old, or a list no kept reading
// agrees with that the list fact does not hold (no reading kept included).
// Only the newest reading's Partial counts, since a later complete fetch
// read every order an older one missed.
func (s *Service) dueFetch(id rootID, l *listing, kept []mediasource.SeriesEvidence, now time.Time) bool {
	if !l.q.Order.KeyOrder && !s.isProven() {
		return true
	}
	var last time.Time
	if n := len(kept); n > 0 {
		if kept[n-1].Catalogue.Partial {
			return true
		}
		last = kept[n-1].Catalogue.Fetched
	}
	var fact *listFact
	s.with(id, func(st *rootState) { fact = st.fact })
	if fact != nil && fact.at.After(last) {
		last = fact.at
	}
	if !last.IsZero() && now.Sub(last) >= freshFor {
		return true
	}
	if l.agreesWithAny(kept) {
		return false
	}
	return fact == nil || fact.hash != l.hash
}

// complete adds each of langs r lacks, one aired request per language
// unless a memo answers it, until ctx ends.
func (s *Service) complete(ctx context.Context, q *mediasource.JoinQuery, r *mediasource.SeriesEvidence, langs []string) {
	for _, lang := range langs {
		if ctx.Err() != nil {
			return
		}
		if slices.ContainsFunc(r.Titles, func(t mediasource.TitleSet) bool { return t.Language == lang }) {
			continue
		}
		if set := s.titlesIn(ctx, q, &r.Catalogue, lang); set != nil {
			addTitles(r, *set)
		}
	}
}

// titlesIn is c's title set in lang from its memo or one aired request: nil
// when barred, failed or read against another aired list. A request ctx
// ended leaves no memo, so the next Join asks it again.
func (s *Service) titlesIn(ctx context.Context, q *mediasource.JoinQuery, c *mediasource.Catalogue, lang string) *mediasource.TitleSet {
	id, key := idOf(q), titleKey{lang: lang, fetched: c.Fetched.UnixNano()}
	var memo titleMemo
	var memoed bool
	s.with(id, func(st *rootState) { memo, memoed = st.titles[key] })
	if memoed && (memo.set != nil || memo.until.IsZero() || time.Now().Before(memo.until)) {
		return memo.set
	}
	eps, found, err := s.rd.Titles(ctx, q.ID, lang)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		s.with(id, func(st *rootState) {
			st.titles[key] = titleMemo{until: time.Now().Add(titleRetryAfter)}
			if !st.titleWarned[lang] {
				st.titleWarned[lang] = true
				s.log.Warn("order.titles.unanswered", "detail", "the episode list did not answer a series' titles; they are asked again in an hour",
					"source_id", q.Source, "series_id", q.ID, "language", lang, "error", errtext.Line(err), "", errtext.Detail(err))
			}
		})
		return nil
	}
	memo = titleMemo{}
	switch {
	case !found:
		memo.set = &mediasource.TitleSet{Language: lang}
	case sameAired(c, eps):
		ts := titleSet(lang, eps)
		memo.set = &ts
	}
	s.with(id, func(st *rootState) {
		st.titles[key] = memo
		delete(st.titleWarned, lang)
	})
	return memo.set
}

// addTitles inserts ts in r's ascending languages, never writing a backing
// array r shares with its caller.
func addTitles(r *mediasource.SeriesEvidence, ts mediasource.TitleSet) {
	i, _ := slices.BinarySearchFunc(r.Titles, ts.Language, func(t mediasource.TitleSet, lang string) int {
		switch {
		case t.Language < lang:
			return -1
		case t.Language > lang:
			return 1
		}
		return 0
	})
	r.Titles = slices.Insert(slices.Clone(r.Titles), i, ts)
}

// choose is the lifecycle table's choose step over cands, the kept readings
// then any fetched one, oldest first, and the list fact's transitions.
func (s *Service) choose(l *listing, cands []mediasource.SeriesEvidence, fetched bool, fetchErr error) ([]mediasource.Joined, *mediasource.RootEvidence, error) {
	id := idOf(l.q)
	chosen := -1
	for i := len(cands) - 1; i >= 0; i-- {
		if l.agrees(&cands[i]) {
			chosen = i
			break
		}
	}
	unknown := s.noteFact(l, cands, chosen, fetched) && fetchErr == nil
	kept := cands
	if fetched {
		kept = cands[:len(cands)-1]
	}
	if chosen < 0 {
		if !l.q.Order.KeyOrder {
			s.prune(id, kept)
			if unknown {
				return nil, nil, s.unknown(l, errtext.Say("%s's episode list does not list the series' order", s.name))
			}
			return nil, nil, s.unavailable(l, cands, fetchErr)
		}
		if len(cands) == 0 {
			joined, _ := l.joined(nil)
			s.prune(id, nil)
			return joined, nil, nil
		}
		chosen = len(cands) - 1
	}
	ev := &mediasource.RootEvidence{Bound: cands[chosen]}
	readings := []mediasource.SeriesEvidence{cands[chosen]}
	if last := len(cands) - 1; last > chosen {
		held := cands[last]
		ev.Held = &held
		readings = append(readings, held)
	}
	s.with(id, func(st *rootState) { st.disagreeWarned = false })
	s.prune(id, readings)
	joined, unplaced := l.joined(&cands[chosen])
	if unplaced > 0 {
		s.log.Warn("order.episodes.unplaced", "detail", "some episodes have no place in the ordinary order of the episode list, and each is kept by its own id, or stays unidentified without one",
			"source_id", l.q.Source, "series_id", l.q.ID, "episodes", unplaced)
	}
	return joined, ev, nil
}

// noteFact is the list fact's transitions after choose picked chosen of
// cands, and whether the fact holds that the list's order is unknown.
func (s *Service) noteFact(l *listing, cands []mediasource.SeriesEvidence, chosen int, fetched bool) (unknown bool) {
	s.with(idOf(l.q), func(st *rootState) {
		switch {
		case chosen >= 0:
			st.fact = nil
		case fetched:
			newest := &cands[len(cands)-1]
			ix := l.index(newest)
			st.fact = &listFact{at: newest.Catalogue.Fetched, hash: l.hash, unknown: !ix.known}
		}
		unknown = chosen < 0 && st.fact != nil && st.fact.hash == l.hash && st.fact.unknown
	})
	return unknown
}

// unavailable is the error of a root in another order than aired whose list
// agrees with no reading after every fetch the rules allow.
func (s *Service) unavailable(l *listing, cands []mediasource.SeriesEvidence, fetchErr error) error {
	switch {
	case errors.Is(fetchErr, s.errHung):
		return &unavailableError{reason: errtext.Say("%w", s.errHung), cause: fetchErr}
	case fetchErr != nil:
		return &unavailableError{reason: errtext.Say("%w", fetchErr), cause: fetchErr}
	}
	var newest *mediasource.SeriesEvidence
	if n := len(cands); n > 0 {
		newest = &cands[n-1]
	}
	n := l.disagreeing(newest)
	app := errtext.Own(l.q.Display)
	reason := errtext.Say("%d episodes are listed otherwise than %s's episode list lists them; refresh the series in %s to bring them into step", n, s.name, app)
	if n == 1 {
		reason = errtext.Say("1 episode is listed otherwise than %s's episode list lists it; refresh the series in %s to bring it into step", s.name, app)
	}
	s.with(idOf(l.q), func(st *rootState) {
		if !st.disagreeWarned {
			st.disagreeWarned = true
			s.log.Warn("order.series.mismatched", "detail", "a series is listed otherwise than its episode list lists it, so its key-order places cannot be read",
				"source_id", l.q.Source, "series_id", l.q.ID, "episodes", n)
		}
	})
	return &unavailableError{reason: reason}
}

// unknown is the error of a root whose order the catalogue does not list, warned
// once per streak. The WARN and error never name Order.Catalogue, the
// source's text, which a faulty source can fill with its credential.
func (s *Service) unknown(l *listing, reason errtext.Said) error {
	s.with(idOf(l.q), func(st *rootState) {
		if !st.disagreeWarned {
			st.disagreeWarned = true
			s.log.Warn("order.series.unknown", "detail", "the episode list does not list a series' order, so its episodes stay unidentified",
				"source_id", l.q.Source, "series_id", l.q.ID, "reason", reason.String())
		}
	})
	return &unknownError{reason: reason}
}

// prune drops the title memos of readings the root no longer keeps, and the
// root's state once it holds nothing.
func (s *Service) prune(id rootID, keep []mediasource.SeriesEvidence) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.roots[id]
	if st == nil {
		return
	}
	kept := func(fetched int64) bool {
		return slices.ContainsFunc(keep, func(r mediasource.SeriesEvidence) bool { return r.Catalogue.Fetched.UnixNano() == fetched })
	}
	for k := range st.titles {
		if !kept(k.fetched) {
			delete(st.titles, k)
		}
	}
	if st.idle() {
		delete(s.roots, id)
	}
}

// unavailableError wraps mediasource.ErrOrderUnavailable; its text is the
// reason alone, an errtext.Sentence.
type unavailableError struct {
	cause  error
	reason errtext.Said
}

func (e *unavailableError) Error() string      { return e.reason.String() }
func (e *unavailableError) Said() errtext.Said { return e.reason }

func (e *unavailableError) Unwrap() []error {
	if e.cause == nil {
		return []error{mediasource.ErrOrderUnavailable}
	}
	return []error{mediasource.ErrOrderUnavailable, e.cause}
}

// unknownError wraps mediasource.ErrOrderUnknown; its text is the reason,
// an errtext.Sentence.
type unknownError struct{ reason errtext.Said }

func (e *unknownError) Error() string      { return e.reason.String() }
func (e *unknownError) Said() errtext.Said { return e.reason }

func (*unknownError) Unwrap() error { return mediasource.ErrOrderUnknown }
