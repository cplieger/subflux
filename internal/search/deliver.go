package search

import (
	"context"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/statedb"
)

// deliver publishes j's aligned attempt a, whose row is row, as the pair's
// file with a's flags and t's other attempts as Rejected; Deliver records
// every row and its error is returned as it is.
func (e *Engine) deliver(ctx context.Context, t *trial, j *judged, row *statedb.Download, a *aligned) error {
	c := j.cand
	d := mediawrite.Delivery{
		Timing: a.Timing, Cues: a.Cues, Target: t.want.target, Variant: t.want.variant, Tag: c.Lang, Flags: a.flags,
		Rejected: t.rows, Items: row.Items, Provenance: row.Provenance, Attempt: row.Attempt, Inst: row.Inst, Candidate: row.Candidate,
		Run: row.Run, Numbered: t.manual, Lock: t.manual, Video: t.r.version, Account: t.account, Round: t.r.round, Again: e.againOf(c),
	}
	if !t.manual {
		switch locked, err := e.locked(ctx, row.Inst, row.Items, t.want.pair); {
		case err != nil:
			return err
		case locked: // since the run planned it
			return errtext.Errorf("%w: a person has locked this language", mediawrite.ErrExpectation)
		}
		d.Supersedes = t.r.supersedes(t.want.pair)
	}
	_, err := e.deliverTo(ctx, d)
	if j.from != nil { // an upload comes from no site
		j.from.binding.Saved(t.manual, err)
	}
	if err != nil {
		return errtext.Errorf("could not deliver instance %d's %s subtitle: %w", row.Inst, errtext.Own(t.want.target.String()), err)
	}
	t.saved = true
	e.log.Info("search.subtitle.delivered", "instance_id", row.Inst, "target", t.want.target, "site", row.Provenance.Provider,
		"fit", j.fit, "verdict", a.Outcome.Verdict, "manual", t.manual)
	return nil
}

// supersedes is every managed, automatic record serving p, at the
// expectation List read it with.
func (r *run) supersedes(p pair) []mediawrite.Superseded {
	h := &r.held
	var out []mediawrite.Superseded
	for i := range h.inv.Files {
		f := &h.inv.Files[i]
		if !f.Managed {
			continue
		}
		for k := range h.records {
			rec := &h.records[k]
			if rec.Name != f.File.Name() || !supersedableRecord(rec) {
				continue
			}
			if _, ok := h.serves(p, rec.Tag, rec.Flags); ok {
				out = append(out, mediawrite.Superseded{File: f.File, Expect: f.Expect})
			}
		}
	}
	return out
}
