package mediasource

import (
	"context"
	"reflect"
	"slices"
	"sync"

	"github.com/cplieger/subflux/internal/formschema"
	"github.com/cplieger/subflux/internal/media"
)

// rootCache is an unmapped source's last successful Folders answer. fill
// is closed when the latest read ends, and cancel ends it; both nil before
// the first read.
type rootCache struct {
	fill   chan struct{}
	cancel context.CancelFunc
	last   []string
	mu     sync.Mutex
	ok     bool
}

func (c *rootCache) store(folders []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.last, c.ok = slices.Clone(folders), true
}

// wanted reports whether a read started or an answer was inherited.
func (c *rootCache) wanted() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.fill != nil || c.ok
}

func (c *rootCache) load() ([]string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.last), c.ok
}

// MediaRoots answers, deduped and sorted, each source's mapping targets, or
// for an unmapped source its last successful folders, none once its probe
// answers no Folders. An empty cache is filled once per Set on a context
// no caller cancels, bounded by rootFoldersWait and ended by Close; each
// caller waits for it at most until its own deadline. A closed Set starts
// no fill; each later good probe declaring Folders refreshes the cache.
func (s *Set) MediaRoots(ctx context.Context) []string {
	var out []string
	var waits []*source
	var fills []chan struct{}
	for _, id := range s.ids {
		src := s.byID[id]
		if len(src.cfg.PathMappings) > 0 {
			for _, pm := range src.cfg.PathMappings {
				out = append(out, pm.To)
			}
			continue
		}
		if lostFolders(src) {
			continue
		}
		if last, ok := src.roots.load(); ok {
			out = append(out, last...)
			continue
		}
		if fill := s.startRead(src, false); fill != nil {
			waits, fills = append(waits, src), append(fills, fill)
		}
	}
	for i, src := range waits {
		select {
		case <-fills[i]:
		case <-ctx.Done():
			return sortedSet(out)
		}
		last, _ := src.roots.load()
		out = append(out, last...)
	}
	return sortedSet(out)
}

// lostFolders reports that src has no mappings and its last good probe
// lists no folders, so its folders are unknown.
func lostFolders(src *source) bool {
	snap := src.probe.snapshot()
	return len(src.cfg.PathMappings) == 0 && snap.Probed && !snap.Probe.Capabilities.Folders
}

// Unserved answers the condition a read of id does not end, for the
// source:<id> alert: a source with no mappings whose probe lists no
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
			Text: s.Label(id) + " lists no folders now: add path mappings in its settings",
		}}
	}
	if snap := src.probe.snapshot(); snap.Probed {
		return s.lostTags(src, &snap.Probe.Capabilities, "Tags")
	}
	return nil
}

// startRead starts a read of src's folders unless one is running or, with
// again false, one ever started, and answers the channel closed at the
// read's end; nil when the Set closed before any read. Only a failed first
// read with no inherited answer logs, so a source down at every probe warns
// at most once per Set.
func (s *Set) startRead(src *source, again bool) chan struct{} {
	s.lifeMu.Lock()
	defer s.lifeMu.Unlock()
	src.roots.mu.Lock()
	defer src.roots.mu.Unlock()
	if f := src.roots.fill; s.closed || f != nil && (!again || !closed(f)) {
		return f
	}
	done, first := make(chan struct{}), src.roots.fill == nil
	readCtx, cancel := context.WithTimeout(s.ctx, rootFoldersWait)
	src.roots.fill, src.roots.cancel = done, cancel
	s.work.Go(func() {
		defer close(done)
		defer cancel()
		_, err := s.Folders(readCtx, src.id)
		if _, known := src.roots.load(); err != nil && first && !known && !lostFolders(src) && !s.isClosed() {
			s.log.Warn("source folders unread; its roots are unknown until a probe reads them", "source", src.id, "err", err)
		}
	})
	return done
}

// refreshFolders rereads src's folders after a good probe declaring them,
// for an unmapped source whose folders MediaRoots read or inherited, so a
// Set nobody asks for roots makes no folder call; a failed read keeps the
// last answer.
func (s *Set) refreshFolders(src *source) {
	snap := src.probe.snapshot()
	if len(src.cfg.PathMappings) > 0 || !snap.Probed || snap.Err != nil || !snap.Probe.Capabilities.Folders || !src.roots.wanted() {
		return
	}
	s.startRead(src, true)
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
		src.roots.store(h.roots)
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
		case EntryRekeyed:
			src.hold(old)
		case EntrySame, EntryCosmetic:
			if last, ok := old.roots.load(); ok {
				src.roots.store(last)
			}
			src.tags.inherit(&old.tags)
			src.probe.inherit(&old.probe)
			s.notify(id)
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
		return "", a.refuse("folder %q %w", quote(remote), err)
	}
	return local, nil
}
