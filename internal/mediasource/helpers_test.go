package mediasource_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cplieger/go/slogx/capture"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
)

// script is an adapter whose every answer a test sets; a nil func answers
// the zero value. calls counts every method call but Probe, which the Set
// makes on its own.
type script struct {
	items   func(context.Context, func(mediasource.Root, []mediasource.Item) error, mediasource.Unread) error
	root    func(context.Context, mediasource.NativeRef) (mediasource.Root, []mediasource.Item, bool, error)
	changes func(context.Context, mediasource.Cursor) ([]mediasource.Change, mediasource.Cursor, error)
	tags    func(context.Context) (map[mediasource.TagRef]string, error)
	folders func(context.Context) ([]string, error)
	probe   func(context.Context) error
	answer  func(context.Context) (mediasource.Probe, error)
	rescan  func(context.Context, mediasource.NativeRef) error
	poster  func(context.Context, mediasource.NativeRef) (io.ReadCloser, string, bool, error)
	watch   func(context.Context, func(), func(mediasource.Hint)) error
	caps    mediasource.Capabilities
	calls   atomic.Int64
}

var _ mediasource.Adapter = (*script)(nil)

// Probe answers answer's probe when set, else caps with an empty Instance,
// or probe's error when set.
func (s *script) Probe(ctx context.Context) (mediasource.Probe, error) {
	if s.answer != nil {
		return s.answer(ctx)
	}
	if s.probe != nil {
		if err := s.probe(ctx); err != nil {
			return mediasource.Probe{}, err
		}
	}
	return mediasource.Probe{Version: "1", Capabilities: s.caps}, nil
}

// Items hands every kind's walk to items, which sees no kinds.
func (s *script) Items(ctx context.Context, _ []media.Kind, yield func(mediasource.Root, []mediasource.Item) error, unread mediasource.Unread) error {
	s.calls.Add(1)
	if s.items == nil {
		return nil
	}
	return s.items(ctx, yield, unread)
}

func (s *script) Root(ctx context.Context, ref mediasource.NativeRef) (mediasource.Root, []mediasource.Item, bool, error) {
	s.calls.Add(1)
	if s.root == nil {
		return mediasource.Root{}, nil, false, nil
	}
	return s.root(ctx, ref)
}

func (s *script) Changes(ctx context.Context, cur mediasource.Cursor) ([]mediasource.Change, mediasource.Cursor, error) {
	s.calls.Add(1)
	if s.changes == nil {
		return nil, cur, nil
	}
	return s.changes(ctx, cur)
}

func (s *script) Watch(ctx context.Context, ready func(), emit func(mediasource.Hint)) error {
	s.calls.Add(1)
	if s.watch == nil {
		return nil
	}
	return s.watch(ctx, ready, emit)
}

func (s *script) Tags(ctx context.Context) (map[mediasource.TagRef]string, error) {
	s.calls.Add(1)
	if s.tags == nil {
		return nil, nil
	}
	return s.tags(ctx)
}

func (s *script) Folders(ctx context.Context) ([]string, error) {
	s.calls.Add(1)
	if s.folders == nil {
		return nil, nil
	}
	return s.folders(ctx)
}

func (s *script) Rescan(ctx context.Context, ref mediasource.NativeRef) error {
	s.calls.Add(1)
	if s.rescan == nil {
		return nil
	}
	return s.rescan(ctx, ref)
}

func (s *script) Poster(ctx context.Context, ref mediasource.NativeRef) (io.ReadCloser, string, bool, error) {
	s.calls.Add(1)
	if s.poster == nil {
		return nil, "", false, nil
	}
	return s.poster(ctx, ref)
}

// allCaps lists both kinds and every capability, Orders for episodes.
var allCaps = mediasource.Capabilities{
	Kinds:  map[media.Kind]mediasource.KindCapabilities{media.Episode: allEpisode, media.Movie: allKind},
	Events: true, Tags: true, Folders: true,
}

