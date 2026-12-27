package server

import (
	"context"
	"slices"
	"time"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/timing"
	"github.com/cplieger/subflux/internal/wirespec"
)

func (s *server) files() []httpwire.Binding {
	return []httpwire.Binding{
		httpwire.Bind("files.timing.save", s.saveTiming),
		httpwire.Bind("files.render", s.render),
		httpwire.Bind("files.delete", s.deleteFile),
		httpwire.BindProducer("instances.preview", s.preview),
	}
}

// file is the subtitle name beside inst as it is now, once it is still the
// version its caller saw.
func (s *server) file(ctx context.Context, inst statedb.InstanceID, name wirespec.FileName, version wirespec.Version) (mediawrite.Found, error) {
	inv, err := s.Writer.List(ctx, inst, mediawrite.ListOptions{UnmanagedExpect: true})
	if err != nil {
		return mediawrite.Found{}, err
	}
	i := slices.IndexFunc(inv.Files, func(f mediawrite.Found) bool { return f.Name == string(name) })
	switch {
	case i < 0:
		return mediawrite.Found{}, refused(httpwire.CodeNotFound, "no subtitle of this name lies beside the video")
	case wirespec.FileTag(inv.Files[i].Expect) != version:
		return mediawrite.Found{}, mediawrite.ErrExpectation
	}
	return inv.Files[i], nil
}

func (s *server) saveTiming(ctx context.Context, c httpwire.Call[wirespec.FileParams, none, wirespec.TimingRequest, none]) (doc wirespec.FileDoc, err error) {
	tm, err := wirespec.ToTiming(c.Body.Timing)
	if err != nil {
		return doc, err
	}
	f, err := s.file(ctx, c.Params.Instance, c.Params.Name, wirespec.Version(c.IfMatch))
	if err != nil {
		return doc, err
	}
	return s.retime(ctx, f.File, f.Expect, tm, nil)
}

func (s *server) retime(ctx context.Context, ref mediawrite.FileRef, e mediawrite.Expectation, tm timing.Timing, o *timing.Outcome) (doc wirespec.FileDoc, err error) {
	rec, err := s.Writer.Retime(ctx, ref, e, tm, o)
	if err != nil {
		return doc, err
	}
	return fileDoc(&mediawrite.Found{
		File: mediawrite.RefOf(rec), LocalFile: statedb.LocalFile{Name: rec.Name, Tag: rec.Tag, Flags: rec.Flags}, Ordinal: rec.Ordinal, Managed: true,
		Expect: mediawrite.Expectation{Generation: rec.Generation, SHA256: rec.Identity.SHA256},
	}, &rec), nil
}

func (s *server) render(ctx context.Context, c httpwire.Call[wirespec.FileParams, none, wirespec.RenderRequest, none]) (doc wirespec.RenderDoc, err error) {
	tm, err := wirespec.ToTiming(c.Body.Timing)
	if err != nil {
		return doc, err
	}
	f, err := s.file(ctx, c.Params.Instance, c.Params.Name, c.Body.Version)
	if err != nil {
		return doc, err
	}
	now, err := s.Writer.Current(ctx, f.File, f.Expect)
	if err != nil {
		return doc, err
	}
	vtt, err := timing.RenderVTT(now.Cues, tm, time.Duration(c.Body.FromMs)*time.Millisecond)
	return wirespec.RenderDoc{VTT: string(vtt)}, err
}

func (s *server) deleteFile(ctx context.Context, c httpwire.Call[wirespec.FileParams, none, none, none]) (none, error) {
	f, err := s.file(ctx, c.Params.Instance, c.Params.Name, wirespec.Version(c.IfMatch))
	if err != nil {
		return none{}, err
	}
	return none{}, s.Writer.Delete(ctx, f.File, f.Expect)
}
