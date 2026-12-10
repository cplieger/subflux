package sourcetest

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// Fake serves a Library as an adapter. Fail makes an operation's calls
// answer an error, FailRoot makes one root's read fail and FailKind makes a
// kind's enumeration fail, each until cleared with a nil error; Fail("Watch")
// fails a stream's connect. Its ids may be any NativeID text, decimal or
// UUID-shaped, so Set and scan tests cover both. Safe for concurrent use.
type Fake struct {
	lib      *Library
	fail     map[string]*mediasource.SourceError
	failRoot map[mediasource.NativeRef]*mediasource.SourceError
	failKind map[media.Kind]*mediasource.SourceError
	between  func()
	// connect, wake, sent, ends, idle and silent are the stream's; wake is
	// closed and dropped at each change to them.
	connect  func(context.Context) error
	wake     chan struct{}
	probe    mediasource.Probe
	sent     []mediasource.Hint
	pageSize int
	ends     uint64
	idle     time.Duration
	mu       sync.Mutex
	silent   bool
}

var _ mediasource.Adapter = (*Fake)(nil)

// NewFake serves lib, its probe answering caps with an empty Instance.
func NewFake(lib *Library, caps mediasource.Capabilities) *Fake {
	return &Fake{
		lib: lib, probe: mediasource.Probe{Version: "fake", Capabilities: caps},
		fail: map[string]*mediasource.SourceError{}, failRoot: map[mediasource.NativeRef]*mediasource.SourceError{},
		failKind: map[media.Kind]*mediasource.SourceError{},
	}
}

// SetProbe makes every later Probe answer p.
func (f *Fake) SetProbe(p mediasource.Probe) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.probe = p
}

// FailKind makes Items report kind k to unread.Kind with err, before any of
// its roots, and go on; a nil err clears it.
func (f *Fake) FailKind(k media.Kind, err *mediasource.SourceError) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err == nil {
		delete(f.failKind, k)
		return
	}
	f.failKind[k] = err
}

// Page makes Items list each kind by offset, size roots a page, reading
// the library and FailKind afresh for every page and calling between after
// each page that has a next one; size 0 lists in one read. A kind the probe declares
// ListConsistent whose count moved since its first page is reported to
// unread.Kind, as an adapter checking the app's total; any other kind
// skips what a deletion shifted past the next page's offset.
func (f *Fake) Page(size int, between func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pageSize, f.between = size, between
}

// Fail makes every call of op, an Adapter method's name, answer err; a nil
// err clears it.
func (f *Fake) Fail(op string, err *mediasource.SourceError) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err == nil {
		delete(f.fail, op)
		return
	}
	f.fail[op] = err
}

// FailRoot makes Root(ref) answer err and Items report ref to unread with
// err and go on; a nil err clears it.
func (f *Fake) FailRoot(ref mediasource.NativeRef, err *mediasource.SourceError) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err == nil {
		delete(f.failRoot, ref)
		return
	}
	f.failRoot[ref] = err
}

// FakeSchema is FakeKind's form: an optional url, a token secret, a
// library selector and a display-only public url.
var FakeSchema = formschema.Schema{Fields: []formschema.Field{
	{Key: "url", Label: "URL", Kind: formschema.String, Identity: formschema.IdentityConnection},
	{Key: "token", Label: "Token", Kind: formschema.Secret},
	{Key: "library", Label: "Library", Kind: formschema.String},
	{Key: "public_url", Label: "Public URL", Kind: formschema.String, Identity: formschema.IdentityDisplay},
}}

// FakeKind registers f under typ, for a Set built in a test; every entry of
// that type is served by f.
func FakeKind(typ string, f *Fake) mediasource.AdapterKind {
	return mediasource.AdapterKind{
		Type:    typ,
		Display: "Fake",
		Schema:  FakeSchema,
		New:     func(mediasource.Config, mediasource.Deps) (mediasource.Adapter, error) { return f, nil },
	}
}

