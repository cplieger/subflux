package server

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/cplieger/go/health/v2"
	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/go/storewire/settingsapi"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/syncsched"
	"github.com/cplieger/subflux/internal/wirespec"
)

// Status are the calls that say how subflux is, which need no library: st is what
// goes on, and zone subflux's own time zone.
func Status(st *status.Store, zone func(context.Context) *time.Location) []httpwire.Binding {
	s := &server{Status: st, Zone: zone}
	return []httpwire.Binding{httpwire.Bind("status.get", s.status), httpwire.Bind("status.codes.all", s.codes)}
}

func (s *server) jobs() []httpwire.Binding {
	return []httpwire.Binding{
		httpwire.Bind("jobs.list", s.unfinished),
		httpwire.Bind("jobs.get", s.job),
		httpwire.Bind("ended_jobs.list", s.ended),
		httpwire.Bind("jobs.files", s.jobFiles),
		httpwire.Bind("jobs.proposal", s.proposal),
		httpwire.Bind("jobs.apply_proposal", s.applyProposal),
		httpwire.Bind("jobs.cancel", s.cancel),
	}
}

func (s *server) status(ctx context.Context, _ httpwire.Call[none, none, none, none]) (wirespec.StatusDoc, error) {
	snap, seq := s.Status.Snapshot()
	return wirespec.StatusDoc{
		Conditions: httpwire.ConditionsOf[status.ConditionCode](ctx, snap.Conditions), Jobs: each(snap.Jobs, jobDoc), Unfinished: wirespec.Count(snap.Unfinished), Seq: serial(seq), Boot: snap.Boot, TimeZone: settingsapi.ZoneName(s.Zone(ctx)),
		Sites: each(snap.Providers, func(p *status.ProviderState) wirespec.SiteHealthDoc {
			return wirespec.SiteHealthDoc{ID: p.ID, Health: p.Health, Until: p.Until, Reason: p.Reason}
		}),
	}, nil
}

func (*server) codes(context.Context, httpwire.Call[none, none, none, none]) (health.Codes, error) {
	return status.Codes, nil
}

func (s *server) unfinished(ctx context.Context, c httpwire.Call[none, wirespec.JobsQuery, none, none]) (doc wirespec.JobPage, err error) {
	snap, seq := s.Status.Snapshot()
	doc.Seq, doc.Boot = serial(seq), snap.Boot
	jobs := s.Status.Unfinished()
	if kinds := c.Query.Kind; len(kinds) > 0 {
		jobs = slices.DeleteFunc(jobs, func(j status.Job) bool { return !slices.Contains(kinds, j.Kind) })
	}
	doc.List, err = page(ctx, &c, func(_ context.Context, from statedb.From, limit int) (statedb.Page[status.Job], error) {
		return cut(jobs, jobPlace, from, limit), nil
	}, jobDoc)
	return doc, err
}

func (s *server) ended(ctx context.Context, c httpwire.Call[none, wirespec.EndedJobsQuery, none, none]) (httpwire.List[wirespec.JobDoc], error) {
	f := statedb.JobFilter{Kinds: c.Query.Kind, Source: or(c.Query.Source), Outcome: c.Query.Outcome}
	return page(ctx, &c, func(ctx context.Context, from statedb.From, limit int) (statedb.Page[status.Job], error) {
		return s.Store.EndedJobs(ctx, f, from, limit)
	}, jobDoc)
}

// jobPlace sorts as Unfinished lists: newest started first, ties by id.
func jobPlace(j *status.Job) string {
	return fmt.Sprintf("%019d %s", math.MaxInt64-j.Started.UnixNano(), j.ID)
}

// cut is the page at from of rows, which place sorts.
func cut[R any](rows []R, place func(*R) string, from statedb.From, limit int) statedb.Page[R] {
	at := 0
	if from.Place != "" {
		at = slices.IndexFunc(rows, func(r R) bool { p := place(&r); return p > from.Place || from.Back && p == from.Place })
		if at < 0 {
			at = len(rows)
		}
	}
	if from.Back || at == len(rows) {
		at = max(at-limit, 0)
	}
	p := statedb.Page[R]{Offset: at, Total: len(rows), Rows: rows[at:min(at+limit, len(rows))]}
	if n := len(p.Rows); n > 0 {
		p.First, p.Last = place(&p.Rows[0]), place(&p.Rows[n-1])
	}
	return p
}

