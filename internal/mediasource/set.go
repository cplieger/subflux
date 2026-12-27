package mediasource

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/cplieger/go/pathinside"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/media"
)

// Adapter answers for one configured source. New makes no request and starts
// no goroutine; every failure is a *SourceError; a zero Cursor passed to
// Changes takes the head; it is safe for concurrent use. Every method
// resolves a NativeRef from its id alone, so it works on a fresh adapter,
// and an id it cannot decode is Protocol, never absent.
type Adapter interface {
	// Probe connects, identifies the app, its version and the instance, and
	// answers what the instance can do now. It only reads.
	Probe(context.Context) (Probe, error)
	// Items enumerates the roots of kinds, all served by the last probe. It
	// returns its yield's or unread's error unchanged and stops. It reports
	// a root it lists but cannot read to unread.Root, and a kind it could
	// not finish enumerating to unread.Kind, and goes on.
	Items(ctx context.Context, kinds []media.Kind, yield func(Root, []Item) error, unread Unread) error
	Root(context.Context, NativeRef) (Root, []Item, bool, error)
	Changes(context.Context, Cursor) ([]Change, Cursor, error)
	// Watch holds the instance's push stream open, calls ready once the
	// remote side accepted the subscription, within StreamConnect, and emit
	// per Hint, and returns when the stream ends, ctx ends or nothing, event
	// or keep-alive, arrived for the adapter's idle limit.
	Watch(ctx context.Context, ready func(), emit func(Hint)) error
	Tags(context.Context) (map[TagRef]string, error)
	Folders(context.Context) ([]string, error)
	Rescan(context.Context, NativeRef) error
	Poster(context.Context, NativeRef) (io.ReadCloser, string, bool, error)
}

// Unread is Items' report of what a walk could not read. Root names one
// root it lists but cannot read or must refuse; Kind names a kind whose
// enumeration failed before it listed every root, so no root of that kind
// may be taken for gone. Both must be non-nil. The walk goes on when
// either returns nil; a non-nil return ends it with that error.
type Unread struct {
	Root func(NativeRef, *SourceError) error
	Kind func(media.Kind, *SourceError) error
}

// AdapterKind registers one source type. New refuses a configuration
// problem with a *formschema.FieldError at the field, Path relative to the
// entry, in neutral words; any other error is shown through PublicText.
type AdapterKind struct {
	New  func(Config, Deps) (Adapter, error)
	Type string
	// Display is the app's name, the only app name the core shows.
	Display string
	Schema  formschema.Schema
}

// Config is one parsed sources entry. Index is its position in the
// section, enabled: false entries counted, so a field error about it names
// sources[Index].
type Config struct {
	Values       formschema.Values
	ID           media.SourceID
	Type         string
	PathMappings []PathMapping
	// ExcludeTags is nil when the entry names none, so the default label
	// applies where the source lists tags; a non-nil list, empty included,
	// is the user's own.
	ExcludeTags []string
	Index       int
}

// PathMapping maps a source's From prefix to the local To prefix.
type PathMapping struct{ From, To string }

// Deps is what an adapter's New may copy; a nil field takes the adapter's
// default. Proxy picks the proxy of each request an adapter's own client
// sends; nil, or a nil URL, dials direct, never the environment's proxy.
// HTTP, when set, is a client whose transport the caller owns, which
// Proxy does not reach. StateDir is the Set's alone: subflux's own state
// directory, which a source's folder may not be or contain, so a source
// never makes it a media root; "" checks none.
type Deps struct {
	HTTP     *http.Client
	Proxy    func(*http.Request) (*url.URL, error)
	Logger   *slog.Logger
	StateDir string
}

// Set is the configured sources behind one check of every answer. It is
// safe for concurrent use; its owner calls Close when it is done with it.
type Set struct {
	orders map[media.Scheme]OrderCatalogue
	// ctx ends the Set's own work, the probes and folder reads, at Close.
	ctx     context.Context
	cancel  context.CancelFunc
	byID    map[media.SourceID]*source
	onRoots atomic.Pointer[func()]
	log     *slog.Logger
	// stateDir is subflux's own state directory, which no folder may be
	// or contain; "" checks none.
	stateDir string
	ids      []media.SourceID
	subs     []*subscriber
	work     sync.WaitGroup
	lifeMu   sync.Mutex // guards closed and subs and orders each publication of a source's folders or probe; taken before any source's roots.mu or probe.mu
	closed   bool
}

