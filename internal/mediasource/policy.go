package mediasource

import (
	"errors"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/cplieger/go/textsafe"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/panicguard"
)

// Bounds the Set enforces on every adapter answer and ParseConfigs on every
// entry.
const (
	maxSources      = 16
	maxNativeID     = 64
	maxTitleBytes   = 512
	maxOrderBytes   = 64
	maxAltTitles    = 32
	maxAudioLangs   = 16
	maxItemTags     = 64
	maxPathBytes    = 4096
	maxMappings     = 32
	maxExcludeTags  = 32
	maxTagLabel     = 64
	tagCacheMaxAge  = 5 * time.Minute
	rootFoldersWait = 10 * time.Second
	maxFolders      = 64
)

// The unread bounds of one Items walk: the walkFailBudget-th consecutive
// unread root ends it as an outage, and so does the unread root past
// maxUnreadRoots, the most storage's keep list holds.
const (
	walkFailBudget = 3
	maxUnreadRoots = 32
)

const cutMarker = "…"

// answer checks one Set call's adapter answer before any consumer sees it,
// logging at most one WARN for the call's cut counts. afterProbe marks a
// folder refresh a good probe started, whose answers the re-probe rules
// never see: its Unsupported would re-probe and so refresh again, and its
// failure would mark an outage the probe just disproved. armed marks a
// call that marked an outage itself, whose own later success proves no
// recovery: the caller that saw the failure probes for it.
type answer struct {
	src        *source
	set        *Set
	log        *slog.Logger
	op         string
	caps       Capabilities
	cut        bool
	afterProbe bool
	armed      bool
	gen        uint64 // the Generation of the snapshot the call ran under
}

// note hands a call's mapped answer to the Set's re-probe rules; a check
// outside a Set has none.
func (a *answer) note(err error) {
	if a.set == nil || a.afterProbe || err == nil && a.armed {
		return
	}
	if se, ok := errors.AsType[*SourceError](err); ok && (se.Cause == Unreachable || se.Cause == Unauthorized) {
		a.armed = true
	}
	a.set.noteAnswer(a.src, err)
}

func (a *answer) refuse(err error) *SourceError {
	return &SourceError{Source: a.src.id, Op: a.op, Cause: Protocol, Err: err}
}

// guard runs call, one adapter call, under panicguard.
func (a *answer) guard(call func() error) error {
	return panicguard.Run(a.log, "mediasource: the adapter panicked", call, "source", a.src.id, "op", a.op)
}

// adapterError gives an adapter's error the call's Source and Op; any error
// that is not a *SourceError, or one with no Cause, is Protocol.
func (a *answer) adapterError(err error) *SourceError {
	var se *SourceError
	if !errors.As(err, &se) || se == nil {
		return &SourceError{Source: a.src.id, Op: a.op, Cause: Protocol, Err: err}
	}
	out := *se
	out.Source, out.Op = a.src.id, a.op
	if out.Cause == 0 {
		out.Cause = Protocol
	}
	return &out
}

// ref checks a root reference by the identity rule: a kind the source lists
// and a valid id.
func (a *answer) ref(r NativeRef) *SourceError {
	if !validNativeID(r.ID) {
		return a.refuse(errtext.Errorf("a root's id is not 1 to %d characters of A-Z, a-z, 0-9, '.', '_', ':' and '-'", maxNativeID))
	}
	if !a.caps.Serves(r.Kind) {
		return a.refuse(errtext.Errorf("root %s: kind %d is not one this source lists", r.ID.Shown(), r.Kind))
	}
	return nil
}

