package mediasource

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/media"
)

// rootCache is an unmapped source's last successful Folders answer. fill
// is closed when the latest read ends, and cancel ends it; both nil before
// the first read, as readAt, when the latest read started, is zero. asked
// is set once MediaRoots wanted the folders, trail when a refresh came
// during a read, which then reads once more if it ran under an older probe
// than the one that asked. gen is the probe Generation the latest stored
// or refused read ran under, 0 for an inherited or held answer.
type rootCache struct {
	readAt time.Time
	fill   chan struct{}
	cancel context.CancelFunc
	last   []string
	gen    uint64
	mu     sync.Mutex
	ok     bool
	asked  bool
	trail  bool
}

func (c *rootCache) store(folders []string, gen uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.last, c.gen, c.ok = slices.Clone(folders), gen, true
}

// refused records that a read under the probe Generation gen was refused,
// so that probe's refresh does not read and refuse it again.
func (c *rootCache) refused(gen uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen = gen
}

// wanted reports whether MediaRoots asked for the folders or an answer was
// inherited.
func (c *rootCache) wanted() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.asked || c.fill != nil || c.ok
}

func (c *rootCache) ask() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.asked = true
}

// fresh reports whether the cache holds an answer and its latest read
// started less than d ago.
func (c *rootCache) fresh(d time.Duration) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ok && !c.readAt.IsZero() && time.Since(c.readAt) < d
}

func (c *rootCache) takeTrail() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.trail
	c.trail = false
	return t
}

func (c *rootCache) load() ([]string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.last), c.ok
}

// MediaRoots answers, deduped and sorted and as one instant's view after
// its waits, each source's mapping targets, or for an unmapped one its last
// good folders, none while its probe lists no Folders. A source with no
// cache gets one fill per Set, bounded by rootFoldersWait, ended by Close
// and never started once closed; each caller waits for it until its own
// deadline. unknown lists, sorted, each source with no answer, an unmapped
// one whose fill failed, did not finish or never started, so a root
// missing from roots may be theirs; an empty answer is an answer.
func (s *Set) MediaRoots(ctx context.Context) (roots []string, unknown []media.SourceID) {
	var fills []chan struct{}
	for _, id := range s.ids {
		src := s.byID[id]
		if src.known() {
			continue
		}
		if fill := s.startRead(src, false, 0); fill != nil {
			fills = append(fills, fill)
		}
	}
	for _, fill := range fills {
		select {
		case <-fill:
		case <-ctx.Done():
		}
	}
	// lifeMu orders every publication of what served reads, so a source
	// changing during the waits cannot pair with another's older answer.
	s.lifeMu.Lock()
	defer s.lifeMu.Unlock()
	var out []string
	for _, id := range s.ids {
		last, ok := s.byID[id].served()
		if !ok {
			unknown = append(unknown, id)
		}
		out = append(out, last...)
	}
	slices.Sort(unknown)
	return sortedSet(out), unknown
}

// RootOrigins names, for the owner, what makes path a media root: each
// source mapping it as "{id} path mapping {n}", n counting the source's
// path_mappings from 1, and each unmapped source whose folders hold it as
// "{id} root folder". None when no source answers path now.
func (s *Set) RootOrigins(path string) []string {
	path = filepath.Clean(path)
	var out []string
	for _, id := range s.ids {
		src := s.byID[id]
		for j, pm := range src.cfg.PathMappings {
			if filepath.Clean(pm.To) == path {
				out = append(out, fmt.Sprintf("%s path mapping %d", id, j+1))
			}
		}
		if len(src.cfg.PathMappings) > 0 {
			continue
		}
		if folders, _ := src.served(); slices.ContainsFunc(folders, func(f string) bool { return filepath.Clean(f) == path }) {
			out = append(out, string(id)+" root folder")
		}
	}
	return out
}

// known reports whether served answers src with no read, marking an
// unmapped src's folders asked for.
func (src *source) known() bool {
	if len(src.cfg.PathMappings) == 0 {
		src.roots.ask()
	}
	_, ok := src.served()
	return ok
}

// served is what MediaRoots holds for src with no read: its mapping
// targets, which a Set never changes; none, known, once its probe lists no
// folders; else its cached folders and whether it has any.
func (src *source) served() ([]string, bool) {
	if len(src.cfg.PathMappings) > 0 {
		out := make([]string, 0, len(src.cfg.PathMappings))
		for _, pm := range src.cfg.PathMappings {
			out = append(out, pm.To)
		}
		return out, true
	}
	if lostFolders(src) {
		return nil, true
	}
	return src.roots.load()
}

