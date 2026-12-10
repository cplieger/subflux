package sourcetest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// Harness adapts one source kind to the suite.
type Harness interface {
	Kind() mediasource.AdapterKind
	// Serve starts a fake upstream over lib for the test's lifetime,
	// answering from lib's state at each request, and returns an entry
	// pointing at it. Serve and Refuse return Values decoded by Kind's
	// Schema, as ParseConfigs would.
	Serve(t testing.TB, lib *Library) mediasource.Config
	// Refuse returns an entry whose upstream refuses the credential.
	Refuse(t testing.TB) mediasource.Config
	// Requests counts the requests the upstream has answered.
	Requests() int
	// NativeID is the n-th id, n from 1, in the upstream's id scheme.
	NativeID(n int) mediasource.NativeID
	// Undecodable is a valid NativeID that is no id in the upstream's
	// scheme; false when every NativeID is one.
	Undecodable() (mediasource.NativeID, bool)
	// Rotate has Serve's upstream accept a new credential in place of
	// cfg's, refusing cfg's from then on, and returns cfg carrying it.
	Rotate(t testing.TB, cfg mediasource.Config) mediasource.Config
	// Orders is the Orders capability the upstream's probe declares for
	// kind.
	Orders(kind media.Kind) bool
}

const contractID media.SourceID = "contract"

// secretKey names a field that must be a Secret.
var secretKey = regexp.MustCompile(`(key|token|password|secret)$`)

// Contract runs the adapter suite through a Set over h's kind; each case
// is a subtest named for the behaviour it pins.
func Contract(t *testing.T, h Harness) {
	t.Helper()
	kind := h.Kind()
	t.Run("schema", func(t *testing.T) { checkSchema(t, kind.Schema) })
	lib := &Library{}
	cfg := h.Serve(t, lib)
	cfg.ID, cfg.Type = contractID, kind.Type
	t.Run("New makes no request", func(t *testing.T) {
		before := h.Requests()
		if _, err := kind.New(cfg, mediasource.Deps{}); err != nil {
			t.Fatalf("New = %v", err)
		}
		if n := h.Requests() - before; n != 0 {
			t.Errorf("New sent %d requests, want none", n)
		}
	})
	set := contractSet(t, kind, &cfg)
	snap, err := set.Probe(t.Context(), contractID)
	if err != nil {
		t.Fatalf("Probe = %v", err)
	}
	caps := snap.Probe.Capabilities
	fill(lib, h, caps.Served())
	c := &contract{h: h, lib: lib, set: set, caps: caps}
	t.Run("Orders as stated", c.orders)
	t.Run("Root agrees with Items", c.rootAgrees)
	t.Run("unknown root answers false", c.unknownRoot)
	t.Run("yield error comes back unchanged", c.yieldError)
	t.Run("UnreadRootContinuesWalk", c.unreadRootContinuesWalk)
	if len(caps.CursorKinds()) > 0 {
		t.Run("Changes from the head", c.changesFromHead)
	}
	if len(caps.Served()) > 1 {
		t.Run("one id under both kinds", c.oneIDBothKinds)
	}
	if caps.Events {
		t.Run("Events", c.events)
	}
	t.Run("capable methods answer", func(t *testing.T) { c.capableMethods(t, kind, &cfg) })
	t.Run("FreshAdapter", func(t *testing.T) { c.freshAdapter(t, kind, &cfg) })
	t.Run("refused credential", func(t *testing.T) {
		refused := h.Refuse(t)
		refused.ID, refused.Type = contractID, kind.Type
		set := contractSet(t, kind, &refused)
		_, err := set.Probe(t.Context(), contractID)
		if cause(err) != mediasource.Unauthorized {
			t.Errorf("Probe with a refused credential = %v, want unauthorized", err)
		}
		if _, _, _, err := set.Root(t.Context(), contractID, mediasource.NativeRef{ID: h.NativeID(1), Kind: caps.Served()[0]}); cause(err) != mediasource.Unauthorized {
			t.Errorf("Root before a good probe = %v, want the probe's unauthorized", err)
		}
	})
	t.Run("a false capability is unsupported", c.unsupported)
	t.Run("credential rotation", func(t *testing.T) { c.rotation(t, kind, &cfg) })
}