type source struct {
	adapter Adapter
	labels  map[string]struct{}
	// held is guarded by probe.mu.
	held     *heldCaches
	id       media.SourceID
	display  string
	tags     tagCache
	m        Mapper
	schema   formschema.Schema
	cfg      Config
	roots    rootCache
	probe    probeState
	explicit bool // cfg names its own exclude_tags
}

// NewSet builds each entry's adapter over deps, keying episodes through
// catalogues, at most one per scheme, refusing an unknown type, a duplicate
// id, a failing New, a nil catalogue or two of one scheme: ParseConfigs ran
// the entry checks, so any of them is a programming fault. It starts each
// source's first probe in the background; Close ends them.
func NewSet(kinds []AdapterKind, cfgs []Config, deps Deps, catalogues []OrderCatalogue) (*Set, error) {
	orders, err := byScheme(catalogues)
	if err != nil {
		return nil, err
	}
	log := deps.Logger
	if log == nil {
		log = slog.Default()
	}
	s := &Set{orders: orders, byID: make(map[media.SourceID]*source, len(cfgs)), log: log, stateDir: deps.StateDir}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	for _, cfg := range cfgs {
		i := slices.IndexFunc(kinds, func(k AdapterKind) bool { return k.Type == cfg.Type })
		if i < 0 {
			return nil, errtext.Errorf("source %s is of no known source type", errtext.Own(string(cfg.ID)))
		}
		if _, dup := s.byID[cfg.ID]; dup {
			return nil, errtext.Errorf("source %s is configured twice", errtext.Own(string(cfg.ID)))
		}
		cfg.PathMappings = slices.Clone(cfg.PathMappings)
		cfg.ExcludeTags = slices.Clone(cfg.ExcludeTags)
		ad, err := kinds[i].New(cfg, deps)
		if err != nil {
			return nil, errtext.Errorf("could not build source %s: %w", errtext.Own(string(cfg.ID)), err)
		}
		src := &source{
			id: cfg.ID, cfg: cfg, schema: kinds[i].Schema, display: kinds[i].Display, adapter: ad,
			m: NewMapper(cfg.PathMappings), labels: labelSet(cfg.ExcludeTags), explicit: cfg.ExcludeTags != nil,
		}
		if !src.explicit {
			src.labels = labelSet([]string{defaultExcludeTag})
		}
		src.probe.first = make(chan struct{})
		s.byID[cfg.ID] = src
		s.ids = append(s.ids, cfg.ID)
	}
	for _, id := range s.ids {
		src := s.byID[id]
		s.work.Go(func() { s.firstProbe(src) })
	}
	return s, nil
}

// Sources lists the configured ids in entry order.
func (s *Set) Sources() []media.SourceID { return slices.Clone(s.ids) }

// Label names a source to the user, "{id}, {display}", since two sources
// of one app share a Display.
func (s *Set) Label(id media.SourceID) errtext.Value {
	if src, ok := s.byID[id]; ok && src.display != "" {
		return errtext.Own(string(id) + ", " + src.display)
	}
	return errtext.Own(string(id))
}

// call starts one Set call: UnknownSource for an unknown id, the first
// probe's error before a good probe, Unsupported when need is false for
// the probed capabilities.
func (s *Set) call(ctx context.Context, id media.SourceID, op string, need func(*Capabilities) bool) (*answer, error) {
	src, ok := s.byID[id]
	if !ok {
		return nil, &SourceError{Source: id, Op: op, Cause: UnknownSource}
	}
	snap, err := s.ready(ctx, src, op)
	if err != nil {
		return nil, err
	}
	caps := snap.Probe.Capabilities
	if need != nil && !need(&caps) {
		return nil, &SourceError{Source: id, Op: op, Cause: Unsupported}
	}
	return &answer{src: src, set: s, caps: caps, log: s.log, op: op, gen: snap.Generation}, nil
}

// kindNeeds is a call's need for one kind's capability.
func kindNeeds(k media.Kind, has func(KindCapabilities) bool) func(*Capabilities) bool {
	return func(c *Capabilities) bool {
		kc, ok := c.Kinds[k]
		return ok && has(kc)
	}
}

var errNoAnswer = errtext.Errorf("did not answer in time: %w", context.DeadlineExceeded)

// fail maps an adapter call's error: the caller's cancellation unwrapped, a
// passed deadline Unreachable unless the source answered, anything else
// through adapterError. The Set sees each mapped answer for its re-probe
// rules.
func fail(ctx context.Context, a *answer, err error) error {
	out := mapFailure(ctx, a, err)
	a.note(out)
	return out
}

