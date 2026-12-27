package search

import (
	"bytes"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/cplieger/go/keylock"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/provider/archive"
)

// How long, and how much at once, archives are kept: every episode of a
// season is searched within the hour, and an archive is at most
// provider.MaxBody.
const (
	keptFor   = time.Hour
	keptBytes = 48 << 20
)

// keptPayloads are the archives of several subtitles providers sent for
// episodes lately, by attempt key. A season is often one archive, and each
// fetch counts toward a site's daily number.
type keptPayloads struct {
	asks *keylock.Set[[32]byte]
	list []keptPayload // the oldest first, under mu
	mu   sync.Mutex
}

type keptPayload struct {
	at   time.Time
	body []byte
	key  [32]byte
}

func newKeptPayloads() keptPayloads {
	return keptPayloads{asks: keylock.New(func(a, b [32]byte) int { return bytes.Compare(a[:], b[:]) })}
}

// get is key's payload, nil when none is kept.
func (k *keptPayloads) get(key [32]byte) []byte {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.trim(0)
	for i := range k.list {
		if k.list[i].key == key {
			return k.list[i].body
		}
	}
	return nil
}

func (k *keptPayloads) put(key [32]byte, body []byte) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.trim(len(body))
	k.list = append(k.list, keptPayload{at: time.Now(), body: body, key: key})
}

// drop forgets key's payload, so it is fetched anew.
func (k *keptPayloads) drop(key [32]byte) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.list = slices.DeleteFunc(k.list, func(p keptPayload) bool { return p.key == key })
}

// trim drops what is past keptFor, then the oldest until room bytes more fit.
func (k *keptPayloads) trim(room int) {
	for i := range k.list {
		room += len(k.list[i].body)
	}
	drop := 0
	for drop < len(k.list) && (room > keptBytes || time.Since(k.list[drop].at) >= keptFor) {
		room -= len(k.list[drop].body)
		drop++
	}
	k.list = slices.Delete(k.list, 0, drop)
}

// fetch is j's payload, for an episode the one kept from another of its
// season, else its provider's. Of two runs wanting one candidate at once the
// second waits for the first's answer. admitted is as bound.fetch says, true
// for a kept payload.
func (e *Engine) fetch(ctx context.Context, t *trial, j *judged) (payload []byte, kept, admitted bool, err error) {
	if t.r.subject.kind != media.Episode {
		payload, admitted, err = j.from.fetch(ctx, t.class, j.cand.Ref)
		return payload, false, admitted, err
	}
	unlock, err := e.kept.asks.Lock(ctx, j.key)
	if err != nil {
		return nil, false, false, err
	}
	defer unlock()
	if body := e.kept.get(j.key); body != nil {
		return body, true, true, nil
	}
	payload, admitted, err = j.from.fetch(ctx, t.class, j.cand.Ref)
	if err == nil && severalMembers(payload) {
		e.kept.put(j.key, payload)
	}
	return payload, false, admitted, err
}

// severalMembers reports whether payload is an archive of more than one
// subtitle. Anything else, one whose list cannot be read included, is asked
// for again.
func severalMembers(payload []byte) bool {
	n := 0
	if b, err := archive.Decompress(payload); err == nil {
		_, _ = archive.Extract(b, func(names []string) (int, error) {
			n = len(names)
			return 0, errNoMember
		})
	}
	return n > 1
}