type contract struct {
	h    Harness
	lib  *Library
	set  *mediasource.Set
	caps mediasource.Capabilities
}

func checkSchema(t *testing.T, s formschema.Schema) {
	seen := map[string]bool{}
	for _, f := range s.Fields {
		if f.Key == "" || seen[f.Key] {
			t.Errorf("schema key %q is empty or repeated", f.Key)
		}
		seen[f.Key] = true
		if secretKey.MatchString(f.Key) && f.Kind != formschema.Secret {
			t.Errorf("schema key %q names a credential but is not a Secret", f.Key)
		}
	}
}

func contractSet(t *testing.T, kind mediasource.AdapterKind, cfg *mediasource.Config) *mediasource.Set {
	t.Helper()
	set, err := mediasource.NewSet([]mediasource.AdapterKind{kind}, []mediasource.Config{*cfg}, mediasource.Deps{Logger: slog.New(slog.DiscardHandler)}, TVDBPlaces())
	if err != nil {
		t.Fatalf("NewSet = %v", err)
	}
	t.Cleanup(set.Close)
	return set
}

// fill puts three roots of each kind: an episode root with two numbered
// items, a movie root with one item.
func fill(lib *Library, h Harness, kinds []media.Kind) {
	n := 0
	next := func() mediasource.NativeID {
		n++
		return h.NativeID(n)
	}
	lib.SetTags(map[mediasource.TagRef]string{mediasource.TagRef(next()): "anime"})
	lib.SetFolders([]string{"/library"})
	for _, k := range kinds {
		for range 3 {
			ref := mediasource.NativeRef{ID: next(), Kind: k}
			r := LibRoot{Root: mediasource.Root{Native: ref, Title: "Title " + string(ref.ID), Unidentified: mediasource.ReasonNoID}}
			if k == media.Movie {
				r.Items = []mediasource.Item{{Native: ref.ID, VideoPath: "/library/" + string(ref.ID) + ".mkv"}}
			} else {
				for e := 1; e <= 2; e++ {
					id := next()
					r.Items = append(r.Items, mediasource.Item{
						Native:          id,
						SeriesNumbering: media.Numbering{Scheme: media.TVDB, Season: 1, Episode: e},
						VideoPath:       "/library/" + string(ref.ID) + fmt.Sprintf("/s01e%02d.mkv", e),
					})
				}
			}
			lib.Put(r)
		}
	}
}

type walked struct {
	roots  map[mediasource.NativeRef]*walkedRoot
	order  []mediasource.NativeRef
	unread []mediasource.NativeRef
}

type walkedRoot struct {
	items []mediasource.Item
	root  mediasource.Root
}

