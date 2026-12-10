package sourcetest_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
	"go.yaml.in/yaml/v4"
)

// fakeHarness serves a Library through a Fake, counting the adapter calls
// as the upstream's requests; an entry whose token is "refused", or once
// rotated is not "rotated", answers every call Unauthorized, checked per
// call as an upstream checks each request.
type fakeHarness struct {
	caps     mediasource.Capabilities
	id       func(n int) mediasource.NativeID
	lib      *sourcetest.Library
	requests atomic.Int64
	rotated  atomic.Bool
}

func (h *fakeHarness) Kind() mediasource.AdapterKind {
	return mediasource.AdapterKind{Type: "fake", Schema: sourcetest.FakeSchema, New: func(cfg mediasource.Config, _ mediasource.Deps) (mediasource.Adapter, error) {
		return &counted{Adapter: sourcetest.NewFake(h.lib, h.caps), h: h, token: cfg.Values.Secret("token")}, nil
	}}
}

// Serve also lists, for each kind served, a root under each id scheme and
// ones with ids but no scheme, which the contract walks with the rest.
func (h *fakeHarness) Serve(t testing.TB, lib *sourcetest.Library) mediasource.Config {
	h.lib = lib
	for _, r := range schemeRoots(h) {
		lib.Put(r)
	}
	return mediasource.Config{Values: fakeValues(t, "")}
}

// schemeRoots are a TVDB-only, a TMDB-only, an IMDb-only, a both-ids and an
// unidentified both-ids series, and a TMDB-only and an IMDb-only movie, of
// the kinds h serves, numbered from 8001.
func schemeRoots(h *fakeHarness) []sourcetest.LibRoot {
	both := media.ExternalIDs{TVDB: 81189, TMDB: 1396}
	shapes := []struct {
		ids    media.ExternalIDs
		kind   media.Kind
		scheme media.Scheme
		reason mediasource.Reason
	}{
		{media.ExternalIDs{TVDB: 81189}, media.Episode, media.TVDB, mediasource.ReasonNone},
		{media.ExternalIDs{TMDB: 1396}, media.Episode, media.TMDB, mediasource.ReasonNone},
		{media.ExternalIDs{IMDb: 903747}, media.Episode, media.IMDb, mediasource.ReasonNone},
		{both, media.Episode, media.TMDB, mediasource.ReasonNone},
		{both, media.Episode, media.None, mediasource.ReasonSchemeUnknown},
		{media.ExternalIDs{TMDB: 603}, media.Movie, media.TMDB, mediasource.ReasonNone},
		{media.ExternalIDs{IMDb: 133093}, media.Movie, media.IMDb, mediasource.ReasonNone},
	}
	var out []sourcetest.LibRoot
	for i, sh := range shapes {
		if !h.caps.Serves(sh.kind) {
			continue
		}
		id := h.id(8001 + 2*i)
		r := sourcetest.LibRoot{Root: mediasource.Root{
			Native: mediasource.NativeRef{ID: id, Kind: sh.kind}, Title: fmt.Sprintf("Scheme %d", i),
			External: sh.ids, Scheme: sh.scheme, Unidentified: sh.reason,
		}}
		item := mediasource.Item{Native: h.id(8002 + 2*i), VideoPath: fmt.Sprintf("/library/scheme-%d.mkv", i)}
		if sh.kind == media.Episode {
			r.Root.Order = mediasource.Order{ID: "official", KeyOrder: true}
			item.SeriesNumbering = media.Numbering{Scheme: sh.scheme, Season: 1, Episode: 1}
			if sh.scheme == media.None {
				item.SeriesNumbering.Scheme = media.TVDB
			}
		}
		r.Items = []mediasource.Item{item}
		out = append(out, r)
	}
	return out
}

func (*fakeHarness) Refuse(t testing.TB) mediasource.Config {
	return mediasource.Config{Values: fakeValues(t, "refused")}
}

func (h *fakeHarness) Rotate(t testing.TB, _ mediasource.Config) mediasource.Config {
	h.rotated.Store(true)
	return mediasource.Config{Values: fakeValues(t, "rotated")}
}

func (h *fakeHarness) Orders(k media.Kind) bool { return h.caps.Kinds[k].Orders }

