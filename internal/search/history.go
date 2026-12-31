package search

import (
	"context"
	"crypto/sha256"
	"time"

	"github.com/cplieger/go/keyenc"
	"github.com/cplieger/subflux/internal/errtext"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider"
	"github.com/cplieger/subflux/internal/statedb"
)

// Bounds of the attempt memory.
const (
	// attemptMemory is how long an attempt keeps its candidate from being
	// fetched again automatically, unless remembered says it keeps nothing.
	attemptMemory = 30 * 24 * time.Hour
	// unreadMemory is attemptMemory after a failed reading of the video, which
	// can pass: three days, less what keeps the third daily scan inside them.
	// maxUnread is how many of them within attemptMemory end that.
	unreadMemory = 60 * time.Hour
	maxUnread    = 3
	// historyPage is how many download rows each History read takes.
	historyPage = 100
)

// attemptKey tells one candidate from another with the same release name:
// the SHA-256 of the keyenc join of its provider and its Ref's token.
func attemptKey(id provider.ProviderID, ref provider.Ref) [32]byte {
	return sha256.Sum256([]byte(keyenc.Join(string(id), ref.Token())))
}

// packWhyNot is the WhyNot of each attempt spelling refusing a pack.
var packWhyNot = map[string]WhyNot{
	RefusalDifferentEpisode: DifferentEpisode, RefusalEpisodeCount: EpisodeCount, RefusalOrderUndetermined: OrderUndetermined,
	RefusalFileUndetermined: fileUndetermined, RefusalIdentityUnconfirmed: IdentityUnconfirmed,
	RefusalReferenceUnread: referenceUnread,
}

// itemHistory is what one item's download log says to a run.
type itemHistory struct {
	// video is the size of the video there is now, 0 when that is not known.
	video int64
	// tried holds the attempt keys of the last attemptMemory's
	// remembered rows.
	tried map[[32]byte]bool
	// barred holds the attempt keys a person never wants again.
	barred map[[32]byte]bool
	// pardoned is when a person took such a bar back, by attempt key: a try before
	// it keeps nobody from fetching the candidate again.
	pardoned map[[32]byte]time.Time
	// delivered is when each pair was last delivered, within the horizon
	// the log was read to.
	delivered map[pair]time.Time
	// unread counts, by attempt key, the last attemptMemory's rows whose
	// reading of the video failed.
	unread map[[32]byte]int
	// waiting holds each candidate that waits only for the video to be read,
	// with its provider and target.
	waiting map[[32]byte]noResultKey
	// packRefused is, by attempt key, the newest of the remembered
	// automatic rows refusing a pack (8.11), as a WhyNot.
	packRefused map[[32]byte]WhyNot
}

// readHistory reads k's log newest first, a page at a time, until a row is
// older than horizon before now. video is the size of the video there is now.
func (e *Engine) readHistory(ctx context.Context, k media.Key, now time.Time, horizon time.Duration, video int64) (itemHistory, error) {
	h := itemHistory{video: video, tried: map[[32]byte]bool{}, barred: map[[32]byte]bool{}, pardoned: map[[32]byte]time.Time{}, delivered: map[pair]time.Time{}, packRefused: map[[32]byte]WhyNot{}, unread: map[[32]byte]int{}, waiting: map[[32]byte]noResultKey{}}
	barred, err := e.deps.Store.Barred(ctx, k)
	if err != nil {
		return itemHistory{}, errtext.Errorf("could not read what is barred for %s: %w", errtext.Own(k.String()), err)
	}
	for i := range barred {
		h.barred[barred[i].Candidate] = true
	}
	pardoned, err := e.deps.Store.Pardoned(ctx, k)
	if err != nil {
		return itemHistory{}, errtext.Errorf("could not read what was barred for %s: %w", errtext.Own(k.String()), err)
	}
	for i := range pardoned {
		h.pardoned[pardoned[i].Candidate] = pardoned[i].At
	}
	for from, more := (statedb.From{}), true; more; {
		page, err := e.deps.Store.History(ctx, statedb.ItemHistory(k), from, historyPage)
		if err != nil {
			return itemHistory{}, errtext.Errorf("could not read %s's search history: %w", errtext.Own(k.String()), err)
		}
		for i := range page.Rows {
			if !h.add(&page.Rows[i], now.Sub(page.Rows[i].At), horizon) {
				return h, nil
			}
		}
		from, more = page.Next()
	}
	return h, nil
}

// add notes one row of the given age; false once the row is past horizon,
// where the read stops.
func (h *itemHistory) add(d *statedb.Download, age, horizon time.Duration) bool {
	if age > horizon {
		return false
	}
	held := age <= attemptMemory && d.At.After(h.pardoned[d.Candidate]) && h.sameVideo(d) && (remembered(d.Refusal) || d.Refusal == RefusalReferenceUnread && h.unreadHolds(d, age))
	if held {
		h.tried[d.Candidate] = true
	}
	if why, ok := packWhyNot[d.Refusal]; ok && held && !d.Provenance.Manual {
		if _, newer := h.packRefused[d.Candidate]; !newer {
			h.packRefused[d.Candidate] = why
		}
	}
	if p := (pair{target: d.Target, variant: d.Variant}); d.Delivered && h.delivered[p].IsZero() {
		h.delivered[p] = d.At
	}
	return true
}

// sameVideo reports whether what d says of its candidate holds for the video there
// is now: a refusal by another video's cut or timing says nothing of this one.
func (h *itemHistory) sameVideo(d *statedb.Download) bool {
	return d.Delivered || d.VideoSize == 0 || h.video == 0 || d.VideoSize == h.video
}

// unreadHolds reports whether d, a row of the given age whose reading of the
// video failed, keeps its candidate from being fetched again; rows come newest
// first.
func (h *itemHistory) unreadHolds(d *statedb.Download, age time.Duration) bool {
	h.unread[d.Candidate]++
	switch n := h.unread[d.Candidate]; {
	case h.tried[d.Candidate] && n == 1:
		return false // a newer attempt was judged
	case n == 1 && age <= unreadMemory:
		h.waiting[d.Candidate] = noResultKey{provider: d.Provenance.Provider, tag: d.Target}
		return true
	case n == maxUnread:
		delete(h.waiting, d.Candidate)
		return true
	}
	return false
}

// awaits reports whether a candidate of k's provider, wanted for its target,
// waits only for the video to be read.
func (h *itemHistory) awaits(k noResultKey) bool {
	for _, w := range h.waiting {
		if w == k {
			return true
		}
	}
	return false
}