func (c *contract) walk(t *testing.T) walked {
	t.Helper()
	w := walked{roots: map[mediasource.NativeRef]*walkedRoot{}}
	err := c.set.Items(t.Context(), contractID, c.caps.Served(), func(r mediasource.Root, items []mediasource.Item) error {
		w.roots[r.Native] = &walkedRoot{items: items, root: r}
		w.order = append(w.order, r.Native)
		return nil
	}, mediasource.Unread{
		Root: func(ref mediasource.NativeRef, _ *mediasource.SourceError) error {
			w.unread = append(w.unread, ref)
			return nil
		},
		Kind: func(k media.Kind, se *mediasource.SourceError) error {
			t.Errorf("Items reported kind %d unread: %v", k, se)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Items = %v", err)
	}
	return w
}

// orders checks the declared Orders, and that the Set refuses no root the
// source yields; the Set holds a keyed root to its scheme's key order and
// numbering.
func (c *contract) orders(t *testing.T) {
	for _, k := range c.caps.Served() {
		if got, want := c.caps.Kinds[k].Orders, c.h.Orders(k); got != want {
			t.Errorf("kind %d: the probe declares Orders %v, want %v", k, got, want)
		}
	}
	if w := c.walk(t); len(w.unread) != 0 {
		t.Errorf("the Set refused %v", w.unread)
	}
}

// rotation runs last: once rotated, the upstream refuses cfg, which every
// other case's Set sends.
func (c *contract) rotation(t *testing.T, kind mediasource.AdapterKind, cfg *mediasource.Config) {
	rotated := c.h.Rotate(t, *cfg)
	rotated.ID, rotated.Type = contractID, kind.Type
	rc := *c
	rc.set = contractSet(t, kind, &rotated)
	if _, err := rc.set.Probe(t.Context(), contractID); err != nil {
		t.Fatalf("Probe with the rotated credential = %v", err)
	}
	if w := rc.walk(t); !sameRefs(w.order, c.listed()) {
		t.Errorf("Items with the rotated credential yielded %v, want every listed root %v", w.order, c.listed())
	}
	if _, err := c.set.Probe(t.Context(), contractID); cause(err) != mediasource.Unauthorized {
		t.Errorf("Probe of the adapter connected with the replaced credential = %v, want unauthorized", err)
	}
}

func (c *contract) listed() []mediasource.NativeRef {
	roots, _, _, _ := c.lib.Snapshot()
	refs := make([]mediasource.NativeRef, len(roots))
	for i := range roots {
		refs[i] = roots[i].Root.Native
	}
	return refs
}

func (c *contract) rootAgrees(t *testing.T) {
	w := c.walk(t)
	if !sameRefs(w.order, c.listed()) {
		t.Fatalf("Items yielded %v, want every listed root %v", w.order, c.listed())
	}
	for ref, got := range w.roots {
		r, items, ok, err := c.set.Root(t.Context(), contractID, ref)
		if err != nil || !ok {
			t.Errorf("Root(%v) = %v %v, want the root Items yielded", ref, ok, err)
			continue
		}
		//nolint:govet // deepequalerrors: both roots come from one Set over one fake, so a preserved root's causes match field by field
		if !reflect.DeepEqual(r, got.root) || !reflect.DeepEqual(items, got.items) {
			t.Errorf("Root(%v) = %+v %+v, Items yielded %+v %+v", ref, r, items, got.root, got.items)
		}
	}
}

func (c *contract) unknownRoot(t *testing.T) {
	ref := mediasource.NativeRef{ID: c.h.NativeID(9999), Kind: c.caps.Served()[0]}
	if _, _, ok, err := c.set.Root(t.Context(), contractID, ref); ok || err != nil {
		t.Errorf("Root of an unknown root = %v %v, want false and no error", ok, err)
	}
}

var errContractSentinel = errors.New("contract: the caller's own error")

func (c *contract) yieldError(t *testing.T) {
	err := c.set.Items(t.Context(), contractID, c.caps.Served(), func(mediasource.Root, []mediasource.Item) error { return errContractSentinel }, mediasource.Unread{})
	if err != errContractSentinel { //nolint:errorlint // the sentinel itself, unwrapped, is the contract
		t.Errorf("Items = %v, want the yield's error itself", err)
	}
}

func (c *contract) unreadRootContinuesWalk(t *testing.T) {
	roots, _, _, _ := c.lib.Snapshot()
	broken := roots[1]
	broken.ReadFails = true
	c.lib.Put(broken)
	defer func() {
		broken.ReadFails = false
		c.lib.Put(broken)
	}()
	w := c.walk(t)
	want := slices.DeleteFunc(c.listed(), func(r mediasource.NativeRef) bool { return r == broken.Root.Native })
	if !slices.Equal(w.unread, []mediasource.NativeRef{broken.Root.Native}) || !sameRefs(w.order, want) {
		t.Errorf("Items reported %v unread and yielded %v, want %v unread and %v yielded", w.unread, w.order, broken.Root.Native, want)
	}
}

func (c *contract) changesFromHead(t *testing.T) {
	ctx := t.Context()
	changes, head, err := c.set.Changes(ctx, contractID, mediasource.Cursor{})
	if err != nil || len(changes) != 0 {
		t.Fatalf("Changes from the zero cursor = %v %v, want none and the head", changes, err)
	}
	roots, _, _, _ := c.lib.Snapshot()
	changed := roots[0]
	changed.Root.Title += " (renamed)"
	added := roots[2]
	added.Root.Native.ID = c.h.NativeID(5000)
	removed := roots[len(roots)-1].Root.Native
	c.lib.Put(changed)
	c.lib.Put(changed)
	c.lib.Put(added)
	c.lib.Remove(removed)
	want := []mediasource.NativeRef{changed.Root.Native, added.Root.Native, removed}

	raw, err := head.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	var reread mediasource.Cursor
	if err := reread.UnmarshalBinary(raw); err != nil {
		t.Fatal(err)
	}
	for name, cur := range map[string]mediasource.Cursor{"head": head, "head's bytes": reread} {
		got, _, err := c.set.Changes(ctx, contractID, cur)
		refs := make([]mediasource.NativeRef, len(got))
		for i, ch := range got {
			refs[i] = ch.Root
		}
		if err != nil || !sameRefs(refs, want) || len(refs) != len(want) {
			t.Errorf("Changes from the %s = %v %v, want each of %v once", name, refs, err, want)
		}
	}
	c.lib.Put(roots[len(roots)-1])
}

// oneIDBothKinds lists native id n under every served kind: each kind's
// root is its own, read and walked apart.
func (c *contract) oneIDBothKinds(t *testing.T) {
	id := c.h.NativeID(7000)
	put := make([]mediasource.NativeRef, 0, len(c.caps.Served()))
	for _, k := range c.caps.Served() {
		ref := mediasource.NativeRef{ID: id, Kind: k}
		c.lib.Put(LibRoot{Root: mediasource.Root{Native: ref, Title: fmt.Sprintf("Kind %d", k), Unidentified: mediasource.ReasonNoID}})
		put = append(put, ref)
	}
	defer func() {
		for _, ref := range put {
			c.lib.Remove(ref)
		}
	}()
	w := c.walk(t)
	for _, ref := range put {
		want := fmt.Sprintf("Kind %d", ref.Kind)
		if got, ok := w.roots[ref]; !ok || got.root.Title != want {
			t.Errorf("Items did not yield %v as %q", ref, want)
		}
		r, _, ok, err := c.set.Root(t.Context(), contractID, ref)
		if err != nil || !ok || r.Title != want {
			t.Errorf("Root(%v) = %q %v %v, want %q", ref, r.Title, ok, err, want)
		}
	}
}

// watchWait bounds each wait of the Events case on a real upstream.
const watchWait = 10 * time.Second

// events puts a root before Watch, opens it and waits for ready, then puts
// a second root and removes the first: the stream names the put root, then
// the removed one, and no other root; a repeat of a root it named already
// is allowed. Watch ends with its context.
func (c *contract) events(t *testing.T) {
	kind := c.caps.Served()[0]
	gone := mediasource.NativeRef{ID: c.h.NativeID(9002), Kind: kind}
	c.lib.Put(LibRoot{Root: mediasource.Root{Native: gone, Title: "Removed", Unidentified: mediasource.ReasonNoID}})
	removed := false
	defer func() {
		if !removed {
			c.lib.Remove(gone)
		}
	}()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ready := make(chan struct{})
	hints := make(chan mediasource.Hint, 64)
	done := make(chan error, 1)
	go func() {
		done <- c.set.Watch(ctx, contractID, func() { close(ready) }, func(h mediasource.Hint) { hints <- h })
	}()
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("Watch = %v before ready", err)
	case <-time.After(watchWait):
		t.Fatal("Watch did not reach ready")
	}
	put := mediasource.NativeRef{ID: c.h.NativeID(9001), Kind: kind}
	c.lib.Put(LibRoot{Root: mediasource.Root{Native: put, Title: "Pushed", Unidentified: mediasource.ReasonNoID}})
	defer c.lib.Remove(put)
	c.hinted(t, hints, put, nil, "a put")
	c.lib.Remove(gone)
	removed = true
	c.hinted(t, hints, gone, []mediasource.NativeRef{put}, "a deletion")
	c.settled(t, hints, []mediasource.NativeRef{put, gone})
	cancel()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("Watch = %v once its context ended, want nil or the cancellation", err)
		}
	case <-time.After(watchWait):
		t.Error("Watch did not return once its context ended")
	}
}