func mapFailure(ctx context.Context, a *answer, err error) error {
	switch ctxErr := ctx.Err(); {
	case err == nil:
		return nil
	case errors.Is(ctxErr, context.Canceled):
		return ctxErr
	case errors.Is(ctxErr, context.DeadlineExceeded) && !answered(err):
		return &SourceError{Source: a.src.id, Op: a.op, Cause: Unreachable, Err: errNoAnswer, Detail: "it did not answer in time"}
	}
	return a.adapterError(err)
}

// answered reports whether err is the source's own classified answer, which
// a deadline passing after it must not replace: a rescan the source may have
// run is never sent again, even when its reply was the part cut by the
// deadline.
func answered(err error) bool {
	if errors.Is(err, ErrRescanOutcomeUnknown) {
		return true
	}
	var se *SourceError
	return errors.As(err, &se) && se != nil && se.Cause != 0 && !errors.Is(err, context.DeadlineExceeded)
}

// Items walks the source's roots of kinds, yielding each after its answer
// check, exclusion and keys; a root whose catalogue cannot place its order
// now is yielded preserved, outside both bounds below. A root breaking a
// per-root bound goes to unread.Root unyielded, as do the adapter's reports,
// and a kind the adapter could not finish to unread.Kind. An identity
// violation, an unserved kind, a join's store failure, the walkFailBudget-th
// consecutive unread root the source failed or the unread root past
// maxUnreadRoots fails the call; a yield or unread error comes back unwrapped.
func (s *Set) Items(ctx context.Context, id media.SourceID, kinds []media.Kind, yield func(Root, []Item) error, unread Unread) error {
	a, err := s.call(ctx, id, "Items", nil)
	if err != nil {
		return err
	}
	for _, k := range kinds {
		if !a.caps.Serves(k) {
			return &SourceError{Source: id, Op: "Items", Cause: Unsupported, Err: errtext.Errorf("kind %d is not one this source serves", k)}
		}
	}
	excluded, err := s.exclusions(ctx, a, true)
	if err != nil {
		return err
	}
	w := &walk{a: a, orders: s.orders, yield: yield, unread: unread, excluded: excluded, kinds: slices.Clone(kinds), seen: map[NativeRef]struct{}{}}
	err = a.guard(func() error {
		return a.src.adapter.Items(ctx, slices.Clone(kinds), func(r Root, items []Item) error { return w.root(ctx, r, items) },
			Unread{Root: w.adapterUnread, Kind: w.adapterUnreadKind})
	})
	if w.end != nil {
		return w.end
	}
	return fail(ctx, a, err)
}

func byScheme(catalogues []OrderCatalogue) (map[media.Scheme]OrderCatalogue, error) {
	orders := make(map[media.Scheme]OrderCatalogue, len(catalogues))
	for _, c := range catalogues {
		if c == nil || reflect.ValueOf(c).Kind() == reflect.Pointer && reflect.ValueOf(c).IsNil() {
			return nil, errtext.New("the media sources were given a nil catalogue")
		}
		sc := c.Scheme()
		switch _, dup := orders[sc]; {
		case sc != media.TVDB && sc != media.TMDB && sc != media.IMDb:
			return nil, errtext.Errorf("the media sources were given a catalogue of unknown scheme %d", sc)
		case dup:
			return nil, errtext.Errorf("the media sources were given two catalogues of scheme %d", sc)
		}
		orders[sc] = c
	}
	return orders, nil
}

// walk is one Items call's state. end is the first error that ends it, the
// caller's own or a refusal, and wins over whatever the adapter returns.
type walk struct {
	end      error
	orders   map[media.Scheme]OrderCatalogue
	a        *answer
	yield    func(Root, []Item) error
	unread   Unread
	excluded map[TagRef]struct{}
	seen     map[NativeRef]struct{}
	kinds    []media.Kind
	failed   []media.Kind
	run      int
	total    int
}

func (w *walk) root(ctx context.Context, r Root, items []Item) error {
	if w.end != nil {
		return w.end
	}
	if se := w.identity(r.Native); se != nil {
		return w.stop(se)
	}
	out, se := w.a.items(&r, items, w.excluded)
	if se != nil {
		return w.skip(r.Native, se)
	}
	root := w.a.root(r)
	if err := w.a.key(ctx, w.orders, &root, titlesOf(items), out); err != nil {
		w.end = err
		return err
	}
	// The source answered the root, preserved or not, which ends a run of
	// its failures.
	w.run = 0
	if err := w.yield(root, out); err != nil {
		w.end = err
		return err
	}
	return nil
}

