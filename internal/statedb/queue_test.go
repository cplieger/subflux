package statedb

import (
	"errors"
	"slices"
	"testing"
	"time"
)

// TestEnqueueAll: every video is due, also one that was put off, and one a person wished for
// stays the first.
func TestEnqueueAll(t *testing.T) {
	ctx := t.Context()
	l := newLibrary(t, "sonarr")
	l.report("sonarr", series("x", 1), ep("1", 1, a), ep("2", 2, b))
	work, err := l.NextWork(ctx, 10)
	if l.must(err); len(work) != 2 {
		t.Fatalf("%d videos wait after the report, want both", len(work))
	}
	first := slices.IndexFunc(work, func(w Work) bool { return w.Inst == l.video(a) })
	l.must(errors.Join(l.RepeatWork(ctx, work[first], time.Now().Add(6*time.Hour)), l.EnqueueWork(ctx, []InstanceID{l.video(b)}, Item)))
	if work, err = l.NextWork(ctx, 10); err != nil || len(work) != 1 {
		t.Fatalf("%+v are due, %v; want the one put off to wait", work, err)
	}
	l.must(l.EnqueueAll(ctx))
	work, err = l.NextWork(ctx, 10)
	if l.must(err); len(work) != 2 || work[0].Inst != l.video(b) || work[0].Cause != Item || work[1].Cause != Scan {
		t.Errorf("due are %+v, want the one a person wished for first, and the other", work)
	}
}