func (h *fakeHarness) Requests() int                       { return int(h.requests.Load()) }
func (h *fakeHarness) NativeID(n int) mediasource.NativeID { return h.id(n) }

// Undecodable is false: the Fake's ids are any NativeID text.
func (*fakeHarness) Undecodable() (mediasource.NativeID, bool) { return "", false }

// counted counts every adapter call and refuses one its token no longer
// passes.
type counted struct {
	mediasource.Adapter
	h     *fakeHarness
	token string
}

func (c *counted) call() error {
	c.h.requests.Add(1)
	if c.token == "refused" || c.h.rotated.Load() && c.token != "rotated" {
		return &mediasource.SourceError{Cause: mediasource.Unauthorized}
	}
	return nil
}

func (c *counted) Probe(ctx context.Context) (mediasource.Probe, error) {
	if err := c.call(); err != nil {
		return mediasource.Probe{}, err
	}
	return c.Adapter.Probe(ctx)
}

func (c *counted) Items(ctx context.Context, k []media.Kind, y func(mediasource.Root, []mediasource.Item) error, u mediasource.Unread) error {
	if err := c.call(); err != nil {
		return err
	}
	return c.Adapter.Items(ctx, k, y, u)
}

func (c *counted) Root(ctx context.Context, r mediasource.NativeRef) (mediasource.Root, []mediasource.Item, bool, error) {
	if err := c.call(); err != nil {
		return mediasource.Root{}, nil, false, err
	}
	return c.Adapter.Root(ctx, r)
}

func (c *counted) Changes(ctx context.Context, cur mediasource.Cursor) ([]mediasource.Change, mediasource.Cursor, error) {
	if err := c.call(); err != nil {
		return nil, mediasource.Cursor{}, err
	}
	return c.Adapter.Changes(ctx, cur)
}

func (c *counted) Tags(ctx context.Context) (map[mediasource.TagRef]string, error) {
	if err := c.call(); err != nil {
		return nil, err
	}
	return c.Adapter.Tags(ctx)
}

func (c *counted) Folders(ctx context.Context) ([]string, error) {
	if err := c.call(); err != nil {
		return nil, err
	}
	return c.Adapter.Folders(ctx)
}

func (c *counted) Rescan(ctx context.Context, r mediasource.NativeRef) error {
	if err := c.call(); err != nil {
		return err
	}
	return c.Adapter.Rescan(ctx, r)
}

func (c *counted) Poster(ctx context.Context, r mediasource.NativeRef) (io.ReadCloser, string, bool, error) {
	if err := c.call(); err != nil {
		return nil, "", false, err
	}
	return c.Adapter.Poster(ctx, r)
}

var movieOnly = map[media.Kind]mediasource.KindCapabilities{media.Movie: {}}

func decimal(n int) mediasource.NativeID { return mediasource.NativeID(fmt.Sprint(n)) }

func uuid(n int) mediasource.NativeID {
	return mediasource.NativeID(fmt.Sprintf("%08x-0000-4000-8000-%012x", n, n))
}

func TestContractOverFake(t *testing.T) {
	all := mediasource.KindCapabilities{Changes: true, Rescan: true, Posters: true, Listing: mediasource.ListConsistent}
	kinds := map[string]map[media.Kind]mediasource.KindCapabilities{
		"episode": {media.Episode: all}, "movie": {media.Movie: all}, "both": {media.Episode: all, media.Movie: all},
		"rescan for films only": {media.Episode: {Changes: true, Posters: true}, media.Movie: all},
	}
	ids := map[string]func(int) mediasource.NativeID{"decimal": decimal, "uuid": uuid}
	for kn, k := range kinds {
		for idn, id := range ids {
			t.Run(kn+" "+idn, func(t *testing.T) {
				caps := mediasource.Capabilities{Kinds: k, Events: kn == "both", Tags: true, Folders: true}
				sourcetest.Contract(t, &fakeHarness{caps: caps, id: id})
			})
		}
	}
	t.Run("no optional capability", func(t *testing.T) {
		sourcetest.Contract(t, &fakeHarness{caps: mediasource.Capabilities{Kinds: movieOnly}, id: decimal})
	})
}