// hinted waits for a hint naming ref, failing at any hint before it that
// names no root of seen.
func (*contract) hinted(t *testing.T, hints <-chan mediasource.Hint, ref mediasource.NativeRef, seen []mediasource.NativeRef, what string) {
	t.Helper()
	timeout := time.After(watchWait)
	for {
		select {
		case h := <-hints:
			switch {
			case h.Gap || h.Root == nil:
				t.Errorf("after %s the stream sent %+v, want a hint naming %v", what, h, ref)
				return
			case *h.Root == ref:
				return
			case !slices.Contains(seen, *h.Root):
				t.Errorf("after %s the stream named %v, want %v", what, *h.Root, ref)
				return
			}
		case <-timeout:
			t.Errorf("no hint after %s", what)
			return
		}
	}
}

// settleWait is how long the Events case listens for a stray hint once
// every mutation was named.
const settleWait = time.Second

// settled fails at any hint within settleWait naming no root of seen.
func (*contract) settled(t *testing.T, hints <-chan mediasource.Hint, seen []mediasource.NativeRef) {
	t.Helper()
	timeout := time.After(settleWait)
	for {
		select {
		case h := <-hints:
			if h.Gap || h.Root == nil || !slices.Contains(seen, *h.Root) {
				t.Errorf("once every mutation was named the stream sent %+v", h)
			}
		case <-timeout:
			return
		}
	}
}

