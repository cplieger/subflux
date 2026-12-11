package mediasource

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/cplieger/subflux/internal/errtext"
)

// defaultExcludeTag applies when an entry names no exclude_tags, on a
// source that lists tags.
const defaultExcludeTag = "no-subflux"

// tagCache is a source's resolved exclusion set: refreshed by every Items
// call and by a Root call once older than tagCacheMaxAge.
type tagCache struct {
	at       time.Time
	excluded map[TagRef]struct{}
	mu       sync.Mutex
	ok       bool
}

func (c *tagCache) recent(now time.Time) (map[TagRef]struct{}, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.ok || now.Sub(c.at) >= tagCacheMaxAge {
		return nil, false
	}
	return c.excluded, true
}

func (c *tagCache) store(at time.Time, excluded map[TagRef]struct{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at, c.excluded, c.ok = at, excluded, true
}

func (c *tagCache) inherit(prev *tagCache) {
	prev.mu.Lock()
	at, excluded, ok := prev.at, prev.excluded, prev.ok
	prev.mu.Unlock()
	if ok {
		c.store(at, excluded)
	}
}

// normLabel is subflux's rule for matching an exclude tag to a source's tag
// label: trimmed and lower-cased.
func normLabel(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func labelSet(labels []string) map[string]struct{} {
	set := make(map[string]struct{}, len(labels))
	for _, l := range labels {
		set[normLabel(l)] = struct{}{}
	}
	return set
}

// exclusions resolves the source's exclude labels to the tag ids they name,
// before the call reads any item: fresh for a whole pass, else reusing an
// answer under tagCacheMaxAge old. A failed tag read fails the call, so no
// excluded item is ever reported unmarked. An entry listing no labels, or
// one naming none on a source without Tags, excludes nothing; an explicit
// list on a source without Tags is Unsupported, so what the user excluded
// is never read.
func (s *Set) exclusions(ctx context.Context, a *answer, fresh bool) (map[TagRef]struct{}, error) {
	src := a.src
	if se := s.lostTags(src, &a.caps, a.op); se != nil {
		return nil, se
	}
	if len(src.labels) == 0 || !a.caps.Tags {
		return nil, nil
	}
	if !fresh {
		if excluded, ok := src.tags.recent(time.Now()); ok {
			return excluded, nil
		}
	}
	var tags map[TagRef]string
	err := a.guard(func() (err error) { tags, err = src.adapter.Tags(ctx); return err })
	if err != nil {
		return nil, fail(ctx, a, err)
	}
	a.note(nil)
	excluded := map[TagRef]struct{}{}
	matched := map[string]bool{}
	for ref, label := range tags {
		l := normLabel(label)
		if _, ok := src.labels[l]; ok {
			excluded[ref] = struct{}{}
			matched[l] = true
		}
	}
	if fresh {
		s.warnUnmatched(src, matched)
	}
	src.tags.store(time.Now(), excluded)
	return excluded, nil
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
func (s *Set) warnUnmatched(src *source, matched map[string]bool) {
	var missing []string
	for i, l := range src.cfg.ExcludeTags {
		if l = normLabel(l); l != defaultExcludeTag && !matched[l] {
			missing = append(missing, fmt.Sprintf("%s[%d]", keyExcludeTags, i))
		}
	}
	if len(missing) > 0 {
		s.log.Warn("source exclude_tags name no tag, so they exclude nothing", "source", src.id, "fields", missing)
	}
}
