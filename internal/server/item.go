package server

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"time"

	"github.com/cplieger/go/httpwire"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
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
	if doc.Waits, err = s.waits(ctx, row.Key); err != nil {
		return doc, err
	}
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

// waits are the sites a search of k by itself does not ask yet.
func (s *server) waits(ctx context.Context, k media.Key) ([]wirespec.WaitDoc, error) {
	season, _ := k.Place()
	rows, err := s.Store.NoResults(ctx, k.Root(), uint16(season)) //nolint:gosec // G115: a key holds no larger one
	now := time.Now()
	active, ok := s.Active()
	rows = slices.DeleteFunc(rows, func(n statedb.NoResult) bool {
		return n.Key != k || !n.Next.After(now) || ok && n.Next.After(now.Add(active.Search.LongestWait())) // booked under a longer wait
	})
	return each(rows, func(n *statedb.NoResult) wirespec.WaitDoc {
		return wirespec.WaitDoc{NextAt: n.Next, Site: wirespec.SiteID(n.Provider), Target: n.Tag, Times: wirespec.Count(n.Count)}
	}), err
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
	var err error
	if doc.Embedded, doc.LengthMs, err = s.inside(ctx, row.Inst, a); err != nil {
		return err
	}
	inv, ours, why, err := s.lying(ctx, row.Inst)
	if doc.Unread = why; err != nil || why != 0 {
		return err
	}
	doc.Unparsed, doc.Writing, doc.Unwritable = append([]string{}, inv.Unparsed...), append([]string{}, inv.Writing...), inv.Unwritable
	doc.Files = each(inv.Files, func(f *mediawrite.Found) wirespec.FileDoc { return known(f, ours) })
	doc.Unclear = each(inv.Unclear, func(u *mediawrite.Unclear) wirespec.UnclearDoc {
		return wirespec.UnclearDoc{File: known(&u.Found, ours), CouldBe: u.CouldBe}
	})
	return nil
}

// inside are the tracks in inst and its length, nothing while nobody has looked.
func (s *server) inside(ctx context.Context, inst statedb.InstanceID, a *Active) ([]wirespec.TrackDoc, wirespec.LengthMs, error) {
	probe, found, err := s.Store.Embedded(ctx, inst)
	if err != nil || !found || probe.Stamp == (statedb.VideoStamp{}) {
		return nil, 0, err
	}
	return each(probe.Tracks, func(t *statedb.EmbeddedTrack) wirespec.TrackDoc {
		return wirespec.TrackDoc{
			Codec: t.Codec, Title: t.Title, Tag: t.Tag, Index: wirespec.Count(t.Index), Flags: wirespec.FlagsDoc(t.Flags), Ignored: slices.Contains(a.IgnoredCodecs, t.Codec),
		}
	}), wirespec.LengthMs(probe.Length.Milliseconds()), nil
}

// lying is what lies beside inst and the store's records of it, or why nobody can
// read it.
func (s *server) lying(ctx context.Context, inst statedb.InstanceID) (inv mediawrite.Inventory, ours []statedb.FileRecord, why wirespec.Unread, err error) {
	if inv, err = s.Writer.List(ctx, inst, mediawrite.ListOptions{UnmanagedExpect: true}); err != nil {
		if why = unread(err); why != 0 {
			err = nil
		}
		return inv, nil, why, err
	}
	ours, err = s.Store.Files(ctx, inst)
	return inv, ours, 0, err
}

func (s *server) filesBeside(ctx context.Context, inst statedb.InstanceID) ([]wirespec.FileDoc, wirespec.Unread, error) {
	inv, ours, why, err := s.lying(ctx, inst)
	if err != nil || why != 0 {
		return nil, why, err
	}
	return each(inv.Files, func(f *mediawrite.Found) wirespec.FileDoc { return known(f, ours) }), 0, nil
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
