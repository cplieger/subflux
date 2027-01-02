package search

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/status"
)

// sent is a candidate as the history keeps it, with the token by which its site sends it.
type sent struct {
	Ref string
	provider.Candidate
}

// againOf is c for the history, nil for an upload, which no site can send.
func (e *Engine) againOf(c *provider.Candidate) []byte {
	if c.Ref.Token() == "" {
		return nil
	}
	b, err := json.Marshal(sent{Ref: c.Ref.Token(), Candidate: *c})
	if err != nil {
		e.log.Warn("search.candidate.unkept", "detail", "this subtitle cannot be fetched again from the history", "error", errtext.Line(err), "", errtext.Detail(err))
		return nil
	}
	return b
}

var (
	// ErrTryUnknown is FetchAgain's refusal of a line that is not there or that brought no
	// subtitle from a site.
	ErrTryUnknown = errtext.New("this line of the history brought no subtitle from a site")
	// ErrSiteOff is its refusal of a subtitle whose site is not in use.
	ErrSiteOff = errtext.New("the site of this subtitle is not in use")
)

// FetchAgain starts a Download job that fetches the subtitle of the history's line try once
// more and saves it to stay, as Download does with a candidate. It may be one that another
// has taken the place of since. Its video has to be there still.
func (e *Engine) FetchAgain(ctx context.Context, owner, try int64) (status.Job, error) {
	d, found, err := e.deps.Store.Try(ctx, try)
	if err != nil {
		return status.Job{}, errtext.Errorf("could not read a line of the history: %w", err)
	}
	if !found || !d.Delivered || len(d.Again) == 0 {
		return status.Job{}, ErrTryUnknown
	}
	in, found, err := e.deps.Store.Instance(ctx, d.Inst)
	if err != nil {
		return status.Job{}, errtext.Errorf("could not read instance %d: %w", d.Inst, err)
	}
	if !found || len(in.Items) == 0 {
		return status.Job{}, ErrInstanceUnknown
	}
	i := slices.IndexFunc(e.providers, func(b bound) bool { return string(b.entry.ID) == d.Provenance.Provider })
	if i < 0 {
		return status.Job{}, ErrSiteOff
	}
	var s sent
	if err := json.Unmarshal(d.Again, &s); err != nil {
		return status.Job{}, errtext.Errorf("a subtitle of the history does not decode: %w", err)
	}
	s.Candidate.Ref = provider.NewRef(s.Ref)
	return e.startDownload(ctx, &held{
		from: &e.providers[i], inst: in.ID, items: in.Items, owner: owner, target: d.Target, cand: s.Candidate,
		facts: d.Provenance.Facts, fit: d.Provenance.Fit, key: d.Candidate,
	}, d.Variant, false)
}
