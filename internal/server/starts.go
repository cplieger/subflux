package server

import (
	"context"
	"slices"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/scan"
	"github.com/cplieger/subflux/internal/search"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/status"
	"github.com/cplieger/subflux/internal/syncsched"
	"github.com/cplieger/subflux/internal/wirecodes"
	"github.com/cplieger/subflux/internal/wirespec"
)

// starts are the calls that start a job.
func (s *server) starts() []httpwire.Binding {
	return []httpwire.Binding{
		httpwire.Bind("candidates.download", s.download),
		httpwire.Bind("history.fetch_again", s.fetchAgain),
		httpwire.Bind("files.upload", s.upload),
		httpwire.Bind("files.sync", s.propose),
		httpwire.Bind("files.resync", s.resync),
		httpwire.Bind("instances.search", s.searchNow),
		httpwire.Bind("library.rescan", s.rescan),
		httpwire.Bind("library.search", s.searchTitle),
		httpwire.Bind("sources.scan", s.scan),
	}
}

// JobAnswer is what a call that starts j answers, for statedb.Config: the store
// keeps it in the save of the job, and a call sent again gets it.
func JobAnswer(j *status.Job) any { return jobDoc(j) }

// started answers the job as it was recorded, which is what JobAnswer kept.
func started(j status.Job, err error) (wirespec.JobDoc, error) {
	if err != nil {
		return wirespec.JobDoc{}, sourceRefusal(err)
	}
	return jobDoc(&j), nil
}

func (s *server) download(ctx context.Context, c httpwire.Call[none, none, wirespec.DownloadRequest, none]) (doc wirespec.JobDoc, err error) {
	active, ok := s.Active()
	if !ok {
		return doc, errNotConfigured()
	}
	download := active.Search.Download
	if c.Body.KeepLooking {
		download = active.Search.DownloadForNow
	}
	return started(download(ctx, s.Caller(ctx).Owner, c.Body.Handle, c.Body.Variant))
}

func (s *server) fetchAgain(ctx context.Context, c httpwire.Call[wirespec.TryParams, none, none, none]) (doc wirespec.JobDoc, err error) {
	active, ok := s.Active()
	if !ok {
		return doc, errNotConfigured()
	}
	return started(active.Search.FetchAgain(ctx, s.Caller(ctx).Owner, int64(c.Params.Try)))
}

func (s *server) upload(ctx context.Context, c httpwire.Call[wirespec.InstanceParams, none, wirespec.UploadRequest, none]) (doc wirespec.JobDoc, err error) {
	active, ok := s.Active()
	if !ok {
		return doc, errNotConfigured()
	}
	return started(active.Search.Upload(ctx, s.Caller(ctx).Owner, c.Params.Instance, search.UploadFile{
		Bytes: c.Body.Bytes, Name: string(c.Body.Name), Target: c.Body.Target, Item: c.Body.Item, Variant: c.Body.Variant,
	}))
}

func (s *server) searchNow(ctx context.Context, c httpwire.Call[wirespec.InstanceParams, none, none, none]) (doc wirespec.JobDoc, err error) {
	active, ok := s.Active()
	if !ok {
		return doc, errNotConfigured()
	}
	return started(active.Search.SearchNow(ctx, s.Caller(ctx).Owner, c.Params.Instance))
}

func (s *server) searchTitle(ctx context.Context, c httpwire.Call[wirespec.RootParams, wirespec.SeasonQuery, none, none]) (doc wirespec.JobDoc, err error) {
	active, ok := s.Active()
	if !ok {
		return doc, errNotConfigured()
	}
	insts, err := s.lackingOf(ctx, c.Params.Root, c.Query.Season)
	if err != nil {
		return doc, err
	}
	return started(active.Search.SearchMany(ctx, s.Caller(ctx).Owner, c.Params.Root.String(), insts))
}

func (s *server) propose(ctx context.Context, c httpwire.Call[wirespec.FileParams, none, wirespec.SyncRequest, none]) (doc wirespec.JobDoc, err error) {
	if _, ok := s.Active(); !ok {
		return doc, errNotConfigured()
	}
	f, err := s.file(ctx, c.Params.Instance, c.Params.Name, c.Body.Version)
	if err != nil {
		return doc, err
	}
	return started(s.Sync.Propose(ctx, syncsched.ProposeRequest{File: f.File, Expect: f.Expect, Owner: s.Caller(ctx).Owner, Method: c.Body.Method.Timing()}))
}

func (s *server) resync(ctx context.Context, c httpwire.Call[none, none, wirespec.ResyncRequest, none]) (doc wirespec.JobDoc, err error) {
	if _, ok := s.Active(); !ok {
		return doc, errNotConfigured()
	}
	if err := eachOnce(c.Body.Items); err != nil {
		return doc, err
	}
	files := make([]syncsched.Target, len(c.Body.Items))
	for i, f := range c.Body.Items {
		ref, err := mediawrite.DecodeRef(f.ID.InstanceID, string(f.ID.Name))
		if err != nil {
			return doc, err
		}
		files[i] = syncsched.Target{File: ref, Version: string(f.Tag)}
	}
	return started(s.Sync.Resync(ctx, syncsched.ResyncRequest{Files: files, Owner: s.Caller(ctx).Owner, Method: c.Body.Method.Timing()}))
}

func (s *server) scan(ctx context.Context, c httpwire.Call[wirespec.SourceParams, none, none, none]) (doc wirespec.JobDoc, err error) {
	if _, ok := s.Active(); !ok {
		return doc, errNotConfigured()
	}
	return started(s.Scan.Start(ctx, scan.Request{Owner: s.Caller(ctx).Owner, Source: c.Params.Source}))
}

func (s *server) rescan(ctx context.Context, c httpwire.Call[wirespec.RootParams, wirespec.RescanQuery, none, none]) (doc wirespec.JobDoc, err error) {
	if _, ok := s.Active(); !ok {
		return doc, errNotConfigured()
	}
	titles, err := s.Store.SourceTitles(ctx, c.Params.Root)
	if err != nil {
		return doc, err
	}
	i, err := chosen(titles, c.Query.Source)
	if err != nil {
		return doc, err
	}
	return started(s.Scan.Start(ctx, scan.Request{Owner: s.Caller(ctx).Owner, Source: titles[i].Source, Root: &titles[i].Native}))
}

// chosen is the place of the title that want names, or of the only source's.
func chosen(titles []statedb.SourceTitle, want *media.SourceID) (int, error) {
	if len(titles) == 0 {
		return 0, errRootUnknown()
	}
	if want != nil {
		i := slices.IndexFunc(titles, func(t statedb.SourceTitle) bool { return t.Source == *want })
		if i < 0 {
			return 0, refused("source_unknown", "this source does not have the title")
		}
		return i, nil
	}
	have := each(titles, func(t *statedb.SourceTitle) string { return string(t.Source) })
	slices.Sort(have)
	if have = slices.Compact(have); len(have) > 1 {
		return 0, &httpwire.Error{Code: "source_ambiguous", Message: "several sources have this title", Detail: wirecodes.SourceChoice{Sources: have}}
	}
	return 0, nil
}
