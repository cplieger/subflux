package syncsched_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cplieger/subflux/internal/subsync"
	"github.com/cplieger/subflux/internal/subsync/ffmpeg/ffmpegtest"
	"github.com/cplieger/subflux/internal/syncsched"
)

// TestHeard: each stretch of speech in the piece is told at its place in the video, and a
// pause between two is none.
func TestHeard(t *testing.T) {
	r := newRig(t)
	said := []subsync.Span{{StartMs: 2_000, EndMs: 4_000}, {StartMs: 7_000, EndMs: 9_500}}
	ffmpegtest.UseSpeech(t, said, 12_000)
	from := 10 * time.Minute
	got, found, err := r.a.Heard(t.Context(), r.inst, from, 12*time.Second)
	if err != nil || !found || len(got) != len(said) {
		t.Fatalf("%+v, %v, %v; want two stretches", got, found, err)
	}
	for i, s := range got {
		start, end := said[i].StartMs+from.Milliseconds(), said[i].EndMs+from.Milliseconds()
		if off := max(s.StartMs-start, start-s.StartMs); off > 300 {
			t.Errorf("stretch %d begins at %d ms, want about %d", i, s.StartMs, start)
		}
		if off := max(s.EndMs-end, end-s.EndMs); off > 500 {
			t.Errorf("stretch %d ends at %d ms, want about %d", i, s.EndMs, end)
		}
	}
}

// TestHeardRefused: a piece outside the limits, a video without sound and one nobody knows.
func TestHeardRefused(t *testing.T) {
	r := newRig(t)
	ffmpegtest.UseFor(t, ffmpegtest.PCM, "fail")
	for _, c := range []struct {
		from, length time.Duration
		want         error
	}{
		{-time.Second, time.Minute, syncsched.ErrPreviewRange},
		{25 * time.Hour, time.Minute, syncsched.ErrPreviewRange},
		{0, syncsched.MaxHeard + time.Millisecond, syncsched.ErrPreviewRange},
		{0, 0, syncsched.ErrPreviewRange},
		{0, time.Minute, syncsched.ErrNotHeard},
	} {
		if _, _, err := r.a.Heard(t.Context(), r.inst, c.from, c.length); !errors.Is(err, c.want) {
			t.Errorf("%v from %v: %v, want %v", c.length, c.from, err, c.want)
		}
	}
	ffmpegtest.UseSpeech(t, nil, 0)
	if _, _, err := r.a.Heard(t.Context(), r.inst, time.Hour, time.Minute); !errors.Is(err, syncsched.ErrPreviewRange) {
		t.Errorf("a piece past the end: %v", err)
	}
	if _, found, err := r.a.Heard(t.Context(), r.inst+99, 0, time.Minute); found || err != nil {
		t.Errorf("a video nobody knows: %v, %v", found, err)
	}
}

// TestHeardEnds: a video that does not answer holds nobody longer than the limit, the next
// who wait for a turn included, and one who leaves is told so.
func TestHeardEnds(t *testing.T) {
	syncsched.HearWithin(t, 300*time.Millisecond)
	r := newRig(t)
	ffmpegtest.UseFor(t, ffmpegtest.PCM, "hang")
	ended := make(chan error, 3)
	for range 3 {
		go func() { _, _, err := r.a.Heard(t.Context(), r.inst, 0, time.Minute); ended <- err }()
	}
	for range 3 {
		select {
		case err := <-ended:
			if !errors.Is(err, syncsched.ErrNotHeard) && !errors.Is(err, syncsched.ErrPreviewCapacity) {
				t.Errorf("a video that does not answer: %v", err)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("a call goes on past its limit")
		}
	}
	gone, leave := context.WithCancel(t.Context())
	leave()
	if _, _, err := r.a.Heard(gone, r.inst, 0, time.Minute); !errors.Is(err, context.Canceled) {
		t.Errorf("one who has left: %v", err)
	}
}
