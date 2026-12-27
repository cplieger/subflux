package server

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediawrite"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/wirespec"
)

func (s *server) item(ctx context.Context, c httpwire.Call[wirespec.ItemParams, wirespec.ItemQuery, none, none]) (doc wirespec.ItemDoc, err error) {
	copies, err := s.Store.Copies(ctx, c.Params.Key)
	switch {
	case err != nil:
		return doc, err
	case len(copies) == 0:
		return doc, refused("item_unknown", "no source has this item")
	}
	at := 0
	if c.Query.Instance != nil {
		if at = slices.IndexFunc(copies, func(r statedb.ItemRow) bool { return r.Inst == *c.Query.Instance }); at < 0 {
			return doc, refused("instance_unknown", "the item is not in this video")
		}
	}
	row := &copies[at]
	root, found, err := s.Store.Root(ctx, row.Key.Root())
	switch {
	case err != nil:
		return doc, err
	case !found:
		return doc, refused("item_unknown", "no source has this item")
	}
	doc.Root, doc.Item, doc.OriginalLang, doc.AudioLangs = rootDoc(&root), itemRowDoc(row), row.Item.OriginalLang, row.Item.AudioLangs
	if row.Inst == 0 {
		return doc, nil
	}
	doc.VideoName, doc.Copies = filepath.Base(row.Item.VideoPath), each(copies, copyDoc)
	active, ok := s.Active()
	if !ok {
		return doc, nil
	}
	doc.Live = true
	return doc, s.beside(ctx, &doc, row, &active)
}

func copyDoc(r *statedb.ItemRow) wirespec.CopyDoc {
	return wirespec.CopyDoc{Instance: r.Inst, VideoName: filepath.Base(r.Item.VideoPath)}
}

// beside adds to doc the subtitles of row's video: the tracks inside it and the
// files, or why nobody can read them.
func (s *server) beside(ctx context.Context, doc *wirespec.ItemDoc, row *statedb.ItemRow, a *Active) error {
	probe, _, err := s.Store.Embedded(ctx, row.Inst)
	if err != nil {
		return err
	}
	doc.Embedded = each(probe.Tracks, func(t *statedb.EmbeddedTrack) wirespec.TrackDoc {
		return wirespec.TrackDoc{
			Codec: t.Codec, Title: t.Title, Tag: t.Tag, Index: wirespec.Count(t.Index), Flags: wirespec.FlagsDoc(t.Flags), Ignored: slices.Contains(a.IgnoredCodecs, t.Codec),
		}
	})
	inv, err := s.Writer.List(ctx, row.Inst, mediawrite.ListOptions{UnmanagedExpect: true})
	if err != nil {
		if doc.Unread = unread(err); doc.Unread != 0 {
			return nil
		}
		return err
	}
	ours, err := s.Store.Files(ctx, row.Inst)
	if err != nil {
		return err
	}
	doc.Unparsed, doc.Unwritable = append([]string{}, inv.Unparsed...), inv.Unwritable
	doc.Files = each(inv.Files, func(f *mediawrite.Found) wirespec.FileDoc {
		if i := slices.IndexFunc(ours, func(r statedb.FileRecord) bool { return f.Managed && r.Name == f.Name }); i >= 0 {
			return fileDoc(f, &ours[i])
		}
		return fileDoc(f, nil)
	})
	return nil
}

// unread is what err, List's refusal, says of the folder, 0 for any other
// failure.
func unread(err error) wirespec.Unread {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return wirespec.UnreadVideoGone
	case errors.Is(err, mediawrite.ErrRootUnavailable):
		return wirespec.UnreadRootUnavailable
	case errors.Is(err, mediawrite.ErrOutsideRoot):
		return wirespec.UnreadOutsideRoot
	}
	return 0
}

func (s *server) labels(ctx context.Context, c httpwire.Call[wirespec.InstanceParams, none, none, none]) (doc wirespec.LabelsDoc, err error) {
	i, err := s.instance(ctx, c.Params.Instance)
	if err != nil {
		return doc, err
	}
	active, ok := s.Active()
	if !ok {
		return doc, errNotConfigured()
	}
	labels, err := active.Servers.Labels(ctx, i.VideoPath)
	doc.Servers = each(labels, labelsDoc)
	return doc, err
}

// instance is the video id names.
func (s *server) instance(ctx context.Context, id statedb.InstanceID) (statedb.Instance, error) {
	i, found, err := s.Store.Instance(ctx, id)
	if err == nil && !found {
		err = refused("instance_unknown", "no source has this video")
	}
	return i, err
}

func labelsDoc(l *mediaserver.ServerLabels) wirespec.ServerLabelsDoc {
	return wirespec.ServerLabelsDoc{Server: l.Server, Error: l.Err, NotHeld: l.NotHeld, Labels: each(l.Labels, func(b *mediaserver.Label) wirespec.LabelDoc {
		return wirespec.LabelDoc{File: b.File, LanguageTag: b.LanguageTag, Display: b.Display, Flags: wirespec.FlagsDoc(b.Flags)}
	})}
}
