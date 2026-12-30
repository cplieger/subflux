package search

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/cplieger/go/core/keylock"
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
	at      time.Time
	body    []byte
	key     [32]byte
	renewed bool // fetched in place of a kept one with a file nobody could read
}

func newKeptPayloads() keptPayloads {
	return keptPayloads{asks: keylock.New(func(a, b [32]byte) int { return bytes.Compare(a[:], b[:]) })}
}

// get is key's payload, its body nil when none is kept.
func (k *keptPayloads) get(key [32]byte) keptPayload {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.trim(0)
	for i := range k.list {
		if k.list[i].key == key {
			return k.list[i]
		}
	}
	return keptPayload{}
}

// put keeps p in place of its key's payload until keptFor has passed.
func (k *keptPayloads) put(p keptPayload) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.list = slices.DeleteFunc(k.list, func(q keptPayload) bool { return q.key == p.key })
	k.trim(len(p.body))
	k.list = append(k.list, p)
	key := p.key // not p, whose body the timer would hold
	time.AfterFunc(keptFor, func() { k.get(key) })
}

// settle keeps key's payload from being renewed again.
func (k *keptPayloads) settle(key [32]byte) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for i := range k.list {
		k.list[i].renewed = k.list[i].renewed || k.list[i].key == key
	}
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

// fetched is one candidate's payload, opened, stale when it came from memory
// and may be renewed.
type fetched struct {
	opened
	body  []byte
	stale bool
}

// fetch is j's payload, for an episode the one kept from another of its
// season, else its provider's. unread, when not nil, is a stale payload with
// a file that could not be read: the provider's answer takes its place, once
// for all runs that hold it, and stays in memory only when it comes. Of two
// runs wanting one candidate at once the second waits for the first's answer.
// admitted is as bound.fetch says, true for a kept payload.
func (e *Engine) fetch(ctx context.Context, t *trial, j *judged, unread []byte) (f fetched, admitted bool, err error) {
	if t.r.subject.kind != media.Episode {
		return e.ask(ctx, t, j)
	}
	unlock, err := e.kept.asks.Lock(ctx, j.key)
	if err != nil {
		return fetched{}, false, err
	}
	defer unlock()
	if p := e.kept.get(j.key); len(p.body) > 0 && (len(unread) == 0 || &p.body[0] != &unread[0]) {
		return fetched{opened: e.open(ctx, p.body), body: p.body, stale: !p.renewed}, true, nil
	}
	f, admitted, err = e.ask(ctx, t, j)
	switch {
	case err == nil && f.worthKeeping(unread != nil):
		e.kept.put(keptPayload{at: time.Now(), body: f.body, key: j.key, renewed: unread != nil})
	case unread != nil && !unknown(ctx, f.err):
		e.kept.settle(j.key)
	}
	return f, admitted, err
}

// worthKeeping reports whether f, renewing a kept archive or not, is one of
// several files. One whose list could not be read for now may be.
func (f *fetched) worthKeeping(renewing bool) bool {
	if f.err != nil {
		return !renewing && errors.Is(f.err, archive.ErrReader)
	}
	return len(f.archive.Names()) > 1
}

// ask fetches j's payload from its provider.
func (e *Engine) ask(ctx context.Context, t *trial, j *judged) (f fetched, admitted bool, err error) {
	body, admitted, err := j.from.fetch(ctx, t.class, j.cand.Ref)
	if err != nil {
		return fetched{}, admitted, err
	}
	return fetched{opened: e.open(ctx, body), body: body}, admitted, nil
}