// OnRootsChanged has f called, never under a lock, each time what
// MediaRoots holds for a source changes, by a read, an inherited or held
// answer installed, or a probe losing or gaining Folders. f must not block.
func (s *Set) OnRootsChanged(f func()) { s.onRoots.Store(&f) }

// rootsMoved calls OnRootsChanged's f when served moved from before.
func (s *Set) rootsMoved(src *source, before []string, beforeOK bool) {
	after, ok := src.served()
	if ok == beforeOK && slices.Equal(after, before) {
		return
	}
	if f := s.onRoots.Load(); f != nil {
		(*f)()
	}
}

// lostFolders reports that src has no mappings and its last good probe
// lists no folders, so MediaRoots answers no roots for it and does not
// report it unknown.
func lostFolders(src *source) bool {
	snap := src.probe.snapshot()
	return len(src.cfg.PathMappings) == 0 && snap.Probed && !snap.Probe.Capabilities.Folders
}

// Unserved answers the condition a read of id does not end, for the
// source condition: a source with no mappings whose probe lists no
// folders, so the writer knows none of its roots, or an explicit exclude
// list on a source whose probe lists no tags, so no root of it is read.
// Nil otherwise, before a good probe, and for an unknown id.
func (s *Set) Unserved(id media.SourceID) *SourceError {
	src, ok := s.byID[id]
	if !ok {
		return nil
	}
	if lostFolders(src) {
		return &SourceError{Source: id, Op: "Folders", Cause: Unsupported, Err: &UnservedSettingError{
			Text: errtext.Say("%s lists no folders now: add path mappings in its settings", s.Label(id)),
		}}
	}
	if snap := src.probe.snapshot(); snap.Probed {
		return s.lostTags(src, &snap.Probe.Capabilities, "Tags")
	}
	return nil
}

// startRead starts a read of src's folders unless one is running or, with
// again false, one ever started, and answers the channel closed at the
// read's end; nil when the Set closed before any read. A refresh, again,
// arriving during a read has one more read follow it unless that read ran
// under the newest probe. A refresh under a non-zero probe Generation,
// under, starts nothing once a read under it stored or refused its answer,
// checked under the lock that starts the read, so a read finishing between
// a probe's publication and its refresh is not repeated. Only a failed
// first read with no inherited answer logs, so a source down at every
// probe warns at most once per Set.
func (s *Set) startRead(src *source, again bool, under uint64) chan struct{} {
	s.lifeMu.Lock()
	defer s.lifeMu.Unlock()
	src.roots.mu.Lock()
	defer src.roots.mu.Unlock()
	if f, stands := src.roots.standing(s.closed, again, under); stands {
		return f
	}
	done, first := make(chan struct{}), src.roots.fill == nil
	readCtx, cancel := context.WithTimeout(s.ctx, rootFoldersWait)
	src.roots.fill, src.roots.cancel, src.roots.readAt = done, cancel, time.Now()
	s.work.Go(func() {
		var gen uint64
		func() {
			defer close(done)
			defer cancel()
			var err error
			_, gen, err = s.folders(readCtx, src.id, again)
			if _, known := src.roots.load(); err != nil && first && !known && !lostFolders(src) && !s.isClosed() {
				s.log.Warn("source folders unread; its roots are unknown until a probe reads them", "source", src.id, "err", errtext.Line(err), "error_type", errtext.Type(err))
			}
		}()
		if src.roots.takeTrail() && gen < src.probe.snapshot().Generation {
			s.refreshFolders(src, true)
		}
	})
	return done
}

// standing answers the fill startRead returns with no read and whether one
// stands: the Set closed, a read running or, with again false, ever
// started, or an answer stored or refused under the Generation under. A
// refresh arriving during a read marks the trail; c.mu is held.
func (c *rootCache) standing(setClosed, again bool, under uint64) (chan struct{}, bool) {
	f := c.fill
	if setClosed || f != nil && (!again || !closed(f)) {
		if again && f != nil && !setClosed {
			c.trail = true
		}
		return f, true
	}
	return f, under != 0 && c.gen == under
}

// refreshFolders rereads src's folders after a good probe declaring them,
// for an unmapped source whose folders MediaRoots read or inherited, so a
// Set nobody asks for roots makes no folder call; a failed read keeps the
// last answer. Unless force, a held answer whose read started within
// foldersMaxAge stands; with force, an answer stored or refused by a read
// under the current probe stands (startRead).
func (s *Set) refreshFolders(src *source, force bool) {
	snap := src.probe.snapshot()
	if len(src.cfg.PathMappings) > 0 || snap.Err != nil || !snap.Probe.Capabilities.Folders || !src.roots.wanted() {
		return
	}
	if !force && src.roots.fresh(foldersMaxAge) {
		return
	}
	var under uint64
	if force {
		under = snap.Generation
	}
	s.startRead(src, true, under)
}