func (w *walk) adapterUnread(ref NativeRef, se *SourceError) error {
	if w.end != nil {
		return w.end
	}
	if bad := w.identity(ref); bad != nil {
		return w.stop(bad)
	}
	if se == nil {
		return w.skip(ref, w.a.refuse(errtext.New("a root was reported unread with no error")))
	}
	mapped := w.a.adapterError(se)
	w.a.note(mapped)
	return w.skip(ref, mapped)
}

// adapterUnreadKind passes on a kind the adapter could not finish, once per
// kind and only for a kind the walk asked for.
func (w *walk) adapterUnreadKind(k media.Kind, se *SourceError) error {
	if w.end != nil {
		return w.end
	}
	if !slices.Contains(w.kinds, k) || slices.Contains(w.failed, k) {
		return w.stop(w.a.refuse(errtext.Errorf("kind %d reported unread twice or unasked", k)))
	}
	w.failed = append(w.failed, k)
	if se == nil {
		se = w.a.refuse(errtext.Errorf("kind %d reported unread with no error", k))
	} else {
		se = w.a.adapterError(se)
	}
	if err := w.unread.Kind(k, se); err != nil {
		w.end = err
		return err
	}
	return nil
}

// identity checks a root the walk reaches, yielded or unread: the id rule,
// a kind the walk asked for, and once per call.
func (w *walk) identity(ref NativeRef) *SourceError {
	if se := w.a.ref(ref); se != nil {
		return se
	}
	if !slices.Contains(w.kinds, ref.Kind) {
		return w.a.refuse(errtext.Errorf("a root's kind %d is not one the walk asked for", ref.Kind))
	}
	if _, dup := w.seen[ref]; dup {
		return w.a.refuse(errtext.New("a root is listed twice"))
	}
	w.seen[ref] = struct{}{}
	return nil
}

func (w *walk) skip(ref NativeRef, se *SourceError) error {
	w.run++
	w.total++
	if w.run >= walkFailBudget || w.total > maxUnreadRoots {
		return w.stop(se)
	}
	if err := w.unread.Root(ref, se); err != nil {
		w.end = err
		return err
	}
	return nil
}

func (w *walk) stop(se *SourceError) error {
	w.end = se
	return se
}

// Root reads one root fresh, with its items, after the answer check and
// keys; false with no error when the source has no such root. A root whose
// catalogue cannot place its order now is answered preserved.
func (s *Set) Root(ctx context.Context, id media.SourceID, ref NativeRef) (Root, []Item, bool, error) {
	a, err := s.call(ctx, id, "Root", nil)
	if err != nil {
		return Root{}, nil, false, err
	}
	if se := a.ref(ref); se != nil {
		return Root{}, nil, false, se
	}
	excluded, err := s.exclusions(ctx, a, false)
	if err != nil {
		return Root{}, nil, false, err
	}
	return s.readRoot(ctx, a, ref, excluded)
}

// readRoot is Root's read of ref, whose id the caller checked: a
// *SourceError is the source's answer about ref, any other error the
// call's own failure.
func (s *Set) readRoot(ctx context.Context, a *answer, ref NativeRef, excluded map[TagRef]struct{}) (Root, []Item, bool, error) {
	var (
		r     Root
		items []Item
		ok    bool
	)
	err := a.guard(func() (err error) { r, items, ok, err = a.src.adapter.Root(ctx, ref); return err })
	if err != nil {
		return Root{}, nil, false, fail(ctx, a, err)
	}
	a.note(nil)
	if !ok {
		if len(items) > 0 || !reflect.ValueOf(r).IsZero() {
			return Root{}, nil, false, a.refuse(errtext.New("the root answered absent with a root or items"))
		}
		return Root{}, nil, false, nil
	}
	if r.Native != ref {
		return Root{}, nil, false, a.refuse(errtext.New("the root read answered another root"))
	}
	out, se := a.items(&r, items, excluded)
	if se != nil {
		return Root{}, nil, false, se
	}
	root := a.root(r)
	if err := a.key(ctx, s.orders, &root, titlesOf(items), out); err != nil {
		return Root{}, nil, false, err
	}
	return root, out, true, nil
}

