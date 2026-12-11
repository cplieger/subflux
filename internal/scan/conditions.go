package scan

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/statedb"
)

// condKind is a condition's place in its alert: the conditions are shown
// in this order, the first in full and the rest counted.
type condKind uint8

const (
	condCredentials condKind = iota
	condFailure
	condUnserved
	condCatalogue
	condConflict
	condPreserved
)

// condition is one reason source:<id> is raised; root names the root a
// preserved root's condition is about.
type condition struct {
	text string
	root mediasource.NativeRef
	kind condKind
}

// renderConditions is the alert's text over cs, "" when cs is empty. Within
// a kind cs keeps its order, which its callers make stable.
func renderConditions(cs []condition) string {
	if len(cs) == 0 {
		return ""
	}
	slices.SortStableFunc(cs, func(a, b condition) int { return cmp.Compare(a.kind, b.kind) })
	switch n := len(cs) - 1; n {
	case 0:
		return cs[0].text
	case 1:
		return cs[0].text + " (and 1 more condition)"
	default:
		return cs[0].text + " (and " + strconv.Itoa(n) + " more conditions)"
	}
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
	return condition{kind: kind, text: mediasource.PublicText(se).String()}
}

// preservedCondition is the condition of a root of scheme preserved for
// cause: a refused catalogue, in the same words live or read back from the
// store, or an order its catalogue cannot place now, with the reason the
// latest read gave or, read back from the store, none.
func preservedCondition(src media.SourceID, ref mediasource.NativeRef, scheme media.Scheme, cause *mediasource.SourceError) condition {
	c := condition{kind: condPreserved, root: ref}
	if cause.Cause == mediasource.Unauthorized {
		c.kind = condCatalogue
	}
	switch {
	case c.kind == condCatalogue:
		c.text = string(src) + " lists a root in another episode order, and " + schemeLabel(scheme) + " refused the token in subflux's settings: check it there"
	case cause.Err != nil:
		c.text = mediasource.PublicText(cause).String()
	default:
		c.text = string(src) + " lists a root in another episode order, and the episode list that places it cannot be read now"
	}
	return c
}

// storedConditions are the conditions the store holds for src: a conflict
// per claimant set of two or more, and one per preserved root by the cause
// stored with it.
func storedConditions(src media.SourceID, sc *statedb.StoredConditions) []condition {
	out := make([]condition, 0, len(sc.Conflicts)+len(sc.Preserved))
	for i := range sc.Conflicts {
		out = append(out, conflictCondition(src, &sc.Conflicts[i]))
	}
	for _, p := range sc.Preserved {
		out = append(out, preservedCondition(src, p.Root, p.Scheme, &mediasource.SourceError{Source: src, Cause: p.Cause}))
	}
	return out
}

// conflictCondition counts a claimant set and names its id, never a title:
// no alert carries the source's text, and library.unidentified lists the
// claimants.
func conflictCondition(src media.SourceID, c *statedb.Conflict) condition {
	what := " series"
	if c.Kind == media.Movie {
		what = " movies"
	}
	return condition{kind: condConflict, text: string(src) + " lists " + strconv.Itoa(c.Claimants) + what + " under " + schemeLabel(c.Scheme) + " id " +
		strconv.FormatUint(c.ID, 10) + ", so none of them is identified: correct the id in " + string(src) + " so only one claims it"}
}

func schemeLabel(s media.Scheme) string {
	switch s {
	case media.TVDB:
		return "TVDB"
	case media.TMDB:
		return "TMDB"
	case media.IMDb:
		return "IMDb"
	case media.None:
	}
	return "external"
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
			var scheme media.Scheme
			if oe, ok := errors.AsType[*mediasource.OrderUnavailableError](se); ok {
				scheme = oe.Scheme
			}
			out = append(out, preservedCondition(l.src, ref, scheme, se))
		}
	}
	for _, c := range l.stored {
		if r, read := l.retry[c.root]; c.root == (mediasource.NativeRef{}) || !read || !isOrderUnavailable(r.err) {
			out = append(out, c)
		}
	}
	return out
}

// joinNames is "a", "a and b", or "a, b and c".
func joinNames(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}
