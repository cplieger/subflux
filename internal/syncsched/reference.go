package syncsched

import (
	"cmp"
	"context"
	"os"
	"slices"
	"sync"

	"github.com/cplieger/subflux/internal/embedded"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/subsync"
	"github.com/cplieger/subflux/internal/timing"
)

// maxReferences bounds the tracks one pass reads: each extraction reads the
// whole video.
const maxReferences = 2

// references are the stored text tracks to align against, the best first:
// those whose tag is zero or grades farther than SameLanguage from tag, since
// a track in the subtitle's own language may be the same text, preferring
// non-forced, then SRT, then not HI, then the lowest index.
func references(tracks []statedb.EmbeddedTrack, tag language.Tag, p language.Policy) []statedb.EmbeddedTrack {
	out := slices.DeleteFunc(slices.Clone(tracks), func(t statedb.EmbeddedTrack) bool {
		return !slices.Contains(embedded.TextCodecs, t.Codec) || p.Grade(tag, t.Tag).Closeness <= language.SameLanguage
	})
	slices.SortFunc(out, func(a, b statedb.EmbeddedTrack) int { return preference(&a, &b) })
	return out[:min(len(out), maxReferences)]
}

func preference(a, b *statedb.EmbeddedTrack) int {
	return cmp.Or(
		boolOrder(a.Flags.Forced, b.Flags.Forced),
		boolOrder(a.Codec != "srt", b.Codec != "srt"),
		boolOrder(a.Flags.HI, b.Flags.HI),
		cmp.Compare(a.Index, b.Index),
	)
}

// boolOrder sorts false first.
func boolOrder(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

// referenceSpans is the dialogue of video's track, extracted once per
// instance, stamp and stream while the span cache holds it.
func (a *Aligner) referenceSpans(ctx context.Context, inst statedb.InstanceID, stamp statedb.VideoStamp, track *statedb.EmbeddedTrack, video *os.File) ([]subsync.Span, error) {
	key := spanKey{inst: inst, stamp: stamp, stream: track.Index}
	if spans, ok := a.spans.get(key); ok {
		return spans, nil
	}
	// ASS and SSA are copied as they are, so the style classifier sees
	// their styles; every other text codec converts to SRT.
	doc, err := a.run.ExtractSubtitle(ctx, video, track.Index, track.Codec == "ass" || track.Codec == "ssa")
	if err != nil {
		return nil, err
	}
	cues, err := timing.ParseCues(doc)
	if err != nil {
		// Said, not wrapped: Align's ErrFormatUnsupported is the payload's
		// alone, and search refuses a download for it.
		return nil, errtext.Errorf("could not read reference subtitle stream %d: %s", track.Index, errtext.Say("%v", err))
	}
	spans := subsync.DialogueSpans(cues)
	a.spans.put(key, spans)
	return spans, nil
}

type spanKey struct {
	stamp  statedb.VideoStamp
	inst   statedb.InstanceID
	stream int
}

type spanEntry struct {
	spans []subsync.Span
	key   spanKey
}

// spanCache is a least-recently-used cache of reference spans; a caller
// never modifies the spans it gets.
type spanCache struct {
	entries []spanEntry // least recently used first; guarded by mu
	mu      sync.Mutex
}

func newSpanCache() *spanCache { return &spanCache{entries: make([]spanEntry, 0, referenceCacheSize)} }

func (c *spanCache) get(k spanKey) ([]subsync.Span, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := slices.IndexFunc(c.entries, func(e spanEntry) bool { return e.key == k })
	if i < 0 {
		return nil, false
	}
	e := c.entries[i]
	c.entries = append(slices.Delete(c.entries, i, i+1), e)
	return e.spans, true
}

func (c *spanCache) put(k spanKey, spans []subsync.Span) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if i := slices.IndexFunc(c.entries, func(e spanEntry) bool { return e.key == k }); i >= 0 {
		c.entries = slices.Delete(c.entries, i, i+1)
	}
	if len(c.entries) == referenceCacheSize {
		c.entries = slices.Delete(c.entries, 0, 1)
	}
	c.entries = append(c.entries, spanEntry{key: k, spans: spans})
}