func (c *contract) capableMethods(t *testing.T, kind mediasource.AdapterKind, cfg *mediasource.Config) {
	ctx := t.Context()
	_, tags, folders, _ := c.lib.Snapshot()
	if c.caps.Tags {
		c.adapterTags(t, kind, cfg, tags)
	}
	if c.caps.Folders {
		c.adapterFolders(t, kind, cfg, folders)
	}
	if _, err := c.set.Probe(ctx, contractID); err != nil {
		t.Errorf("Probe = %v, want nil", err)
	}
	ref := c.listed()[0]
	if c.caps.Kinds[ref.Kind].Rescan {
		if err := c.set.Rescan(ctx, contractID, ref); err != nil {
			t.Errorf("Rescan = %v, want nil", err)
		}
	}
	if c.caps.Kinds[ref.Kind].Posters {
		c.poster(t, ref)
	}
}

// freshAdapter runs Root, Rescan and Poster on a new Set, as after a
// restart, before any Items: each resolves its reference from the id alone.
// An undecodable reference is Protocol from each, never an absent root,
// which the change batch would retire.
func (c *contract) freshAdapter(t *testing.T, kind mediasource.AdapterKind, cfg *mediasource.Config) {
	fresh := contractSet(t, kind, cfg)
	if _, err := fresh.Probe(t.Context(), contractID); err != nil {
		t.Fatalf("Probe = %v", err)
	}
	ref := c.listed()[0]
	for op, a := range c.refAnswers(t, fresh, ref) {
		if !a.found || a.err != nil {
			t.Errorf("%s(%v) on a fresh Set = %v %v, want an answer", op, ref, a.found, a.err)
		}
	}
	id, ok := c.h.Undecodable()
	if !ok {
		return
	}
	for op, a := range c.refAnswers(t, fresh, mediasource.NativeRef{ID: id, Kind: ref.Kind}) {
		if a.found || cause(a.err) != mediasource.Protocol {
			t.Errorf("%s(%q) = %v %v, want protocol", op, id, a.found, a.err)
		}
	}
}

type refAnswer struct {
	err   error
	found bool
}

// refAnswers runs Root, and Rescan and Poster where ref's kind has them, on
// set; a Rescan that succeeds counts as found.
func (c *contract) refAnswers(t *testing.T, set *mediasource.Set, ref mediasource.NativeRef) map[string]refAnswer {
	ctx := t.Context()
	out := map[string]refAnswer{}
	_, _, found, err := set.Root(ctx, contractID, ref)
	out["Root"] = refAnswer{err: err, found: found}
	kc := c.caps.Kinds[ref.Kind]
	if kc.Rescan {
		err := set.Rescan(ctx, contractID, ref)
		out["Rescan"] = refAnswer{err: err, found: err == nil}
	}
	if kc.Posters {
		body, _, found, err := set.Poster(ctx, contractID, ref)
		if body != nil {
			_ = body.Close()
		}
		out["Poster"] = refAnswer{err: err, found: found}
	}
	return out
}

