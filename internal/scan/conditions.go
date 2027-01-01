package scan

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
)

// condKind is a condition's place in its source condition: the first
// kind is the cause and the rest are counted.
type condKind uint8

const (
	condCredentials condKind = iota
	condFailure
	condUnserved
	condCatalogue
	condConflict
	// condOrder is no part of the source condition: it has its own.
	condOrder
)

// causes are each kind's cause fact.
var causes = [...]health.Text{
	condCredentials: status.CauseCredentials,
	condFailure:     status.CauseFailed,
	condUnserved:    status.CauseUnserved,
	condCatalogue:   status.CauseCatalogue,
	condConflict:    status.CauseConflict,
}

// condition is one reason the source condition is raised; root names the
// root a catalogue refused subflux's token for, title its title and scheme
// the catalogue's.
type condition struct {
	retryAt time.Time // when a refused key is sent again, zero for never
	title   string
	root    mediasource.NativeRef
	kind    condKind
	scheme  media.Scheme
}

// catalogues are the catalogue facts a root's scheme names.
var catalogues = map[media.Scheme]health.Text{
	media.TVDB: status.CatalogueTVDB,
	media.TMDB: status.CatalogueTMDB,
}

// conditionFacts are the source condition's facts over cs, nil when cs is
// empty: the first kind's cause, its catalogue and its series when it names
// one, and how many conditions follow it.
func conditionFacts(cs []condition) health.Facts {
	if len(cs) == 0 {
		return nil
	}
	first := slices.MinFunc(cs, func(a, b condition) int { return cmp.Compare(a.kind, b.kind) })
	var f health.Facts
	f.SetText(status.FactCause, causes[first.kind])
	f.SetNumber(status.FactOtherCount, float64(len(cs)-1))
	if c, ok := catalogues[first.scheme]; ok {
		f.SetText(status.FactCatalogue, c)
	}
	if !first.retryAt.IsZero() {
		f.SetInstant(status.FactRetryAt, first.retryAt)
	}
	if first.kind == condCatalogue && first.title != "" {
		f.SetText(status.FactSeries, health.Text(first.title))
	}
	return f
}

// sourceCondition is a source failure's condition: a refused credential
// first, then any other failure, then a setting the source no longer serves.
func sourceCondition(se *mediasource.SourceError) condition {
	kind := condFailure
	switch _, unserved := errors.AsType[*mediasource.UnservedSettingError](se); {
	case unserved:
		kind = condUnserved
	case se.Cause == mediasource.Unauthorized:
		kind = condCredentials
	}
	return condition{kind: kind, retryAt: se.RetryAt}
}

// orderFacts are the facts of the series whose order cannot be read now, nil when
// waiting is empty.
func orderFacts(waiting []condition) health.Facts {
	if len(waiting) == 0 {
		return nil
	}
	var f health.Facts
	f.SetNumber(status.FactOtherCount, float64(len(waiting)-1))
	if first := slices.MinFunc(waiting, func(a, b condition) int { return cmp.Compare(a.title, b.title) }); first.title != "" {
		f.SetText(status.FactSeries, health.Text(first.title))
	}
	return f
}

// preservedCondition is the condition of the root ref titled title that is
// preserved for cause: a token scheme's catalogue refused, or an order nobody can
// read now.
func preservedCondition(ref mediasource.NativeRef, title string, scheme media.Scheme, cause mediasource.Cause) condition {
	c := condition{kind: condOrder, root: ref, title: title, scheme: scheme}
	if cause == mediasource.Unauthorized {
		c.kind = condCatalogue
	}
	return c
}

// storedConditions are the conditions the store holds for a source: a conflict
// per claimant set of two or more, and one per preserved root.
func storedConditions(sc *statedb.StoredConditions) []condition {
	out := make([]condition, 0, sc.Conflicts+len(sc.Preserved))
	for range sc.Conflicts {
		out = append(out, condition{kind: condConflict})
	}
	for _, p := range sc.Preserved {
		out = append(out, preservedCondition(p.Root, p.Title, p.Scheme, p.Cause))
	}
	return out
}

// refreshStored reads the store's conditions for the source again once a
// write may have moved them; a failed read keeps the last ones.
func (l *loop) refreshStored(ctx context.Context) {
	if !l.storedStale {
		return
	}
	sc, err := l.s.store.SourceConditions(ctx, l.src)
	if err != nil {
		if ctx.Err() == nil {
			l.s.log.Warn("source.conditions.unread", "source_id", l.src, "error", errtext.Line(err))
		}
		return
	}
	l.stored, l.storedStale = storedConditions(&sc), false
	l.storedHeld = make(map[mediasource.NativeRef]string, len(sc.Preserved))
	for i := range sc.Preserved {
		l.storedHeld[sc.Preserved[i].Root] = sc.Preserved[i].Title
	}
}

// isOrderUnavailable reports whether se preserved a root, a condition of
// its own rather than a failure of the source.
func isOrderUnavailable(se *mediasource.SourceError) bool {
	return errors.Is(se, mediasource.ErrOrderUnavailable)
}

// noteHeld puts together the titles that wait for their order, in order.
func (l *loop) noteHeld() {
	held := maps.Clone(l.storedHeld)
	if held == nil {
		held = map[mediasource.NativeRef]string{}
	}
	for ref, r := range l.retry {
		if oe, ok := errors.AsType[*mediasource.OrderUnavailableError](r.err); ok {
			held[ref] = oe.Title
		}
	}
	titles := slices.Sorted(maps.Values(held))
	l.noOrder.Store(&titles)
}

// Held answers the titles of src's series whose episode order nobody can tell now.
// subflux keeps what it has of them, and goes on with the episodes the source shows
// as it did before.
func (s *Scanner) Held(src media.SourceID) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l := s.loops[src]; l != nil {
		if titles := l.noOrder.Load(); titles != nil {
			return *titles
		}
	}
	return nil
}

// Next is when src's next whole pass is due, zero for a source that is not read and
// while one is due now.
func (s *Scanner) Next(src media.SourceID) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.loops[src]
	if l == nil {
		return time.Time{}
	}
	if at := time.UnixMilli(l.nextWhole.Load()).UTC(); at.After(time.Now()) {
		return at
	}
	return time.Time{}
}

// heldConditions are the retry set's preserved roots, in ref order, with
// the reason their latest read gave, then the store's conditions but for
// those roots.
func (l *loop) heldConditions() []condition {
	var out []condition
	for _, ref := range sortedRefs(l.retry) {
		if se := l.retry[ref].err; isOrderUnavailable(se) {
			var oe mediasource.OrderUnavailableError
			if e, ok := errors.AsType[*mediasource.OrderUnavailableError](se); ok {
				oe = *e
			}
			out = append(out, preservedCondition(ref, oe.Title, oe.Scheme, se.Cause))
		}
	}
	for _, c := range l.stored {
		if r, read := l.retry[c.root]; c.root == (mediasource.NativeRef{}) || !read || !isOrderUnavailable(r.err) {
			out = append(out, c)
		}
	}
	return out
}
