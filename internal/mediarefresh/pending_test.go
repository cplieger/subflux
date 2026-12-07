package mediarefresh_test

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/cplieger/subflux/internal/media"
	"github.com/cplieger/subflux/internal/mediasource"
)

// probing is a source whose probe answers errDown while down, else Rescan
// as rescan says.
type probing struct {
	*source
	down, rescan bool
}

func newProbing(r *rig, id media.SourceID) *probing {
	p := &probing{source: newSource(), down: true, rescan: true}
	p.answering(func() (mediasource.Probe, error) {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.down {
			return mediasource.Probe{}, errDown
		}
		caps := mediasource.Capabilities{Kinds: map[media.Kind]mediasource.KindCapabilities{media.Episode: {Rescan: p.rescan}}}
		return mediasource.Probe{Version: "fake", Capabilities: caps}, nil
	})
	r.mu.Lock()
	r.serving[id] = p.source
	r.mu.Unlock()
	return p
}

// set makes the next probes answer up and rescan.
func (p *probing) set(down, rescan bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.down, p.rescan = down, rescan
}

// probe applies one probe of id's source in set.
func probe(t *testing.T, set *mediasource.Set, id media.SourceID) {
	t.Helper()
	_, _ = set.Probe(t.Context(), id)
}

func TestWrittenBeforeFirstGoodProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.list(srcA, firstShow)
		p := newProbing(r, srcA)
		set := r.reloadAt(r.head(), nil, srcA)
		after(settle)
		r.deliver(r.ep(srcA, 100, 1))
		after(10 * time.Minute)
		if got := p.refs(); len(got) != 0 {
			t.Fatalf("an unprobed source was asked for %v", got)
		}
		if w := r.logs.warns(); len(w) != 0 {
			t.Errorf("a root held for an unprobed source logged %q", w)
		}
		p.set(false, true)
		probe(t, set, srcA)
		after(settle)
		after(time.Hour)
		if got := len(p.sent(firstShow.ref())); got != 1 {
			t.Errorf("a write before the first good probe: %d rescans once Rescan appeared, want 1", got)
		}
	})
}

func TestCapturedStartPosition(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.list(srcA, firstShow)
		at := r.head()
		rec := r.deliver(r.ep(srcA, 100, 1))
		r.reloadAt(at, nil, srcA)
		after(settle)
		if got := len(r.src(srcA).sent(firstShow.ref())); got != 1 {
			t.Errorf("a write between the capture and the first read: %d rescans, want 1", got)
		}
		r.retime(rec)
		after(settle)
		if got := len(r.src(srcA).sent(firstShow.ref())); got != 2 {
			t.Errorf("a write after the first read: %d rescans in all, want 2", got)
		}
	})
}

func TestPendingDropped(t *testing.T) {
	// held has an unprobed srcA hold firstShow's root and answers its Set
	// and source.
	held := func(t *testing.T, r *rig) (*mediasource.Set, *probing) {
		t.Helper()
		r.list(srcA, firstShow, otherShow)
		p := newProbing(r, srcA)
		set := r.reloadAt(r.head(), nil, srcA)
		after(settle)
		r.deliver(r.ep(srcA, 100, 1))
		after(settle)
		return set, p
	}
	t.Run("by a confirmed false coalesced between two trues", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newRig(t)
			set, p := held(t, r)
			r.deliver(r.ep(srcA, 200, 1))
			time.Sleep(time.Second)
			synctest.Wait()
			for _, rescan := range []bool{true, false, true} {
				p.set(false, rescan)
				probe(t, set, srcA)
			}
			after(settle)
			after(time.Hour)
			if got := len(p.sent(firstShow.ref())); got != 0 {
				t.Errorf("a root held before a confirmed false: %d rescans, want none", got)
			}
			if got := len(p.sent(otherShow.ref())); got != 1 {
				t.Errorf("a root written after the trues: %d rescans, want 1", got)
			}
		})
	})
	t.Run("by a scope change", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newRig(t)
			_, _ = held(t, r)
			now := newProbing(r, srcA)
			now.set(false, true)
			r.reloadAt(r.head(), []media.SourceID{srcA}, srcA)
			after(time.Hour)
			if got := now.refs(); len(got) != 0 {
				t.Errorf("a root held under the older scope was rescanned: %v", got)
			}
		})
	})
	t.Run("by a Full answer", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newRig(t)
			set, p := held(t, r)
			r.activate("en", "fr")
			after(settle)
			p.set(false, true)
			probe(t, set, srcA)
			after(time.Hour)
			if got := p.refs(); len(got) != 0 {
				t.Errorf("a root held across a Full answer was rescanned: %v", got)
			}
		})
	})
}

// A held root written again while the source's first good probe lands is
// rescanned once: the delta's dispatch consumes the held entry.
func TestHeldRootWrittenAgainRescannedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.list(srcA, firstShow)
		p := newProbing(r, srcA)
		set := r.reloadAt(r.head(), nil, srcA)
		after(settle)
		rec := r.deliver(r.ep(srcA, 100, 1))
		after(settle)
		r.retime(rec)
		time.Sleep(time.Second)
		p.set(false, true)
		probe(t, set, srcA)
		after(settle)
		after(time.Hour)
		if got := len(p.sent(firstShow.ref())); got != 1 {
			t.Errorf("a held root written again around the first good probe: %d rescans, want 1", got)
		}
	})
}