// failed answers a copy of op's injected failure, or the cancelled
// context's, as an adapter would.
func (f *Fake) failed(ctx context.Context, op string) error {
	if err := ctx.Err(); err != nil {
		return &mediasource.SourceError{Cause: mediasource.Unreachable, Err: err}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if se := f.fail[op]; se != nil {
		c := *se
		return &c
	}
	return nil
}

// rootFailure answers a copy of ref's injected failure, else the
// library's ReadFails as an unreachable read.
func (f *Fake) rootFailure(r *LibRoot) *mediasource.SourceError {
	f.mu.Lock()
	defer f.mu.Unlock()
	if se := f.failRoot[r.Root.Native]; se != nil {
		c := *se
		return &c
	}
	if r.ReadFails {
		return &mediasource.SourceError{Cause: mediasource.Unreachable, Err: errRootRead}
	}
	return nil
}

var errRootRead = errors.New("the upstream failed this root's read")

// Probe answers the set probe unless Fail("Probe") is set.
func (f *Fake) Probe(ctx context.Context) (mediasource.Probe, error) {
	if err := f.failed(ctx, "Probe"); err != nil {
		return mediasource.Probe{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.probe
	p.Capabilities.Kinds = maps.Clone(p.Capabilities.Kinds)
	return p, nil
}

// Items walks the library's roots of kinds in insertion order, a failing
// kind reported first and its roots left out.
func (f *Fake) Items(ctx context.Context, kinds []media.Kind, yield func(mediasource.Root, []mediasource.Item) error, unread mediasource.Unread) error {
	if err := f.failed(ctx, "Items"); err != nil {
		return err
	}
	want, err := f.readable(kinds, unread)
	if err != nil {
		return err
	}
	f.mu.Lock()
	size, between := f.pageSize, f.between
	f.mu.Unlock()
	if size > 0 {
		return f.paged(ctx, kinds, want, size, between, yield, unread)
	}
	roots, _, _, _ := f.lib.Snapshot()
	for i := range roots {
		if err := ctx.Err(); err != nil {
			return &mediasource.SourceError{Cause: mediasource.Unreachable, Err: err}
		}
		r := &roots[i]
		if !want[r.Root.Native.Kind] {
			continue
		}
		if err := f.list(r, yield, unread); err != nil {
			return err
		}
	}
	return nil
}

// list yields r, or reports it unread when its read fails.
func (f *Fake) list(r *LibRoot, yield func(mediasource.Root, []mediasource.Item) error, unread mediasource.Unread) error {
	if se := f.rootFailure(r); se != nil {
		return unread.Root(r.Root.Native, se)
	}
	return yield(r.Root, r.Items)
}

// paged is Items under Page: each wanted kind of kinds in turn, by offset.
func (f *Fake) paged(ctx context.Context, kinds []media.Kind, want map[media.Kind]bool, size int, between func(), yield func(mediasource.Root, []mediasource.Item) error, unread mediasource.Unread) error {
	for _, k := range kinds {
		if !want[k] {
			continue
		}
		if err := f.pageKind(ctx, k, size, between, yield, unread); err != nil {
			return err
		}
	}
	return nil
}

func (f *Fake) pageKind(ctx context.Context, k media.Kind, size int, between func(), yield func(mediasource.Root, []mediasource.Item) error, unread mediasource.Unread) error {
	f.mu.Lock()
	consistent := f.probe.Capabilities.Kinds[k].Listing == mediasource.ListConsistent
	f.mu.Unlock()
	total := len(f.ofKind(k))
	for offset := 0; ; offset += size {
		if err := ctx.Err(); err != nil {
			return &mediasource.SourceError{Cause: mediasource.Unreachable, Err: err}
		}
		if se := f.kindFailure(k); se != nil {
			return unread.Kind(k, se)
		}
		roots := f.ofKind(k)
		if consistent && len(roots) != total {
			return unread.Kind(k, &mediasource.SourceError{Cause: mediasource.Unreachable, Err: errListingMoved})
		}
		if err := f.listPage(roots[min(offset, len(roots)):min(offset+size, len(roots))], yield, unread); err != nil {
			return err
		}
		if offset+size >= len(roots) {
			return nil
		}
		if between != nil {
			between()
		}
	}
}

func (f *Fake) listPage(page []LibRoot, yield func(mediasource.Root, []mediasource.Item) error, unread mediasource.Unread) error {
	for i := range page {
		if err := f.list(&page[i], yield, unread); err != nil {
			return err
		}
	}
	return nil
}

var errListingMoved = errors.New("the listing's total moved between pages")

func (f *Fake) ofKind(k media.Kind) []LibRoot {
	roots, _, _, _ := f.lib.Snapshot()
	return slices.DeleteFunc(roots, func(r LibRoot) bool { return r.Root.Native.Kind != k })
}

// readable reports each failing kind of kinds to unread.Kind and answers
// the others.
func (f *Fake) readable(kinds []media.Kind, unread mediasource.Unread) (map[media.Kind]bool, error) {
	want := map[media.Kind]bool{}
	for _, k := range kinds {
		se := f.kindFailure(k)
		if se == nil {
			want[k] = true
			continue
		}
		if err := unread.Kind(k, se); err != nil {
			return nil, err
		}
	}
	return want, nil
}

// kindFailure answers a copy of k's injected failure, nil when none.
func (f *Fake) kindFailure(k media.Kind) *mediasource.SourceError {
	f.mu.Lock()
	defer f.mu.Unlock()
	if se := f.failKind[k]; se != nil {
		c := *se
		return &c
	}
	return nil
}

// Root reads one root; false when the library lists none.
func (f *Fake) Root(ctx context.Context, ref mediasource.NativeRef) (mediasource.Root, []mediasource.Item, bool, error) {
	if err := f.failed(ctx, "Root"); err != nil {
		return mediasource.Root{}, nil, false, err
	}
	r, ok := f.find(ref)
	if !ok {
		return mediasource.Root{}, nil, false, nil
	}
	if se := f.rootFailure(&r); se != nil {
		return mediasource.Root{}, nil, false, se
	}
	return r.Root, r.Items, true, nil
}

func (f *Fake) find(ref mediasource.NativeRef) (LibRoot, bool) {
	roots, _, _, _ := f.lib.Snapshot()
	for i := range roots {
		if roots[i].Root.Native == ref {
			return roots[i], true
		}
	}
	return LibRoot{}, false
}

// cursorVersion leads the Fake's cursor: a version byte, then the last
// event's Seq as a big-endian uint64.
const cursorVersion = 1

// Changes names each root of an event after cur once, in event order, of
// the kinds the probe declares Changes for; the zero Cursor takes the head
// and an unreadable one is Expired.
func (f *Fake) Changes(ctx context.Context, cur mediasource.Cursor) ([]mediasource.Change, mediasource.Cursor, error) {
	if err := f.failed(ctx, "Changes"); err != nil {
		return nil, mediasource.Cursor{}, err
	}
	_, _, _, events := f.lib.Snapshot()
	head := uint64(len(events))
	raw, _ := cur.MarshalBinary()
	if len(raw) == 0 {
		return nil, seqCursor(head), nil
	}
	if len(raw) != 9 || raw[0] != cursorVersion || binary.BigEndian.Uint64(raw[1:]) > head {
		return nil, mediasource.Cursor{}, &mediasource.SourceError{Cause: mediasource.Expired, Err: errors.New("unreadable cursor")}
	}
	f.mu.Lock()
	covered := maps.Clone(f.probe.Capabilities.Kinds)
	f.mu.Unlock()
	var out []mediasource.Change
	seen := map[mediasource.NativeRef]bool{}
	for _, e := range events[binary.BigEndian.Uint64(raw[1:]):] {
		if covered[e.Root.Kind].Changes && !seen[e.Root] {
			seen[e.Root] = true
			out = append(out, mediasource.Change{Root: e.Root})
		}
	}
	return out, seqCursor(head), nil
}

func seqCursor(seq uint64) mediasource.Cursor {
	var c mediasource.Cursor
	_ = c.UnmarshalBinary(binary.BigEndian.AppendUint64([]byte{cursorVersion}, seq))
	return c
}

// SetConnect makes each later Watch run connect before it subscribes; an
// error from it fails that connect.
func (f *Fake) SetConnect(connect func(context.Context) error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.connect = connect
}

// SetSilent makes open streams send no event while on, as an upstream
// whose stream stays open but delivers nothing.
func (f *Fake) SetSilent(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.silent = on
	f.wakeLocked()
}

// Send has the next stream to deliver send h as it is, checked or not.
func (f *Fake) Send(h mediasource.Hint) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, h)
	f.wakeLocked()
}

// EndStream ends every open stream, each Watch returning nil.
func (f *Fake) EndStream() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ends++
	f.wakeLocked()
}