var (
	allKind    = mediasource.KindCapabilities{Changes: true, Rescan: true, Posters: true, Listing: mediasource.ListConsistent}
	allEpisode = mediasource.KindCapabilities{Changes: true, Rescan: true, Posters: true, Orders: true, Listing: mediasource.ListConsistent}
	allKinds   = []media.Kind{media.Episode, media.Movie}
	episodes   = []media.Kind{media.Episode}
)

func scriptKind(typ string, s *script) mediasource.AdapterKind {
	return mediasource.AdapterKind{
		Type:    typ,
		Display: "Script",
		Schema:  formschema.Schema{Fields: []formschema.Field{{Key: "url", Kind: formschema.String, Required: true}, {Key: "api_key", Kind: formschema.Secret, Required: true}}},
		New:     func(mediasource.Config, mediasource.Deps) (mediasource.Adapter, error) { return s, nil },
	}
}

// oneSet builds a Set of one script source "src" with cfg's mappings and
// labels, logging to the returned recorder.
func oneSet(t *testing.T, s *script, cfg mediasource.Config) (*mediasource.Set, *capture.Recorder) {
	t.Helper()
	log, rec := capture.New()
	cfg.ID, cfg.Type = "src", "script"
	set, err := mediasource.NewSet([]mediasource.AdapterKind{scriptKind("script", s)}, []mediasource.Config{cfg}, mediasource.Deps{Logger: log}, sourcetest.TVDBPlaces())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(set.Close)
	return set, rec
}

func series(id string) mediasource.NativeRef {
	return mediasource.NativeRef{ID: mediasource.NativeID(id), Kind: media.Episode}
}

func episode(id string, season, ep int) mediasource.Item {
	return mediasource.Item{Native: mediasource.NativeID(id), SeriesNumbering: media.Numbering{Scheme: media.TVDB, Season: season, Episode: ep}}
}

// lib is an ordered library a script walks, yielding each root in turn.
type lib []struct {
	root  mediasource.Root
	items []mediasource.Item
}

func (l lib) walk(_ context.Context, yield func(mediasource.Root, []mediasource.Item) error, _ mediasource.Unread) error {
	for _, r := range l {
		if err := yield(r.root, r.items); err != nil {
			return err
		}
	}
	return nil
}

func (l *lib) add(ref mediasource.NativeRef, items ...mediasource.Item) {
	*l = append(*l, struct {
		root  mediasource.Root
		items []mediasource.Item
	}{mediasource.Root{Native: ref, Title: "T " + string(ref.ID), Unidentified: mediasource.ReasonNoID}, items})
}

// walkLog records what Items yielded and reported unread.
type walkLog struct {
	yielded []mediasource.NativeID
	unread  []mediasource.NativeID
	causes  []mediasource.Cause
}

func (w *walkLog) yield(r mediasource.Root, _ []mediasource.Item) error {
	w.yielded = append(w.yielded, r.Native.ID)
	return nil
}

func (w *walkLog) report(ref mediasource.NativeRef, se *mediasource.SourceError) error {
	w.unread = append(w.unread, ref.ID)
	w.causes = append(w.causes, se.Cause)
	return nil
}

// reports is the Unread recording into w; a kind report is a test failure
// recorded as an unread "kind:<n>".
func (w *walkLog) reports() mediasource.Unread {
	return mediasource.Unread{Root: w.report, Kind: func(k media.Kind, se *mediasource.SourceError) error {
		w.unread = append(w.unread, mediasource.NativeID(fmt.Sprintf("kind:%d", k)))
		w.causes = append(w.causes, se.Cause)
		return nil
	}}
}

func causeOf(t *testing.T, err error) mediasource.Cause {
	t.Helper()
	var se *mediasource.SourceError
	if !errors.As(err, &se) {
		t.Fatalf("error %v is not a *SourceError", err)
	}
	return se.Cause
}

func joined(ids []mediasource.NativeID) string {
	s := make([]string, len(ids))
	for i, id := range ids {
		s[i] = string(id)
	}
	return strings.Join(s, ",")
}

// rootsOnly is a MediaRoots answer's roots.
func rootsOnly(roots []string, _ []media.SourceID) []string { return roots }