func (*contract) adapterTags(t *testing.T, kind mediasource.AdapterKind, cfg *mediasource.Config, tags map[mediasource.TagRef]string) {
	ad, err := kind.New(*cfg, mediasource.Deps{})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ad.Tags(t.Context()); err != nil || !maps.Equal(got, tags) {
		t.Errorf("Tags = %v %v, want %v", got, err, tags)
	}
}

func (*contract) adapterFolders(t *testing.T, kind mediasource.AdapterKind, cfg *mediasource.Config, folders []string) {
	ad, err := kind.New(*cfg, mediasource.Deps{})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ad.Folders(t.Context()); err != nil || !slices.Equal(got, folders) {
		t.Errorf("Folders = %v %v, want %v", got, err, folders)
	}
}

func (c *contract) poster(t *testing.T, ref mediasource.NativeRef) {
	body, _, _, err := c.set.Poster(t.Context(), contractID, ref)
	if err != nil {
		t.Errorf("Poster = %v, want an answer", err)
	}
	if body != nil {
		_, _ = io.Copy(io.Discard, body)
		_ = body.Close()
	}
}

func (c *contract) unsupported(t *testing.T) {
	ctx := t.Context()
	ref := c.listed()[0]
	calls := map[string]struct {
		call func() error
		has  bool
	}{
		"Changes": {func() error { _, _, err := c.set.Changes(ctx, contractID, mediasource.Cursor{}); return err }, len(c.caps.CursorKinds()) > 0},
		"Rescan":  {func() error { return c.set.Rescan(ctx, contractID, ref) }, c.caps.Kinds[ref.Kind].Rescan},
		"Poster":  {func() error { _, _, _, err := c.set.Poster(ctx, contractID, ref); return err }, c.caps.Kinds[ref.Kind].Posters},
		"Watch":   {func() error { return c.set.Watch(ctx, contractID, func() {}, func(mediasource.Hint) {}) }, c.caps.Events},
	}
	for name, m := range calls {
		if !m.has && cause(m.call()) != mediasource.Unsupported {
			t.Errorf("%s without the capability did not answer unsupported", name)
		}
	}
}

func cause(err error) mediasource.Cause {
	var se *mediasource.SourceError
	if !errors.As(err, &se) {
		return 0
	}
	return se.Cause
}

func sameRefs(a, b []mediasource.NativeRef) bool {
	return len(a) == len(b) && !slices.ContainsFunc(a, func(r mediasource.NativeRef) bool { return !slices.Contains(b, r) })
}

// OwnPlaces is a catalogue of scheme Of answering every listed episode at
// its own place with no evidence, so a Set over it keys what the adapter
// lists.
type OwnPlaces struct{ Of media.Scheme }

// TVDBPlaces is the catalogues of a Set built as subflux builds it with
// no TMDB token, TVDB's alone, each an OwnPlaces.
func TVDBPlaces() []mediasource.OrderCatalogue {
	return []mediasource.OrderCatalogue{OwnPlaces{media.TVDB}}
}

// Scheme is Of.
func (o OwnPlaces) Scheme() media.Scheme { return o.Of }

// Join answers q's episodes at their own places.
func (OwnPlaces) Join(_ context.Context, q mediasource.JoinQuery) ([]mediasource.Joined, *mediasource.RootEvidence, error) { //nolint:gocritic // hugeParam: mediasource.OrderCatalogue passes the query by value
	out := make([]mediasource.Joined, len(q.Episodes))
	for i, e := range q.Episodes {
		out[i] = mediasource.Joined{Season: e.Season, Episode: e.Episode, Absolute: e.Absolute, OK: true}
	}
	return out, nil, nil
}