// items checks root's identity and order, then checks and bounds its items,
// answering the first per-root violation, and marks each item carrying an
// excluded tag; it returns new slices, never the adapter's.
func (a *answer) items(root *Root, in []Item, excluded map[TagRef]struct{}) ([]Item, *SourceError) {
	r := root.Native
	if se := a.identified(root); se != nil {
		return nil, se
	}
	out := make([]Item, 0, len(in))
	ids := make(map[itemRef]struct{}, len(in))
	for i := range in {
		it := in[i]
		if se := a.itemID(r, &it, ids); se != nil {
			return nil, se
		}
		if it.VideoPath != "" {
			local, err := a.src.m.Map(it.VideoPath)
			if err != nil {
				return nil, a.refuse(errtext.Errorf("root %s: item %s: video path %w", r.ID.Shown(), it.Native.Shown(), err))
			}
			it.VideoPath = local
		}
		if se := a.placed(root, &it); se != nil {
			return nil, se
		}
		if !validAirDate(it.AirDate) {
			return nil, a.refuse(errtext.Errorf("root %s: item %s: air date is not YYYY-MM-DD", r.ID.Shown(), it.Native.Shown()))
		}
		it.Title = line(it.Title, maxTitleBytes)
		it.SceneName = line(it.SceneName, maxTitleBytes)
		it.AudioLangs = a.langs(it.AudioLangs)
		// Read before the cut: an excluded tag past maxItemTags still excludes.
		it.Excluded = slices.ContainsFunc(it.Tags, func(t TagRef) bool {
			_, ok := excluded[t]
			return ok
		})
		it.Tags = a.tags(it.Tags)
		out = append(out, it)
	}
	return out, nil
}

// root bounds a checked root's text: one line each, counts cut, a Link that
// is not an absolute http or https URL dropped.
func (a *answer) root(r Root) Root { //nolint:gocritic // hugeParam: the bounded copy is the result
	r.Title = line(r.Title, maxTitleBytes)
	alt := r.AltTitles
	if len(alt) > maxAltTitles {
		alt = alt[:maxAltTitles]
		a.warnCut("alt_titles")
	}
	r.AltTitles = make([]string, len(alt))
	for i, t := range alt {
		r.AltTitles[i] = line(t, maxTitleBytes)
	}
	r.Link = link(r.Link)
	r.Order.ID = line(r.Order.ID, maxOrderBytes)
	r.Order.Label = line(r.Order.Label, maxOrderBytes)
	r.Order.Catalogue = line(r.Order.Catalogue, maxOrderBytes)
	return r
}

func (a *answer) langs(in []language.Tag) []language.Tag {
	out := make([]language.Tag, 0, min(len(in), maxAudioLangs))
	for _, t := range in {
		if t == (language.Tag{}) {
			continue
		}
		if len(out) == maxAudioLangs {
			a.warnCut("audio_langs")
			break
		}
		out = append(out, t)
	}
	return out
}

func (a *answer) tags(in []TagRef) []TagRef {
	out := make([]TagRef, 0, min(len(in), maxItemTags))
	for _, t := range in {
		if !validNativeID(NativeID(t)) {
			continue
		}
		if len(out) == maxItemTags {
			a.warnCut("tags")
			break
		}
		out = append(out, t)
	}
	return out
}

func (a *answer) warnCut(field string) {
	if a.cut {
		return
	}
	a.cut = true
	a.log.Warn("source answer cut to its bounds", "source", a.src.id, "op", a.op, "field", field)
}

type itemRef struct{ native, variant NativeID }

// itemID checks an item's id and variant by the id rule, and that no other
// item of the root has both.
func (a *answer) itemID(r NativeRef, it *Item, seen map[itemRef]struct{}) *SourceError {
	if !validNativeID(it.Native) {
		return a.refuse(errtext.Errorf("root %s: an item's id is not 1 to %d characters of A-Z, a-z, 0-9, '.', '_', ':' and '-'", r.ID.Shown(), maxNativeID))
	}
	if it.Variant != "" && !validNativeID(it.Variant) {
		return a.refuse(errtext.Errorf("root %s: item %s: its variant is not 1 to %d characters of A-Z, a-z, 0-9, '.', '_', ':' and '-'", r.ID.Shown(), it.Native.Shown(), maxNativeID))
	}
	ref := itemRef{it.Native, it.Variant}
	if _, dup := seen[ref]; dup {
		return a.refuse(errtext.Errorf("root %s: item %s is listed twice", r.ID.Shown(), it.Native.Shown()))
	}
	seen[ref] = struct{}{}
	return nil
}

