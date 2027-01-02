package search

import (
	"cmp"
	"context"
	"encoding/json"
	"path/filepath"
	"slices"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/rank"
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

// readAgain is the candidate that againOf has kept.
func readAgain(b []byte) (provider.Candidate, error) {
	var s sent
	if err := json.Unmarshal(b, &s); err != nil {
		return provider.Candidate{}, errtext.Errorf("a subtitle of the history does not decode: %w", err)
	}
	s.Candidate.Ref = provider.NewRef(s.Ref)
	return s.Candidate, nil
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
// has taken the place of since. Its video has to be there still; the job fails when that
// is another episode now.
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
	c, err := readAgain(d.Again)
	if err != nil {
		return status.Job{}, err
	}
	// By the names alone: another video can lie there since, and then the hash and the
	// release that matched say nothing of it.
	kind := media.Episode
	if !in.Items[0].IsEpisode() {
		kind = media.Movie
	}
	facts := rank.Compare(rank.Read(boundedBase(filepath.Base(cmp.Or(in.ReleaseName, in.VideoPath))), kind), 0, rank.Read(boundedBase(c.Release), kind), 0, rank.ID, true)
	return e.startDownload(ctx, &held{
		from: &e.providers[i], inst: in.ID, items: d.Items, owner: owner, target: d.Target, cand: c,
		facts: facts, fit: rank.FitOf(facts), key: d.Candidate,
	}, d.Variant, false)
}