func TestFailRootOnlyThatRoot(t *testing.T) {
	lib := &sourcetest.Library{}
	for _, id := range []string{"1", "2", "3"} {
		ref := mediasource.NativeRef{ID: mediasource.NativeID(id), Kind: media.Movie}
		lib.Put(sourcetest.LibRoot{Root: mediasource.Root{Native: ref, Unidentified: mediasource.ReasonNoID}, Items: []mediasource.Item{{Native: ref.ID}}})
	}
	f := sourcetest.NewFake(lib, mediasource.Capabilities{Kinds: movieOnly})
	bad := mediasource.NativeRef{ID: "2", Kind: media.Movie}
	f.FailRoot(bad, &mediasource.SourceError{Cause: mediasource.Unreachable})
	ctx := t.Context()
	if _, _, _, err := f.Root(ctx, bad); err == nil {
		t.Error("Root of the failed root = nil, want its error")
	}
	if _, _, ok, err := f.Root(ctx, mediasource.NativeRef{ID: "1", Kind: media.Movie}); !ok || err != nil {
		t.Errorf("Root of another root = %v %v, want it found", ok, err)
	}
	var yielded, unread []mediasource.NativeID
	err := f.Items(ctx, []media.Kind{media.Movie}, func(r mediasource.Root, _ []mediasource.Item) error {
		yielded = append(yielded, r.Native.ID)
		return nil
	}, mediasource.Unread{Root: func(ref mediasource.NativeRef, se *mediasource.SourceError) error {
		if se.Cause != mediasource.Unreachable {
			t.Errorf("unread cause %v, want the injected unreachable", se.Cause)
		}
		unread = append(unread, ref.ID)
		return nil
	}})
	if err != nil || !slices.Equal(yielded, []mediasource.NativeID{"1", "3"}) || !slices.Equal(unread, []mediasource.NativeID{"2"}) {
		t.Errorf("Items = %v yielded %v unread %v, want 1,3 yielded and 2 unread", err, yielded, unread)
	}
	f.FailRoot(bad, nil)
	if _, _, ok, err := f.Root(ctx, bad); !ok || err != nil {
		t.Errorf("Root after clearing = %v %v, want found", ok, err)
	}
}

func TestFakeKindServesTheFake(t *testing.T) {
	f := sourcetest.NewFake(&sourcetest.Library{}, mediasource.Capabilities{Kinds: movieOnly})
	kind := sourcetest.FakeKind("fake-a", f)
	if kind.Type != "fake-a" || !reflect.DeepEqual(kind.Schema, sourcetest.FakeSchema) {
		t.Errorf("FakeKind = type %q, schema %+v; want fake-a over FakeSchema", kind.Type, kind.Schema)
	}
	for _, token := range []string{"one", "two"} {
		ad, err := kind.New(mediasource.Config{Type: "fake-a", Values: fakeValues(t, token)}, mediasource.Deps{})
		if err != nil || ad != mediasource.Adapter(f) {
			t.Errorf("New(token %s) = %v, %v; want the Fake itself", token, ad, err)
		}
	}
}

func TestFakeChangesExpired(t *testing.T) {
	f := sourcetest.NewFake(&sourcetest.Library{}, mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Movie: {Changes: true}}})
	var cur mediasource.Cursor
	_ = cur.UnmarshalBinary([]byte{9, 9})
	_, _, err := f.Changes(t.Context(), cur)
	var se *mediasource.SourceError
	if !errors.As(err, &se) || se.Cause != mediasource.Expired {
		t.Errorf("Changes from an unreadable cursor = %v, want expired", err)
	}
}

func fakeValues(t testing.TB, token string) formschema.Values {
	t.Helper()
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte("token: "+token+"\n"), &doc); err != nil {
		t.Fatal(err)
	}
	vals, errs := sourcetest.FakeSchema.Decode(doc.Content[0])
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	return vals
}

