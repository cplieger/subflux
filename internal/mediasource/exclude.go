package mediasource

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
)

// defaultExcludeTag applies when an entry names no exclude_tags, on a
// source that lists tags.
const defaultExcludeTag = "no-subflux"

// tagCache holds the labels of a source's tags, as language.Label writes them:
// refreshed by every Items call and by a Root call once older than tagCacheMaxAge.
type tagCache struct {
	at     time.Time
	labels map[TagRef]string
	mu     sync.Mutex
	ok     bool
}

func (c *tagCache) recent(now time.Time) (map[TagRef]string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.ok || now.Sub(c.at) >= tagCacheMaxAge {
		return nil, false
	}
	return c.labels, true
}

func (c *tagCache) store(at time.Time, labels map[TagRef]string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at, c.labels, c.ok = at, labels, true
}

func (c *tagCache) inherit(prev *tagCache) {
	prev.mu.Lock()
	at, labels, ok := prev.at, prev.labels, prev.ok
	prev.mu.Unlock()
	if ok {
		c.store(at, labels)
	}
}

func labelSet(labels []string) map[string]struct{} {
	set := make(map[string]struct{}, len(labels))
	for _, l := range labels {
		set[language.Label(l)] = struct{}{}
	}
	return set
}

// labels reads the labels of the source's tags before the call reads any item:
// fresh for a whole pass, else reusing an answer under tagCacheMaxAge old. A failed
// read fails the call, so no excluded item is ever reported unmarked, and no title
// loses the languages its tag gives it. A source without Tags has none; an explicit
// exclude list there is Unsupported, so what the user excluded is never read.
func (s *Set) labels(ctx context.Context, a *answer, fresh bool) (map[TagRef]string, error) {
	src := a.src
	if se := s.lostTags(src, &a.caps, a.op); se != nil {
		return nil, se
	}
	if !a.caps.Tags {
		return nil, nil
	}
	if !fresh {
		if labels, ok := src.tags.recent(time.Now()); ok {
			return labels, nil
		}
	}
	var tags map[TagRef]string
	err := a.guard(ctx, func() (err error) { tags, err = src.adapter.Tags(ctx); return err })
	if err != nil {
		return nil, fail(ctx, a, err)
	}
	a.note(nil)
	labels := make(map[TagRef]string, len(tags))
	there := map[string]bool{}
	for ref, label := range tags {
		labels[ref] = language.Label(label)
		there[labels[ref]] = true
	}
	if fresh {
		s.warnUnmatched(src, there)
	}
	src.tags.store(time.Now(), labels)
	return labels, nil
}

// lostTags is the Unsupported refusal of an explicit exclude list on a
// source whose probe caps declare no Tags, under op; nil otherwise.
func (s *Set) lostTags(src *source, caps *Capabilities, op string) *SourceError {
	if caps.Tags || !src.explicit || len(src.labels) == 0 {
		return nil
	}
	return &SourceError{Source: src.id, Op: op, Cause: Unsupported, Err: &UnservedSettingError{
		Text: errtext.Say("%s no longer lists tags, so the excluded tags cannot be applied", s.Label(src.id)),
	}}
}

// warnUnmatched logs, once per whole pass, the field paths of the configured
// labels that name no tag, never the labels: a label can be an expanded
// variable. The default label is silent, since most sources never define it.
func (s *Set) warnUnmatched(src *source, there map[string]bool) {
	var missing []string
	for i, l := range src.cfg.ExcludeTags {
		if l = language.Label(l); l != defaultExcludeTag && !there[l] {
			missing = append(missing, fmt.Sprintf("%s[%d]", "exclude_tags", i))
		}
	}
	if len(missing) > 0 {
		s.log.Warn("source.tags.unmatched", "detail", "source exclude_tags name no tag, so they exclude nothing", "source_id", src.id, "fields", missing)
	}
}
