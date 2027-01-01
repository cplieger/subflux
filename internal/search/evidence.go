package search

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/providercalls"
	"github.com/cplieger/subflux/internal/statedb"
)

// The no-result back-off, and that of a new item: most subtitles of an
// episode or a film are made in the days after it comes out.
const (
	noResultInitial = 7 * 24 * time.Hour
	newFor          = 21 * 24 * time.Hour
	newInitial      = 6 * time.Hour
	newMax          = 23 * time.Hour // so a daily full scan never comes just too early
)

// age is how long it has been out: since its air date, else since the video
// file was written, false when neither says so. A date in the future is
// wrong, and an older film's file says when it was copied.
func (r *run) age(it *runItem) (time.Duration, bool) {
	if aired, err := time.Parse(time.DateOnly, it.item.AirDate); err == nil && aired.Before(r.now.Add(24*time.Hour)) {
		return r.now.Sub(aired), true
	}
	if year := r.root.Year; r.root.Native.Kind == media.Movie && year != 0 && year < r.now.Year()-1 {
		return 0, false
	}
	age := r.now.Sub(r.arrived)
	return age, !r.arrived.IsZero() && age >= 0
}

// isNew reports whether it came out less than newFor ago.
func (r *run) isNew(it *runItem) bool {
	age, ok := r.age(it)
	return ok && age < newFor
}

// missing reports whether the run wants a pair of it under target that
// nothing is held for.
func (r *run) missing(it *runItem, target language.Tag) bool {
	return slices.ContainsFunc(r.wants, func(w *want) bool { return w.target == target && w.cur == nil && slices.Contains(it.pairs, w.pair) })
}

// betterOnly reports whether the item's wanted pairs under target are all
// held and searched for a better fit alone.
func (r *run) betterOnly(it *runItem, target language.Tag) bool {
	return !slices.ContainsFunc(r.wants, func(w *want) bool { return w.target == target && slices.Contains(it.pairs, w.pair) && !w.betterFit })
}

// daily reports whether an empty answer for it at target holds a provider
// off for newMax at most: a new item, or a better fit looked for.
func (r *run) daily(it *runItem, target language.Tag) bool {
	return r.isNew(it) || r.betterOnly(it, target)
}

// holds reports whether row, it's own, still holds its provider off. One past the
// longest wait was booked before it was a daily one, under a longer wait, or by a wrong
// clock.
func (r *run) holds(it *runItem, row *statedb.NoResult) bool {
	longest := r.longest
	if r.daily(it, row.Tag) {
		longest = newMax
	}
	return row.Next.After(r.now) && !row.Next.After(r.now.Add(longest))
}

// nextAsk is when a new item still missing a pair is due again, zero for
// never: when the first provider may be asked, newMax from now at the latest,
// and newInitial from now when one gave no complete answer.
func (r *run) nextAsk() time.Time {
	var next time.Time
	sooner := func(t time.Time) {
		if next.IsZero() || t.Before(next) {
			next = t
		}
	}
	for i := range r.items {
		it := &r.items[i]
		if !r.isNew(it) || !slices.ContainsFunc(r.wants, func(w *want) bool { return r.missing(it, w.target) }) {
			continue
		}
		sooner(r.now.Add(newMax))
		if r.unanswered {
			sooner(r.now.Add(newInitial))
		}
		for _, row := range it.noResults {
			if r.missing(it, row.Tag) && r.holds(it, &row) {
				sooner(row.Next)
			}
		}
	}
	return next
}

// bookEvidence writes 8.4's no-result evidence in one store write: for each
// item, each provider that answered completely and each target it was
// eligible for and asked, a row (count + 1) when none of its candidates is
// usable for any of the item's wanted pairs under that target, and the
// row's deletion when one is. A failed, refused, skipped or partial answer
// books nothing (B01-F09).
func (e *Engine) bookEvidence(ctx context.Context, r *run, answers []answer, picks []pick) error {
	var rows []statedb.NoResult
	for j := range answers {
		a := &answers[j]
		if a.err != nil {
			skipped := (*provider.Skipped)(nil)
			r.unanswered = r.unanswered || !errors.As(a.err, &skipped) && !errors.Is(a.err, providercalls.ErrCredentialDisabled)
			continue
		}
		for i := range r.items {
			rows = append(rows, r.evidenceOf(picks, &r.items[i], a.ask)...)
		}
	}
	if len(rows) == 0 {
		return nil
	}
	if err := e.deps.Store.PutNoResults(ctx, rows); err != nil {
		return errtext.Errorf("could not record instance %d's no-result evidence: %w", r.inst.ID, err)
	}
	return nil
}

// evidenceOf are the rows a's complete answer writes for it, one for each
// target asked, Count 0 to delete the one held; it's own rows follow. None is
// written while a candidate from there waits for the video to be read.
func (r *run) evidenceOf(picks []pick, it *runItem, a *ask) []statedb.NoResult {
	var rows []statedb.NoResult
	for _, target := range a.targets {
		k := noResultKey{provider: string(a.from.entry.ID), tag: target}
		prev, held := it.noResults[k]
		row := statedb.NoResult{Key: it.key, Provider: k.provider, Tag: target}
		switch usable := usableFrom(picks, it, target, a); {
		case !usable && it.history.awaits(k):
		case !usable:
			row.Count = prev.Count + 1
			row.Next = r.now.Add(r.wait(it, &row))
			it.noResults[k] = row
			rows = append(rows, row)
		case held:
			delete(it.noResults, k)
			rows = append(rows, row)
		}
	}
	return rows
}

// usableFrom reports whether a's provider returned a usable candidate for
// one of the item's wanted pairs under target.
func usableFrom(picks []pick, it *runItem, target language.Tag, a *ask) bool {
	for i := range picks {
		p := &picks[i]
		if p.want.target != target || !slices.Contains(it.pairs, p.want.pair) {
			continue
		}
		if slices.ContainsFunc(p.ranked, func(j *judged) bool { return j.ask == a }) {
			return true
		}
	}
	return false
}

// wait is how long row, one more empty answer for it, holds a provider off.
// Daily ones count as one, also the first after them, which no longer is.
func (r *run) wait(it *runItem, row *statedb.NoResult) time.Duration {
	first := row.Count == 1
	age, ok := r.age(it)
	if ok && age < newFor+2*newMax || r.betterOnly(it, row.Tag) {
		row.Count = 1
	}
	switch {
	case !r.daily(it, row.Tag):
		return noResultWait(row.Count, r.longest)
	case first && r.isNew(it):
		return newInitial
	}
	return newMax
}

// noResultWait is how long the count-th consecutive empty answer holds a
// provider off: noResultInitial, doubling, at most longest.
func noResultWait(count int, longest time.Duration) time.Duration {
	d := noResultInitial
	for i := 1; i < count && d < longest; i++ {
		d *= 2
	}
	return min(d, longest)
}