func closed(c chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

// Close ends the probes, folder reads and subscriptions the Set runs
// and returns once each has returned; after it MediaRoots answers only what
// the Set already holds and no probe answer is published.
func (s *Set) Close() {
	s.lifeMu.Lock()
	s.closed = true
	s.cancel()
	for _, src := range s.byID {
		src.roots.mu.Lock()
		if src.roots.cancel != nil {
			src.roots.cancel()
		}
		src.roots.mu.Unlock()
	}
	for _, sub := range s.subs {
		sub.stop()
	}
	s.subs = nil
	s.lifeMu.Unlock()
	s.work.Wait()
}

func (s *Set) isClosed() bool {
	s.lifeMu.Lock()
	defer s.lifeMu.Unlock()
	return s.closed
}

func sortedSet(s []string) []string {
	slices.Sort(s)
	return slices.Compact(s)
}

// heldCaches are a rekeyed entry's inherited caches, kept back until the
// source's first good probe shows which instance the new connection reaches.
type heldCaches struct {
	instance string
	roots    []string
	tags     tagCache
	rootsOK  bool
}

// settleHeld serves the held caches if instance is the non-empty one they
// were read from, else drops them; src.probe.mu is held.
func (src *source) settleHeld(instance string) {
	h := src.held
	src.held = nil
	if h == nil || instance == "" || instance != h.instance {
		return
	}
	if h.rootsOK {
		src.roots.store(h.roots, 0)
	}
	src.tags.inherit(&h.tags)
}

// Inherit copies prev's last good probe, folder and tag caches into
// each entry not in bumped whose edit from prev's entry with that ID is
// EntrySame or EntryCosmetic. An EntryRekeyed entry's caches are held
// until its first good probe answers the non-empty Instance prev's last
// probe answered, since a new credential or address may reach another
// instance. App calls it before publishing a rebuilt Set; nil prev no-ops.
func (s *Set) Inherit(prev *Set, bumped []media.SourceID) {
	if prev == nil {
		return
	}
	for id, src := range s.byID {
		old, ok := prev.byID[id]
		if !ok || slices.Contains(bumped, id) {
			continue
		}
		switch compareEntry(src.schema, &old.cfg, &src.cfg) {
		case EntryChanged:
			continue
		case EntryRekeyed:
			s.lifeMu.Lock()
			src.hold(old)
			s.lifeMu.Unlock()
		case EntrySame, EntryCosmetic:
			s.lifeMu.Lock()
			if last, ok := old.roots.load(); ok {
				src.roots.store(last, 0)
			}
			src.tags.inherit(&old.tags)
			src.probe.inherit(&old.probe)
			s.lifeMu.Unlock()
			s.notify(id)
		}
		// A probe published before the caches were installed found no
		// folders wanted, so refresh them for it now.
		if src.probe.published() {
			s.refreshFolders(src, true)
		}
	}
}

// hold keeps old's caches back for src's first good probe to judge, or
// judges them at once when that probe already answered.
func (src *source) hold(old *source) {
	was := old.probe.snapshot()
	if !was.Probed || was.Probe.Instance == "" {
		return
	}
	h := &heldCaches{instance: was.Probe.Instance}
	h.roots, h.rootsOK = old.roots.load()
	h.tags.inherit(&old.tags)
	src.probe.mu.Lock()
	defer src.probe.mu.Unlock()
	src.held = h
	if src.probe.snap.Probed {
		src.settleHeld(src.probe.snap.Probe.Instance)
	}
}

// valuesDiffer reports whether a and b differ in a field of schema that
// counts selects, a field set in one and absent in the other included.
func valuesDiffer(schema formschema.Schema, a, b formschema.Values, counts func(formschema.Field) bool) bool {
	for _, f := range schema.Fields {
		if !counts(f) {
			continue
		}
		va, inA := a[f.Key]
		vb, inB := b[f.Key]
		if inA != inB || !reflect.DeepEqual(va, vb) {
			return true
		}
	}
	return false
}

// LocalPath maps a folder a source reports by the rule a video path maps
// by, an unmatched path passing through. A path breaking the path rule, or
// one aliasing a mapped path, is Protocol; an unknown source UnknownSource.
func (s *Set) LocalPath(src media.SourceID, remote string) (string, error) {
	known, ok := s.byID[src]
	if !ok {
		return "", &SourceError{Source: src, Op: "LocalPath", Cause: UnknownSource}
	}
	a := &answer{src: known, log: s.log, op: "LocalPath"}
	local, err := known.m.Map(remote)
	if err != nil {
		return "", a.refuse(errtext.Errorf("a folder %w", err))
	}
	return local, nil
}
