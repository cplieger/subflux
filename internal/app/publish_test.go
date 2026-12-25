package app

import (
	"context"
	"crypto/sha256"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/language"
	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
	"github.com/cplieger/subflux/internal/mediasource/sourcetest"
	"github.com/cplieger/subflux/internal/statedb"
	"github.com/cplieger/subflux/internal/timing"
)

// rescanning is the fake declaring Rescan for films and counting each one.
type rescanning struct {
	*sourcetest.Fake
	sent atomic.Int32
}

func (r *rescanning) Probe(ctx context.Context) (mediasource.Probe, error) {
	p, err := r.Fake.Probe(ctx)
	p.Capabilities.Kinds = map[media.Kind]mediasource.KindCapabilities{media.Movie: {Rescan: true}}
	return p, err
}

func (r *rescanning) Rescan(ctx context.Context, ref mediasource.NativeRef) error {
	r.sent.Add(1)
	return r.Fake.Rescan(ctx, ref)
}

// A subtitle written after the Set is published and before the refresher
// first reads the feed is rescanned: publish captures the position.
func TestPublishCapturesFeedPosition(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var src *rescanning
		r := newIdleSourcesRig(t, func(f *sourcetest.Fake) mediasource.Adapter {
			if src == nil {
				src = &rescanning{Fake: f}
			}
			return src
		})
		ctx := t.Context()
		p, err := r.db.BeginPass(ctx, "a", statedb.PassScope{})
		if err != nil {
			t.Fatal(err)
		}
		root := mediasource.Root{Native: mediasource.NativeRef{ID: "1", Kind: media.Movie}, Title: "Movie 1", External: media.ExternalIDs{TMDB: 1}, Scheme: media.TMDB}
		if err := r.db.ObserveItems(ctx, "a", p, root, []mediasource.Item{{Native: "1", VideoPath: "/media/1.mkv", External: media.ExternalIDs{TMDB: 1}}}); err != nil {
			t.Fatal(err)
		}
		if _, err := r.db.FinishPass(ctx, "a", p, true, statedb.PassEnd{}); err != nil {
			t.Fatal(err)
		}
		deliverFilm(t, r.db)

		rctx, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- r.m.live.refresh.Run(rctx) }()
		time.Sleep(time.Minute)
		synctest.Wait()
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if n := src.sent.Load(); n != 1 {
			t.Errorf("a subtitle written before the refresher's first read: %d rescans, want 1", n)
		}
	})
}

// deliverFilm lands an English subtitle for film TMDB 1, as mediawrite's
// Deliver records one.
func deliverFilm(t *testing.T, db *statedb.Store) {
	t.Helper()
	k, ok := media.Choose(media.Movie, media.ExternalIDs{TMDB: 1}, media.Numbering{Scheme: media.TMDB})
	if !ok {
		t.Fatal("no key for film TMDB 1")
	}
	row, found, err := db.ItemRow(t.Context(), k)
	if err != nil || !found {
		t.Fatalf("ItemRow = %v, %v", found, err)
	}
	const doc = "1\n00:00:01,000 --> 00:00:02,000\nHello\n"
	cues, err := timing.ParseCues([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	tag, _ := language.Parse("en")
	const name = "1.en.srt"
	rec := statedb.FileRecord{
		Inst: row.Inst, Name: name, Tag: tag, Timing: timing.Identity{},
		Identity:   statedb.Identity{Size: int64(len(doc)), MtimeNs: 1, SHA256: sha256.Sum256([]byte(name))},
		Provenance: &statedb.Provenance{Provider: "opensubtitles", Release: "Movie.1"},
	}
	d := statedb.PendingDeliver{Record: rec, Baseline: cues, Attempts: []statedb.Download{{
		At: time.Now(), Target: tag, Variant: language.Standard, Items: []media.Key{k},
		Inst: row.Inst, Run: statedb.RunID{1}, Attempt: 1, Delivered: true, Candidate: [32]byte{9},
	}}}
	in, _, err := db.Instance(t.Context(), row.Inst)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.BeginDeliver(t.Context(), in.VideoPath, d); err != nil {
		t.Fatal(err)
	}
	if err := db.EndDeliver(t.Context(), row.Inst, name, true); err != nil {
		t.Fatal(err)
	}
}

// heldRescan is rescanning whose first Rescan closes started, waits for
// its context's end and records the Set live then.
type heldRescan struct {
	rescanning
	live    func() *mediasource.Set
	started chan struct{}
	seen    chan *mediasource.Set
	called  atomic.Bool
}

func (h *heldRescan) Rescan(ctx context.Context, ref mediasource.NativeRef) error {
	if h.called.Swap(true) {
		return h.rescanning.Rescan(ctx, ref)
	}
	h.sent.Add(1)
	close(h.started)
	<-ctx.Done()
	h.seen <- h.live()
	return &mediasource.SourceError{Cause: mediasource.Unreachable, Err: ctx.Err()}
}

// A key edit that bumps a source stops its sink, mid-Rescan through the
// old Set, before the rebuilt Set is live.
func TestPublishJoinsBumpedSinkFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := &heldRescan{started: make(chan struct{}), seen: make(chan *mediasource.Set, 1)}
		r := newIdleSourcesRig(t, func(f *sourcetest.Fake) mediasource.Adapter {
			src.Fake = f
			return src
		})
		src.live = r.m.live.load
		ctx := t.Context()
		p, err := r.db.BeginPass(ctx, "a", statedb.PassScope{})
		if err != nil {
			t.Fatal(err)
		}
		root := mediasource.Root{Native: mediasource.NativeRef{ID: "1", Kind: media.Movie}, Title: "Movie 1", External: media.ExternalIDs{TMDB: 1}, Scheme: media.TMDB}
		if err := r.db.ObserveItems(ctx, "a", p, root, []mediasource.Item{{Native: "1", VideoPath: "/media/1.mkv", External: media.ExternalIDs{TMDB: 1}}}); err != nil {
			t.Fatal(err)
		}
		if _, err := r.db.FinishPass(ctx, "a", p, true, statedb.PassEnd{}); err != nil {
			t.Fatal(err)
		}
		deliverFilm(t, r.db)

		rctx, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- r.m.live.refresh.Run(rctx) }()
		<-src.started
		old := r.m.live.load()
		r.apply(t, r.edit(t, "[{id: a, type: fake, url: 'http://a', token: t9}, {id: b, type: fake, url: 'http://b', token: t2}]", rigSchedule))
		if r.m.live.load() == old {
			t.Fatal("the key edit published no new Set")
		}
		if got := <-src.seen; got != old {
			t.Error("the bumped source's Rescan through the old Set was still running when the rebuilt Set went live")
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}
