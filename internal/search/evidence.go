package search

import (
	"context"
	"slices"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/statedb"
)

// The no-result back-off, and that of a new item: most subtitles of an
// episode or a film are made in the days after it comes out.
const (
	noResultInitial = 7 * 24 * time.Hour
	noResultMax     = 2190 * time.Hour
	newFor          = 21 * 24 * time.Hour
	newInitial      = 6 * time.Hour
	newMax          = 24 * time.Hour
)

// isNew reports whether it came out less than newFor ago: by its air date,
// else by the video file's, which a clock set wrong may put in the future.
func (r *run) isNew(it *runItem) bool {
	if aired, err := time.Parse(time.DateOnly, it.item.AirDate); err == nil {
		return r.now.Sub(aired) < newFor
	}
	age := r.now.Sub(r.arrived)
	return !r.arrived.IsZero() && age >= 0 && age < newFor
}

// nextAsk is when a provider that had nothing for a new item, for a pair
// still missing, may be asked again, zero for never: sooner than the next
// full scan would.
func (r *run) nextAsk() time.Time {
	var next time.Time
	sooner := func(t time.Time) {
		if t.After(r.now) && (next.IsZero() || t.Before(next)) {
			next = t
		}
	}
	for i := range r.items {
		it := &r.items[i]
		if !r.isNew(it) || !slices.ContainsFunc(r.wants, func(w *want) bool { return w.cur == nil && slices.Contains(it.pairs, w.pair) }) {
			continue
		}
		for _, row := range it.noResults {
			sooner(row.Next)
		}
		if r.unanswered {
			sooner(r.now.Add(newInitial))
		}
	}
	return next
}

// bookEvidence writes 8.4's no-result evidence in one store write: for each
// item, each provider that answered completely and each target it was
// eligible for and asked, a row (count + 1) when none of its candidates is
// usable for any of the item's wanted pairs under that target, and the
// row's deletion when one is. Nothing better than a file held for its fit
// alone is no empty answer: it books nothing. A failed, refused, skipped or partial answer
// books nothing (B01-F09).
func (e *Engine) bookEvidence(ctx context.Context, r *run, answers []answer, picks []pick) error {
	var rows []statedb.NoResult
	for i := range r.items {
		it := &r.items[i]
		for j := range answers {
			a := &answers[j]
			if a.err != nil {
				r.unanswered = true
				continue
			}
			for _, t := range a.ask.targets {
				if row, ok := r.evidenceOf(picks, it, a.ask, t); ok {
					rows = append(rows, row)
				}
			}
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

// evidenceOf is the row a's complete answer writes for it at target, Count 0
// to delete the one held, ok false for none; it's own rows follow.
func (r *run) evidenceOf(picks []pick, it *runItem, a *ask, target language.Tag) (row statedb.NoResult, ok bool) {
	k := noResultKey{provider: string(a.from.entry.ID), tag: target}
	prev, held := it.noResults[k]
	row = statedb.NoResult{Key: it.key, Provider: k.provider, Tag: target}
	switch {
	case usableFrom(picks, it, target, a):
		delete(it.noResults, k)
		return row, held
	case betterOnly(picks, it, target):
		return row, false
	}
	row.Count = prev.Count + 1
	row.Next = r.now.Add(r.wait(it, &row))
	it.noResults[k] = row
	return row, true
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

// betterOnly reports whether the item's wanted pairs under target are all
// held and searched for a better fit alone.
func betterOnly(picks []pick, it *runItem, target language.Tag) bool {
	return !slices.ContainsFunc(picks, func(p pick) bool {
		return p.want.target == target && slices.Contains(it.pairs, p.want.pair) && !p.want.betterFit
	})
}

// wait is how long row, one more empty answer for it, holds a provider off.
// The answers of a new item count as one, so its first later wait is
// noResultInitial's double.
func (r *run) wait(it *runItem, row *statedb.NoResult) time.Duration {
	if !r.isNew(it) {
		return noResultWait(row.Count)
	}
	again := row.Count > 1
	row.Count = 1
	if again {
		return newMax
	}
	return newInitial
}

// noResultWait is how long the count-th consecutive empty answer holds a
// provider off: noResultInitial, doubling, at most noResultMax.
func noResultWait(count int) time.Duration {
	d := noResultInitial
	for i := 1; i < count && d < noResultMax; i++ {
		d *= 2
	}
	return min(d, noResultMax)
}