// Confirm reads with Root each of refs, the roots a complete walk of their
// ListBestEffort kinds did not list: a found root is yielded, an absent
// one passes, so the caller may retire it, and one the source could not
// answer goes to unread under Items' bounds, unreadSoFar being the roots
// the walk already reported. A ref of a kind the source does not serve
// best effort fails the call. The caller's yield or unread error comes
// back unwrapped.
func (s *Set) Confirm(ctx context.Context, id media.SourceID, refs []NativeRef, unreadSoFar int, yield func(Root, []Item) error, unread func(NativeRef, *SourceError) error) error {
	a, err := s.call(ctx, id, "Root", nil)
	if err != nil {
		return err
	}
	var kinds []media.Kind
	for k, kc := range a.caps.Kinds {
		if kc.Listing == ListBestEffort {
			kinds = append(kinds, k)
		}
	}
	excluded, err := s.exclusions(ctx, a, false)
	if err != nil {
		return err
	}
	w := &walk{a: a, unread: Unread{Root: unread}, kinds: kinds, seen: map[NativeRef]struct{}{}, total: unreadSoFar}
	for _, ref := range refs {
		if !slices.Contains(kinds, ref.Kind) {
			return &SourceError{Source: id, Op: "Root", Cause: Unsupported, Err: errtext.Errorf("kind %d is not one this source lists best effort", ref.Kind)}
		}
		if err := s.confirmOne(ctx, w, ref, excluded, yield); err != nil {
			return err
		}
	}
	return nil
}

// confirmOne is Confirm's read of one ref.
func (s *Set) confirmOne(ctx context.Context, w *walk, ref NativeRef, excluded map[TagRef]struct{}, yield func(Root, []Item) error) error {
	if se := w.identity(ref); se != nil {
		return se
	}
	r, items, found, err := s.readRoot(ctx, w.a, ref, excluded)
	if se, ok := errors.AsType[*SourceError](err); ok {
		return w.skip(ref, se)
	}
	if err != nil {
		return err
	}
	w.run = 0
	if !found {
		return nil
	}
	return yield(r, items)
}

// Changes answers the roots changed since cur and the cursor after them,
// which names a position; each change root passes the identity rule, once
// per answer, and is of a kind the cursor covers.
func (s *Set) Changes(ctx context.Context, id media.SourceID, cur Cursor) ([]Change, Cursor, error) {
	a, err := s.call(ctx, id, "Changes", func(c *Capabilities) bool { return len(c.CursorKinds()) > 0 })
	if err != nil {
		return nil, Cursor{}, err
	}
	var (
		changes []Change
		next    Cursor
	)
	err = a.guard(func() (err error) { changes, next, err = a.src.adapter.Changes(ctx, cur); return err })
	if err != nil {
		return nil, Cursor{}, fail(ctx, a, err)
	}
	a.note(nil)
	if next.IsZero() {
		return nil, Cursor{}, a.refuse(errtext.Errorf("the next cursor names no position"))
	}
	seen := make(map[NativeRef]struct{}, len(changes))
	for _, c := range changes {
		if se := a.ref(c.Root); se != nil {
			return nil, Cursor{}, se
		}
		if _, dup := seen[c.Root]; dup {
			return nil, Cursor{}, a.refuse(errtext.New("a change root is named twice"))
		}
		if !a.caps.Kinds[c.Root.Kind].Changes {
			return nil, Cursor{}, a.refuse(errtext.Errorf("a change root's kind %d has no change cursor", c.Root.Kind))
		}
		seen[c.Root] = struct{}{}
	}
	return slices.Clone(changes), next, nil
}

// Rescan asks the source to rescan one root.
func (s *Set) Rescan(ctx context.Context, id media.SourceID, ref NativeRef) error {
	a, err := s.call(ctx, id, "Rescan", kindNeeds(ref.Kind, func(k KindCapabilities) bool { return k.Rescan }))
	if err != nil {
		return err
	}
	if se := a.ref(ref); se != nil {
		return se
	}
	return fail(ctx, a, a.guard(func() error { return a.src.adapter.Rescan(ctx, ref) }))
}