func TestPageFailingMidKind(t *testing.T) {
	lib := &sourcetest.Library{}
	for _, id := range []mediasource.NativeID{"1", "2", "3"} {
		lib.Put(sourcetest.LibRoot{Root: mediasource.Root{Native: mediasource.NativeRef{ID: id, Kind: media.Movie}, Unidentified: mediasource.ReasonNoID}})
	}
	f := sourcetest.NewFake(lib, mediasource.Capabilities{Kinds: movieOnly})
	f.Page(1, func() { f.FailKind(media.Movie, &mediasource.SourceError{Cause: mediasource.Unreachable}) })
	var yielded []mediasource.NativeID
	var failed []media.Kind
	err := f.Items(t.Context(), []media.Kind{media.Movie}, func(r mediasource.Root, _ []mediasource.Item) error {
		yielded = append(yielded, r.Native.ID)
		return nil
	}, mediasource.Unread{Kind: func(k media.Kind, _ *mediasource.SourceError) error {
		failed = append(failed, k)
		return nil
	}})
	if err != nil || !slices.Equal(yielded, []mediasource.NativeID{"1"}) || !slices.Equal(failed, []media.Kind{media.Movie}) {
		t.Errorf("Items = %v yielded %v unread kinds %v, want 1 yielded, then movies unread", err, yielded, failed)
	}
}

// TestSameIDInTwoInstances: native id 42 in two sources, and under both
// kinds in one, names three roots, each read from its own source.
func TestSameIDInTwoInstances(t *testing.T) {
	both := mediasource.KindCapabilities{Listing: mediasource.ListConsistent}
	caps := mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Episode: both, media.Movie: both}}
	put := func(lib *sourcetest.Library, k media.Kind, title string) {
		lib.Put(sourcetest.LibRoot{Root: mediasource.Root{Native: mediasource.NativeRef{ID: "42", Kind: k}, Title: title, Unidentified: mediasource.ReasonNoID}})
	}
	a, b := &sourcetest.Library{}, &sourcetest.Library{}
	put(a, media.Episode, "A series")
	put(a, media.Movie, "A film")
	put(b, media.Movie, "B film")
	set, err := mediasource.NewSet(
		[]mediasource.AdapterKind{sourcetest.FakeKind("fake-a", sourcetest.NewFake(a, caps)), sourcetest.FakeKind("fake-b", sourcetest.NewFake(b, caps))},
		[]mediasource.Config{{ID: "a", Type: "fake-a"}, {ID: "b", Type: "fake-b"}}, mediasource.Deps{}, sourcetest.TVDBPlaces(),
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(set.Close)
	for _, c := range []struct {
		src   media.SourceID
		kind  media.Kind
		title string
	}{{"a", media.Episode, "A series"}, {"a", media.Movie, "A film"}, {"b", media.Movie, "B film"}} {
		if _, err := set.Probe(t.Context(), c.src); err != nil {
			t.Fatalf("Probe(%s) = %v", c.src, err)
		}
		r, _, ok, err := set.Root(t.Context(), c.src, mediasource.NativeRef{ID: "42", Kind: c.kind})
		if err != nil || !ok || r.Title != c.title {
			t.Errorf("Root(%s, 42, kind %d) = %q %v %v, want %q", c.src, c.kind, r.Title, ok, err, c.title)
		}
	}
	if _, _, ok, err := set.Root(t.Context(), "b", mediasource.NativeRef{ID: "42", Kind: media.Episode}); ok || err != nil {
		t.Errorf("Root(b, 42, episode) = %v %v, want absent: only a lists that series", ok, err)
	}
}

// The Fake's cursor covers the kinds its probe declares Changes for, so a
// film written under a TV-only cursor is no change.
func TestChangesCoverDeclaredKinds(t *testing.T) {
	lib := &sourcetest.Library{}
	f := sourcetest.NewFake(lib, mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Episode: {Changes: true}, media.Movie: {}}})
	_, head, err := f.Changes(t.Context(), mediasource.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	show := mediasource.NativeRef{ID: "1", Kind: media.Episode}
	lib.Put(sourcetest.LibRoot{Root: mediasource.Root{Native: mediasource.NativeRef{ID: "2", Kind: media.Movie}, Title: "Film", Unidentified: mediasource.ReasonNoID}})
	lib.Put(sourcetest.LibRoot{Root: mediasource.Root{Native: show, Title: "Show", Unidentified: mediasource.ReasonNoID}})
	changes, _, err := f.Changes(t.Context(), head)
	if err != nil || len(changes) != 1 || changes[0].Root != show {
		t.Errorf("Changes = %+v (%v), want the show alone", changes, err)
	}
}

