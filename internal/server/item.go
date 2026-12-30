package server

import (
	"context"
	"errors"
	"path/filepath"
	"slices"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/mediaserver"
	"github.com/cplieger/subflux/internal/mediasource"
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
			return doc, refused(noInstance, "the item is not in this video")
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
	doc.WantedBy = s.wantedBy(&root, &row.Item)
	barred, err := s.Store.Barred(ctx, row.Key)
	if err != nil {
		return doc, err
	}
	doc.NeverAgain = each(barred, barredDoc)
	if row.Inst == 0 {
		return doc, nil
	}
	doc.VideoName, doc.Copies = filepath.Base(row.Item.VideoPath), each(copies, copyDoc)
	active, ok := s.Active()
	if !ok {
		return doc, nil
	}
	doc.Live = true
	err = s.beside(ctx, &doc, row, &active)
	return doc, err
}

func barredDoc(b *statedb.Barred) wirespec.BarredDoc {
	return wirespec.BarredDoc{Since: b.Since, Provider: b.Provider, Release: b.Release, Target: b.Target, ID: wirespec.Count(b.ID)}
}

func (s *server) takeAgain(ctx context.Context, c httpwire.Call[wirespec.BarredParams, none, none, none]) (none, error) {
	return none{}, s.Store.Unbar(ctx, c.Params.Key, int64(c.Params.ID))
}

func copyDoc(r *statedb.ItemRow) wirespec.CopyDoc {
	return wirespec.CopyDoc{Instance: r.Inst, VideoName: filepath.Base(r.Item.VideoPath), Path: r.Item.VideoPath}
}

// beside adds to doc the subtitles of row's video: the tracks inside it and the
// files, or why nobody can read them.
func (s *server) beside(ctx context.Context, doc *wirespec.ItemDoc, row *statedb.ItemRow, a *Active) error {
	probe, found, err := s.Store.Embedded(ctx, row.Inst)
	if err != nil {
		return err
	}
	if found && probe.Stamp != (statedb.VideoStamp{}) {
		doc.LengthMs = wirespec.LengthMs(probe.Length.Milliseconds())
		doc.Embedded = each(probe.Tracks, func(t *statedb.EmbeddedTrack) wirespec.TrackDoc {
			return wirespec.TrackDoc{
				Codec: t.Codec, Title: t.Title, Tag: t.Tag, Index: wirespec.Count(t.Index), Flags: wirespec.FlagsDoc(t.Flags), Ignored: slices.Contains(a.IgnoredCodecs, t.Codec),
			}
		})
	}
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
	doc.Unparsed, doc.Writing, doc.Unwritable = append([]string{}, inv.Unparsed...), append([]string{}, inv.Writing...), inv.Unwritable
	doc.Files = each(inv.Files, func(f *mediawrite.Found) wirespec.FileDoc { return known(f, ours) })
	return nil
}

// unread is what err, List's refusal, says of the folder, 0 for any other
// failure.
func unread(err error) wirespec.Unread {
	switch {
	case errors.Is(err, mediawrite.ErrVideoGone):
		return wirespec.UnreadVideoGone
	case errors.Is(err, mediawrite.ErrRootUnavailable):
		return wirespec.UnreadRootUnavailable
	case errors.Is(err, mediawrite.ErrOutsideRoot):
		return wirespec.UnreadOutsideRoot
	case errors.Is(err, mediawrite.ErrDenied):
		return wirespec.UnreadDenied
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
		err = refused(noInstance, "no source has this video")
	}
	return i, err
}

func labelsDoc(l *mediaserver.ServerLabels) wirespec.ServerLabelsDoc {
	return wirespec.ServerLabelsDoc{Server: l.Server, Error: l.Err, NotHeld: l.NotHeld, Labels: each(l.Labels, func(b *mediaserver.Label) wirespec.LabelDoc {
		return wirespec.LabelDoc{File: b.File, LanguageTag: b.LanguageTag, Display: b.Display, Flags: wirespec.FlagsDoc(b.Flags)}
	})}
}

func (s *server) wantedBy(root *statedb.RootRow, it *mediasource.Item) language.WantedBy {
	if root.Own != nil {
		return language.WantedByTitle
	}
	_, by := s.Store.Policy().TargetsFor(root.Labels, it.OriginalLang, it.AudioLangs)
	return by
}