// SetIdle makes a stream return nil once d passes with nothing sent; 0, the
// default, never.
func (f *Fake) SetIdle(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.idle = d
	f.wakeLocked()
}

func (f *Fake) wakeLocked() {
	if f.wake != nil {
		close(f.wake)
		f.wake = nil
	}
}

// Watch subscribes to the library, calls ready, then sends a hint naming
// the root of each later event of a kind the probe serves, unless silent,
// and each Send, until ctx ends, EndStream or the idle limit.
func (f *Fake) Watch(ctx context.Context, ready func(), emit func(mediasource.Hint)) error {
	if err := f.failed(ctx, "Watch"); err != nil {
		return err
	}
	f.mu.Lock()
	connect := f.connect
	f.mu.Unlock()
	if connect != nil {
		if err := connect(ctx); err != nil {
			return err
		}
	}
	events, _ := f.lib.watch()
	f.mu.Lock()
	ends := f.ends
	f.mu.Unlock()
	ready()
	return f.stream(ctx, ends, len(events), emit)
}

// stream sends from the library's event next until the stream ends.
func (f *Fake) stream(ctx context.Context, ends uint64, next int, emit func(mediasource.Hint)) error {
	last := time.Now()
	for {
		out, wake, idle, ended := f.take(ends)
		if ended {
			return nil
		}
		events, changed := f.lib.watch()
		out = append(out, f.hints(events[next:])...)
		next = len(events)
		for _, h := range out {
			emit(h)
		}
		if len(out) > 0 {
			last = time.Now()
		}
		switch err := f.await(ctx, wake, changed, last, idle); {
		case errors.Is(err, errIdle):
			return nil
		case err != nil:
			return err
		}
	}
}