// identified checks a root's identity claim: every id it carries valid, a
// valid id for its Scheme, and for a series its scheme's key order unless
// the source declares orders; or Scheme None with the adapter's reason,
// whose Order is never read.
func (a *answer) identified(root *Root) *SourceError {
	r := root.Native
	for _, s := range []media.Scheme{media.TVDB, media.TMDB, media.IMDb} {
		if id, _ := root.External.Of(s); id != 0 && !media.ValidExternalID(id) {
			return a.refuse(errtext.Errorf("root %s: %s id %d is not 1 to 2^53-1", r.ID.Shown(), errtext.Own(schemeName(s)), id))
		}
	}
	switch root.Scheme {
	case media.None:
		if root.Unidentified != ReasonNoID && root.Unidentified != ReasonSchemeUnknown {
			return a.refuse(errtext.Errorf("root %s: no scheme and no reason it has none", r.ID.Shown()))
		}
		return nil
	case media.TVDB, media.TMDB, media.IMDb:
	default:
		return a.refuse(errtext.Errorf("root %s: scheme %d is not one subflux knows", r.ID.Shown(), root.Scheme))
	}
	if root.Unidentified != ReasonNone {
		return a.refuse(errtext.Errorf("root %s: scheme %s with a reason it has none", r.ID.Shown(), errtext.Own(schemeName(root.Scheme))))
	}
	if _, ok := root.External.Of(root.Scheme); !ok {
		return a.refuse(errtext.Errorf("root %s: no valid %s id for its scheme", r.ID.Shown(), errtext.Own(schemeName(root.Scheme))))
	}
	if r.Kind == media.Episode && !root.Order.KeyOrder && !a.caps.Kinds[media.Episode].Orders {
		if a.set != nil && !a.afterProbe {
			a.set.capsMismatch(a.src, a.gen)
		}
		return a.refuse(errtext.Errorf("root %s: listed in an order, but the source declares no orders", r.ID.Shown()))
	}
	return nil
}

// placed checks an item's place: an episode's season and episode of 0 to
// 65535 in its root's scheme, any scheme under None, or none at all when
// Unplaced; a movie's none. A scheme episode id is a keyed episode's alone.
func (a *answer) placed(root *Root, it *Item) *SourceError {
	r := root.Native
	if it.SchemeEpisodeID != 0 && (r.Kind != media.Episode || root.Scheme == media.None || !media.ValidExternalID(it.SchemeEpisodeID)) {
		return a.refuse(errtext.Errorf("root %s: item %s: scheme episode id %d is not a valid episode id", r.ID.Shown(), it.Native.Shown(), it.SchemeEpisodeID))
	}
	n := it.SeriesNumbering
	switch {
	case r.Kind != media.Episode:
		if n != (media.Numbering{}) || it.Unplaced {
			return a.refuse(errtext.Errorf("root %s: item %s: a movie with a season or episode", r.ID.Shown(), it.Native.Shown()))
		}
	case it.Unplaced:
		if n != (media.Numbering{}) {
			return a.refuse(errtext.Errorf("root %s: item %s: unplaced with a season or episode", r.ID.Shown(), it.Native.Shown()))
		}
	case (root.Scheme != media.None && n.Scheme != root.Scheme) || n.Scheme > media.IMDb ||
		!media.ValidEpisodeNumber(n.Season) || !media.ValidEpisodeNumber(n.Episode):
		return a.refuse(errtext.Errorf("root %s: item %s: numbering is not a season and episode of 0 to 65535 in its root's scheme", r.ID.Shown(), it.Native.Shown()))
	}
	return nil
}

func schemeName(s media.Scheme) string {
	b, _ := s.MarshalText()
	return string(b)
}

func line(s string, n int) string {
	out, _ := textsafe.SanitizeSingleLineCapped(s, n, cutMarker)
	return out
}

// link keeps an absolute http or https URL that is one safe line within
// maxTitleBytes; cutting or cleaning a URL would change where it points.
func link(s string) string {
	if s == "" || len(s) > maxTitleBytes || strings.ContainsFunc(s, textsafe.IsUnsafeSingleLine) {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return s
}
