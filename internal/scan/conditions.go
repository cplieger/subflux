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
	condPreserved
)

// causes are each kind's cause fact.
var causes = [...]health.Text{
	condCredentials: status.CauseCredentials,
	condFailure:     status.CauseFailed,
	condUnserved:    status.CauseUnserved,
	condCatalogue:   status.CauseCatalogue,
	condConflict:    status.CauseConflict,
	condPreserved:   status.CausePreserved,
}

// condition is one reason the source condition is raised; root names the
// root a preserved root's condition is about, title its title and scheme
// its catalogue's.
type condition struct {
	title  string
	root   mediasource.NativeRef
	kind   condKind
	scheme media.Scheme
}

// catalogues are the catalogue facts a preserved root's scheme names.
var catalogues = map[media.Scheme]health.Text{
	media.TVDB: status.CatalogueTVDB,
	media.TMDB: status.CatalogueTMDB,
}

// conditionFacts are the source condition's facts over cs, nil when cs is
// empty: the first kind's cause, its catalogue when it names one, its
// series when it is a preserved root's, and how many conditions follow it.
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
	if (first.kind == condPreserved || first.kind == condCatalogue) && first.title != "" {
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
	return condition{kind: kind}
}

// preservedCondition is the condition of the root ref titled title,
// preserved for cause by scheme's catalogue: a refused token, or an order
// it cannot place now.
func preservedCondition(ref mediasource.NativeRef, title string, scheme media.Scheme, cause *mediasource.SourceError) condition {
	kind := condPreserved
	if cause.Cause == mediasource.Unauthorized {
		kind = condCatalogue
	}
	return condition{kind: kind, root: ref, title: title, scheme: scheme}
}

// storedConditions are the conditions the store holds for src: a conflict
// per claimant set of two or more, and one per preserved root by the cause
// stored with it.
func storedConditions(src media.SourceID, sc *statedb.StoredConditions) []condition {
	out := make([]condition, 0, sc.Conflicts+len(sc.Preserved))
	for range sc.Conflicts {
		out = append(out, condition{kind: condConflict})
	}
	for _, p := range sc.Preserved {
		out = append(out, preservedCondition(p.Root, p.Title, p.Scheme, &mediasource.SourceError{Source: src, Cause: p.Cause}))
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
			l.s.log.Warn("cannot read the source's stored conditions", "source", l.src, "error", errtext.Line(err))
		}
		return
	}
	l.stored, l.storedStale = storedConditions(l.src, &sc), false
}

// isOrderUnavailable reports whether se preserved a root, a condition of
// its own rather than a failure of the source.
func isOrderUnavailable(se *mediasource.SourceError) bool {
	return errors.Is(se, mediasource.ErrOrderUnavailable)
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
			out = append(out, preservedCondition(ref, oe.Title, oe.Scheme, se))
		}
	}
	for _, c := range l.stored {
		if r, read := l.retry[c.root]; c.root == (mediasource.NativeRef{}) || !read || !isOrderUnavailable(r.err) {
			out = append(out, c)
		}
	}
	return out
}