// take answers and drops the sent hints, with the stream's wake channel,
// its idle limit and whether EndStream was called since ends.
func (f *Fake) take(ends uint64) (sent []mediasource.Hint, wake <-chan struct{}, idle time.Duration, ended bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.wake == nil {
		f.wake = make(chan struct{})
	}
	sent, f.sent = f.sent, nil
	return sent, f.wake, f.idle, f.ends != ends
}

// hints names the roots of events of a kind the probe serves, none while
// silent.
func (f *Fake) hints(events []Event) []mediasource.Hint {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []mediasource.Hint
	for _, e := range events {
		if _, ok := f.probe.Capabilities.Kinds[e.Root.Kind]; ok && !f.silent {
			out = append(out, mediasource.Hint{Root: &e.Root})
		}
	}
	return out
}

// await waits for a change to the stream or the library; errIdle once the
// idle limit after last passes, which Watch answers as nil.
func (*Fake) await(ctx context.Context, wake, changed <-chan struct{}, last time.Time, idle time.Duration) error {
	var limit <-chan time.Time
	if idle > 0 {
		t := time.NewTimer(time.Until(last.Add(idle)))
		defer t.Stop()
		limit = t.C
	}
	select {
	case <-ctx.Done():
		return &mediasource.SourceError{Cause: mediasource.Unreachable, Err: ctx.Err()}
	case <-limit:
		return errIdle
	case <-wake:
	case <-changed:
	}
	return nil
}

var errIdle = errors.New("the stream sent nothing for its idle limit")

// Tags answers the library's tags.
func (f *Fake) Tags(ctx context.Context) (map[mediasource.TagRef]string, error) {
	if err := f.failed(ctx, "Tags"); err != nil {
		return nil, err
	}
	_, tags, _, _ := f.lib.Snapshot()
	return maps.Clone(tags), nil
}

// Folders answers the library's folders.
func (f *Fake) Folders(ctx context.Context) ([]string, error) {
	if err := f.failed(ctx, "Folders"); err != nil {
		return nil, err
	}
	_, _, folders, _ := f.lib.Snapshot()
	return folders, nil
}

// Rescan answers nil unless Fail("Rescan") is set.
func (f *Fake) Rescan(ctx context.Context, _ mediasource.NativeRef) error {
	return f.failed(ctx, "Rescan")
}

// Poster answers "poster:<id>" as image/jpeg for a listed root, false for
// any other.
func (f *Fake) Poster(ctx context.Context, ref mediasource.NativeRef) (body io.ReadCloser, contentType string, found bool, err error) {
	if failed := f.failed(ctx, "Poster"); failed != nil {
		return nil, "", false, failed
	}
	if _, ok := f.find(ref); !ok {
		return nil, "", false, nil
	}
	return io.NopCloser(strings.NewReader("poster:" + string(ref.ID))), "image/jpeg", true, nil
}