// fakeStream runs f's Watch, counting ready and collecting hints, until
// it returns.
type fakeStream struct {
	done  chan error
	hints chan mediasource.Hint
	ready atomic.Int32
}

func openStream(ctx context.Context, f *sourcetest.Fake) *fakeStream {
	s := &fakeStream{done: make(chan error, 1), hints: make(chan mediasource.Hint, 16)}
	go func() { s.done <- f.Watch(ctx, func() { s.ready.Add(1) }, func(h mediasource.Hint) { s.hints <- h }) }()
	synctest.Wait()
	return s
}

func (s *fakeStream) ended() (error, bool) {
	select {
	case err := <-s.done:
		return err, true
	default:
		return nil, false
	}
}

// The Fake's stream sends only what happens after ready, of the kinds it
// serves, and ends at its idle limit, at EndStream, at a failed connect
// and with its context.
func TestFakeStream(t *testing.T) {
	caps := mediasource.Capabilities{Kinds: movieOnly, Events: true}
	film := mediasource.NativeRef{ID: "1", Kind: media.Movie}
	show := mediasource.NativeRef{ID: "1", Kind: media.Episode}
	root := func(ref mediasource.NativeRef) sourcetest.LibRoot {
		return sourcetest.LibRoot{Root: mediasource.Root{Native: ref, Unidentified: mediasource.ReasonNoID}}
	}
	t.Run("after ready, served kinds", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			lib := &sourcetest.Library{}
			lib.Put(root(film))
			f := sourcetest.NewFake(lib, caps)
			s := openStream(t.Context(), f)
			lib.Put(root(show))
			lib.Remove(film)
			synctest.Wait()
			f.SetSilent(true)
			lib.Put(root(film))
			f.Send(mediasource.Hint{Gap: true})
			synctest.Wait()
			if s.ready.Load() != 1 {
				t.Errorf("ready %d times, want once", s.ready.Load())
			}
			if h := <-s.hints; h.Root == nil || *h.Root != film {
				t.Errorf("first hint %+v, want the film's removal", h)
			}
			if h := <-s.hints; !h.Gap {
				t.Errorf("second hint %+v, want the sent gap and nothing while silent", h)
			}
		})
	})
	t.Run("idle limit", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			lib := &sourcetest.Library{}
			f := sourcetest.NewFake(lib, caps)
			f.SetIdle(time.Minute)
			s := openStream(t.Context(), f)
			time.Sleep(30 * time.Second)
			lib.Put(root(film))
			time.Sleep(59 * time.Second)
			synctest.Wait()
			if _, ok := s.ended(); ok {
				t.Fatal("the stream ended within the idle limit of its last event")
			}
			time.Sleep(time.Second)
			synctest.Wait()
			if err, ok := s.ended(); !ok || err != nil {
				t.Errorf("after the idle limit the stream answered %v %v, want nil", ok, err)
			}
		})
	})
	t.Run("EndStream", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := sourcetest.NewFake(&sourcetest.Library{}, caps)
			s := openStream(t.Context(), f)
			f.EndStream()
			synctest.Wait()
			if err, ok := s.ended(); !ok || err != nil {
				t.Errorf("EndStream: the stream answered %v %v, want nil", ok, err)
			}
		})
	})
	t.Run("failed connect", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := sourcetest.NewFake(&sourcetest.Library{}, caps)
			refused := &mediasource.SourceError{Cause: mediasource.Unauthorized}
			f.SetConnect(func(context.Context) error { return refused })
			s := openStream(t.Context(), f)
			if err, ok := s.ended(); !ok || !errors.Is(err, refused) || s.ready.Load() != 0 {
				t.Errorf("failed connect: %v %v with ready %d, want the refusal before ready", ok, err, s.ready.Load())
			}
		})
	})
	t.Run("context ends", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := sourcetest.NewFake(&sourcetest.Library{}, caps)
			ctx, cancel := context.WithCancel(t.Context())
			s := openStream(ctx, f)
			cancel()
			synctest.Wait()
			if err, ok := s.ended(); !ok || err == nil {
				t.Errorf("after its context ended the stream answered %v %v, want an error", ok, err)
			}
		})
	})
}