// Poster opens a root's poster with its content type; false when it has
// none. The caller closes the reader.
func (s *Set) Poster(ctx context.Context, id media.SourceID, ref NativeRef) (body io.ReadCloser, contentType string, found bool, err error) {
	a, err := s.call(ctx, id, "Poster", kindNeeds(ref.Kind, func(k KindCapabilities) bool { return k.Posters }))
	if err != nil {
		return nil, "", false, err
	}
	if se := a.ref(ref); se != nil {
		return nil, "", false, se
	}
	var (
		ctype string
		ok    bool
	)
	err = a.guard(func() (err error) { body, ctype, ok, err = a.src.adapter.Poster(ctx, ref); return err })
	if err == nil {
		a.note(nil)
	}
	switch {
	case err != nil:
		return nil, "", false, fail(ctx, a, err)
	case !ok && body != nil:
		_ = body.Close()
		return nil, "", false, a.refuse(errtext.New("the root answered no poster with a body"))
	case !ok:
		return nil, "", false, nil
	case body == nil:
		return nil, "", false, a.refuse(errtext.New("the root answered a poster with no body"))
	}
	return body, line(ctype, maxTitleBytes), true, nil
}

// Folders answers the folders id's files live under, as the source names them;
// Unsupported when it lists none.
func (s *Set) Folders(ctx context.Context, id media.SourceID) ([]string, error) {
	out, _, err := s.folders(ctx, id, false)
	return out, err
}

// folders answers the folders the source's files live under, dropping
// with one WARN any that breaks the path rule or is or holds the state
// directory; Unsupported unless the probe declares Folders, Protocol past
// maxFolders or when a folder holds one of the entry's Secret values,
// whose WARN and error name only a count. A successful answer refreshes
// what MediaRoots reports for an unmapped source unless a newer probe has
// since lost Folders. gen is the Generation of the probe the read ran
// under, 0 for none; afterProbe marks a refresh a good probe started.
func (s *Set) folders(ctx context.Context, id media.SourceID, afterProbe bool) (out []string, gen uint64, err error) {
	a, err := s.call(ctx, id, "Folders", func(c *Capabilities) bool { return c.Folders })
	if err != nil {
		return nil, 0, err
	}
	a.afterProbe = afterProbe
	var folders []string
	err = a.guard(func() (err error) { folders, err = a.src.adapter.Folders(ctx); return err })
	if err != nil {
		return nil, a.gen, fail(ctx, a, err)
	}
	a.note(nil)
	if len(folders) > maxFolders {
		s.log.Warn("source folders refused: too many; the last answer stays", "source", id, "folders", len(folders), "max", maxFolders)
		a.src.roots.refused(a.gen)
		return nil, a.gen, a.refuse(errtext.Errorf("%d folders listed, more than %d", len(folders), maxFolders))
	}
	if n := a.src.holdingSecret(folders); n > 0 {
		s.log.Warn("source folders refused: a folder holds the entry's credential; the last answer stays", "source", id, "folders", n)
		a.src.roots.refused(a.gen)
		return nil, a.gen, a.refuse(errtext.Errorf("%d folders hold the entry's credential", n))
	}
	out = make([]string, 0, len(folders))
	invalid, private := 0, 0
	for _, f := range folders {
		switch {
		case !ValidPath(f):
			invalid++
		case s.holdsState(f):
			private++
		default:
			out = append(out, f)
		}
	}
	if invalid > 0 || private > 0 {
		s.log.Warn("source folders dropped", "source", id, "invalid", invalid, "state_dir", private)
	}
	s.lifeMu.Lock()
	before, beforeOK := a.src.served()
	if !lostFolders(a.src) {
		a.src.roots.store(out, a.gen)
	}
	s.lifeMu.Unlock()
	s.rootsMoved(a.src, before, beforeOK)
	return slices.Clone(out), a.gen, nil
}

// holdingSecret counts the folders holding one of the entry's Secret
// values, which must never reach a root, a condition or a metric label.
func (src *source) holdingSecret(folders []string) int {
	secrets := src.secrets()
	n := 0
	for _, f := range folders {
		if slices.ContainsFunc(secrets, func(v string) bool { return strings.Contains(f, v) }) {
			n++
		}
	}
	return n
}

// secrets answers the entry's non-empty Secret values.
func (src *source) secrets() []string {
	var out []string
	for _, field := range src.schema.Fields {
		if field.Kind != formschema.Secret {
			continue
		}
		if _, ok := src.cfg.Values[field.Key]; !ok {
			continue
		}
		if v := src.cfg.Values.Secret(field.Key); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// holdsState reports whether folder is the state directory or a parent
// of it.
func (s *Set) holdsState(folder string) bool {
	return s.stateDir != "" && pathinside.Root(folder).Contains(s.stateDir)
}