func (s *server) job(ctx context.Context, c httpwire.Call[wirespec.JobParams, none, none, none]) (wirespec.JobDoc, error) {
	j, found, err := s.Status.Get(ctx, c.Params.ID)
	switch {
	case err != nil:
		return wirespec.JobDoc{}, err
	case !found:
		return wirespec.JobDoc{}, status.ErrUnknownJob
	}
	return jobDoc(&j), nil
}

func (s *server) jobFiles(ctx context.Context, c httpwire.Call[wirespec.JobParams, none, none, none]) (doc wirespec.JobFilesDoc, err error) {
	if _, err = s.job(ctx, c); err != nil {
		return doc, err
	}
	files, err := s.Store.ResyncedFiles(ctx, c.Params.ID)
	doc.Files = each(files, func(f *statedb.ResyncedFile) wirespec.JobFileDoc {
		return wirespec.JobFileDoc{
			File: wirespec.FileRefDoc{InstanceID: f.Inst, Name: wirespec.FileName(f.Name)}, Result: cmp.Or(f.Result, "waiting"), OffsetMs: wirespec.ShiftMs(f.OffsetMs), Confidence: f.Confidence,
		}
	})
	return doc, err
}

func (s *server) cancel(ctx context.Context, c httpwire.Call[wirespec.JobParams, none, none, none]) (wirespec.JobDoc, error) {
	if err := s.Status.Cancel(c.Params.ID, s.Caller(ctx)); err != nil {
		return wirespec.JobDoc{}, err
	}
	return s.job(ctx, c)
}

func (s *server) proposal(ctx context.Context, c httpwire.Call[wirespec.JobParams, none, none, none]) (wirespec.ProposalDoc, error) {
	p, err := s.proposed(ctx, c.Params.ID)
	if err != nil {
		return wirespec.ProposalDoc{}, err
	}
	return wirespec.ProposalDoc{
		Job: p.Job, File: wirespec.FileRefDoc{InstanceID: p.File.Inst(), Name: wirespec.FileName(p.File.Name())}, Version: wirespec.FileTag(p.Expect),
		Timing: wirespec.FromTiming(p.Timing), Outcome: outcomeDoc(&p.Outcome),
	}, nil
}

func (s *server) applyProposal(ctx context.Context, c httpwire.Call[wirespec.JobParams, none, none, none]) (wirespec.FileDoc, error) {
	p, err := s.proposed(ctx, c.Params.ID)
	if err != nil {
		return wirespec.FileDoc{}, err
	}
	if wirespec.FileTag(p.Expect) != wirespec.Version(c.IfMatch) {
		return wirespec.FileDoc{}, mediawrite.ErrExpectation
	}
	return s.retime(ctx, p.File, p.Expect, p.Timing, &p.Outcome, p.Video)
}

// proposed is what the caller's job id proposes.
func (s *server) proposed(ctx context.Context, id status.JobID) (syncsched.Proposal, error) {
	p, found := s.Sync.Proposal(s.Caller(ctx).Owner, id)
	if !found {
		return p, refused("proposal_unknown", "no job of yours holds a proposal under this id")
	}
	return p, nil
}

func jobDoc(j *status.Job) wirespec.JobDoc {
	return wirespec.JobDoc{
		ID: j.ID, Kind: j.Kind, Scope: j.Scope, Source: j.Source, State: j.State, Outcome: j.Outcome, Cause: j.Cause.String(), Phase: j.Phase,
		Done: wirespec.Count(j.Done), Total: wirespec.Count(j.Total), Found: wirespec.Count(j.Found), Started: j.Started, Ended: j.Ended, OwnerID: wirespec.Owner(j.Owner), Rev: serial(j.Rev), Cancellable: j.Cancellable,
	}
}

func serial(n uint64) wirespec.Serial { return wirespec.Serial(n) } //nolint:gosec // G115: a counter that begins at 0
